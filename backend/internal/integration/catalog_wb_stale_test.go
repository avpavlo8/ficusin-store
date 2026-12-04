package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestWBStaleLinkRequiresCompleteExactSearchBeforeCreating(t *testing.T) {
	const article = "нефролепис коттон кэнди"
	const previous = "593921114"
	for _, tc := range []struct {
		name, articleReply string
		code               int
		deadline, missing  bool
	}{
		{"empty", `{"cards":[]}`, 200, false, true},
		{"near match", `{"cards":[{"nmID":913,"vendorCode":"нефролепис коттон кэнди другой"}]}`, 200, false, true},
		{"unknown offer", `{"cards":[{"nmID":913}]}`, 200, false, false},
		{"missing nmID", `{"cards":[{"vendorCode":"другой"}]}`, 200, false, false},
		{"null row", `{"cards":[null]}`, 200, false, false},
		{"two exact matches", `{"cards":[{"nmID":913,"vendorCode":"нефролепис коттон кэнди"},{"nmID":914,"vendorCode":"нефролепис коттон кэнди"}]}`, 200, false, false},
		{"incomplete", `{"cards":[],"cursor":{"total":3}}`, 200, false, false},
		{"timeout", "", 0, true, false},
		{"forbidden", `{"error":"forbidden"}`, 403, false, false},
		{"rate limited", `{"error":"too many requests"}`, 429, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewMockCatalog()
			if tc.code == 429 {
				p.Executor.wbContentBase = "https://content-api.wildberries.ru"
			}
			var searches []string
			original := p.Executor.client.Transport
			p.Executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/content/v2/get/cards/list" {
					if strings.Contains(r.URL.Path, "upload") || strings.Contains(r.URL.Path, "update") {
						t.Fatalf("unexpected external write: %s", r.URL.Path)
					}
					return original.RoundTrip(r)
				}
				var q struct {
					Settings struct{ Filter struct{ TextSearch string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				searches = append(searches, q.Settings.Filter.TextSearch)
				code, body := 200, `{"cards":[]}`
				if q.Settings.Filter.TextSearch == article {
					if tc.deadline {
						return nil, context.DeadlineExceeded
					}
					code, body = tc.code, tc.articleReply
				}
				return &http.Response{StatusCode: code, Header: http.Header{"Retry-After": []string{"600"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			card, err := p.Executor.ReadLinkedEditorCard(t.Context(), "wb", previous, article)
			if (err == nil) != tc.missing {
				t.Fatalf("editor err=%v", err)
			}
			if tc.missing && (card.StaleLink == nil || card.StaleLink.Status != "missing" || card.StaleLink.PreviousID != previous || card.StaleLink.Article != article || card.ExternalIDs.ProductID != "") {
				t.Fatalf("stale receipt %+v", card)
			}
			expected := []string{previous, article}
			if tc.missing {
				expected = append(expected, "")
			}
			if !slices.Equal(searches, expected) {
				t.Fatalf("queries %v", searches)
			}
			req := cardFixture("wb")
			req.Action = "resolve"
			req.Channel.StaleLinkID = previous
			sellerArticle := article
			req.Channel.Article = &sellerArticle
			out, err := p.Advance(t.Context(), "wb", req, ce.Progress{})
			if (err == nil) != tc.missing || tc.missing && out.Progress.Stage != "check" {
				t.Fatalf("worker %+v, %v", out, err)
			}
			if tc.missing {
				req.Channel.ExistingID = "9700" // only the selected existing card was approved
				_, err = p.Advance(t.Context(), "wb", req, ce.Progress{})
				if err == nil {
					t.Fatal("approved replacement disappeared, worker allowed creating")
				}
			}
		})
	}
}

func TestWBStaleResolutionFencesLateCardAndAmbiguousUpload(t *testing.T) {
	const article = "нефролепис коттон кэнди"
	for _, race := range []bool{false, true} {
		t.Run(fmt.Sprintf("lateCard=%v", race), func(t *testing.T) {
			p := NewMockCatalog()
			r := cardFixture("wb")
			r.Action = "resolve"
			r.Channel.StaleLinkID = "593921114"
			sellerArticle := article
			r.Channel.Article = &sellerArticle
			m := p.Executor.client.Transport.(*catalogMockTransport)
			writes := 0
			p.Executor.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/content/v2/cards/upload" {
					writes++
					if !race {
						return nil, context.DeadlineExceeded
					}
				}
				return m.RoundTrip(req)
			})
			run := func(s ce.Progress) ce.Result {
				t.Helper()
				out, err := p.Advance(t.Context(), "wb", r, s)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			step := run(ce.Progress{})
			step = run(step.Progress)
			if step.Progress.Stage != "create" {
				t.Fatalf("stage %s", step.Progress.Stage)
			}
			if race {
				m.cards["wb:"+article] = mockCard{ID: 9700, Offer: article, Document: map[string]any{"subjectID": 900003}}
				step = run(step.Progress)
				step = run(step.Progress)
				if writes != 0 || step.Progress.Stage != "update" || step.Progress.IDs.ProductID != "9700" {
					t.Fatalf("late card %+v writes=%d", step, writes)
				}
			} else {
				step = run(step.Progress)
				if writes != 1 || step.Progress.Stage != "reconcile" {
					t.Fatalf("ambiguous create %+v writes=%d", step, writes)
				}
				step = run(step.Progress)
				if writes != 1 || step.Progress.Stage != "reconcile" {
					t.Fatalf("replayed create %+v writes=%d", step, writes)
				}
			}
		})
	}
}

func TestWBRecoveryCreatesOneExactArticleDespiteSimilarSearchResults(t *testing.T) {
	const article = "нефролепис коттон кэнди"
	const similar = article + " большой"
	p := NewMockCatalog()
	store := p.Executor.client.Transport.(*catalogMockTransport)
	store.cards["wb:"+similar] = mockCard{Offer: similar, ID: 913, Barcode: "unrelated", Price: 900}
	writes := 0
	p.Executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/content/v2/cards/upload" {
			writes++
		}
		response, err := store.RoundTrip(r)
		if err != nil || r.URL.Path != "/content/v2/get/cards/list" {
			return response, err
		}
		// The WB API includes fuzzy hits in addition to the exact result, including after upload.
		var page struct {
			Cards  []json.RawMessage `json:"cards"`
			Cursor struct {
				Total int `json:"total"`
			} `json:"cursor"`
		}
		if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		page.Cards = append(page.Cards, json.RawMessage(`{"nmID":913,"vendorCode":"нефролепис коттон кэнди большой"}`))
		page.Cursor.Total = len(page.Cards)
		body, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		response.Body = io.NopCloser(strings.NewReader(string(body)))
		return response, nil
	})
	r := cardFixture("wb")
	r.Action = "resolve"
	r.Channel.StaleLinkID = "593921114"
	sellerArticle := article
	r.Channel.Article = &sellerArticle
	progress := ce.Progress{}
	for step := 0; step < 7; step++ {
		out, err := p.Advance(t.Context(), "wb", r, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = out.Progress
		if progress.IDs.ProductID != "" {
			break
		}
	}
	created := store.cards["wb:"+article]
	other := store.cards["wb:"+similar]
	if writes != 1 || created.Offer != article || progress.IDs.ProductID != fmt.Sprint(created.ID) || created.ID == other.ID || other.Barcode != "unrelated" || other.Price != 900 || len(store.cards) != 2 {
		t.Fatalf("uploads=%d created=%+v similar=%+v receipt=%+v", writes, created, other, progress)
	}
}
