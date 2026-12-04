package integration

import (
	"context"
	"encoding/json"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestWBEditorReadersKeepCardOnPricingOutage(t *testing.T) {
	for _, kind := range []string{"general", "linked", "article"} {
		for _, outage := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/outage=%v", kind, outage), func(t *testing.T) {
				e := NewMockCatalog().Executor
				transport := e.client.Transport.(*catalogMockTransport)
				transport.cards["wb:plant"] = mockCard{ID: 82, Offer: "plant", Price: 4000, Document: map[string]any{"subjectID": 900003, "title": "Самшит"}}
				e.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/api/v2/list/goods/filter" && outage {
						return nil, context.DeadlineExceeded
					}
					return transport.RoundTrip(r)
				})
				read := func() (ce.RemoteCard, error) {
					switch kind {
					case "general":
						return e.ReadEditorCard(t.Context(), "wb", "82")
					case "linked":
						return e.ReadLinkedEditorCard(t.Context(), "wb", "82", "plant")
					default:
						card, err := e.ReadEditorCardByArticle(t.Context(), "wb", "plant")
						if card == nil {
							t.Fatalf("missing card: %v", err)
						}
						return *card, err
					}
				}
				card, err := read()
				want := "4000.00"
				if outage {
					want = ""
				}
				if err != nil || card.ExternalIDs.ProductID != "82" || card.Card.Name != "Самшит" || card.Card.WBPrice != want {
					t.Fatalf("card=%+v err=%v", card, err)
				}
			})
		}
	}
}

func TestWBEditorCardUsesExactSnapshot(t *testing.T) {
	const card = `{"cards":[{"nmID":82,"vendorCode":"самшит","title":"Большой самшит","subjectID":900003,"description":"Описание D17","photos":[]}]}`
	const empty = `{"cards":[]}`
	for _, tc := range []struct {
		name      string
		byArticle bool
		queries   []string
		replies   []string
		wantError string
	}{
		{"article", true, []string{"самшит"}, []string{card}, ""},
		{"linked ID", false, []string{"82"}, []string{card}, ""},
		{"same ID via article", false, []string{"82", "самшит"}, []string{empty, card}, ""},
		{"same ID absent from both filtered searches", false, []string{"82", "самшит", ""}, []string{empty, empty, card}, ""},
		{"different ID via article", false, []string{"82", "самшит"}, []string{empty, strings.Replace(card, `"nmID":82`, `"nmID":81`, 1)}, ""},
		{"old ID reused with another vendorCode", false, []string{"82", "самшит"}, []string{strings.Replace(card, `"vendorCode":"самшит"`, `"vendorCode":"другой"`, 1), strings.Replace(card, `"nmID":82`, `"nmID":81`, 1)}, ""},
		{"number belongs to another seller article", false, []string{"82", "самшит"}, []string{strings.NewReplacer(`"nmID":82`, `"nmID":99`, `"vendorCode":"самшит"`, `"vendorCode":"82"`).Replace(card), card}, ""},
		{"timeout", false, []string{"82"}, []string{"timeout"}, "deadline exceeded"},
		{"incomplete", false, []string{"82"}, []string{`{"cursor":{}}`}, "неполный ответ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := NewMockCatalog().Executor
			transport := executor.client.Transport
			var queries []string
			executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/content/v2/get/cards/list" {
					return transport.RoundTrip(r)
				}
				var body struct {
					Settings struct{ Filter struct{ TextSearch string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				queries = append(queries, body.Settings.Filter.TextSearch)
				if len(queries) > len(tc.replies) {
					t.Fatalf("повторный поиск: %v", queries)
				}
				reply := tc.replies[len(queries)-1]
				if reply == "timeout" {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}}, nil
			})
			var name, description, id string
			var err error
			if tc.byArticle {
				card, readErr := executor.ReadEditorCardByArticle(t.Context(), "wb", "самшит")
				err = readErr
				if card != nil {
					name, description, id = card.Card.Name, card.Card.Description, card.ExternalIDs.ProductID
				}
			} else {
				card, readErr := executor.ReadLinkedEditorCard(t.Context(), "wb", "82", "самшит")
				err = readErr
				name, description, id = card.Card.Name, card.Card.Description, card.ExternalIDs.ProductID
				if (tc.name == "different ID via article" || tc.name == "old ID reused with another vendorCode") && (card.StaleLink == nil || card.StaleLink.Status != "replaced" || card.StaleLink.PreviousID != "82" || id != "81") {
					t.Fatalf("missing stale-link replacement: %+v", card)
				}
			}
			if !slices.Equal(queries, tc.queries) {
				t.Fatalf("поисковые запросы: %v, ожидали %v", queries, tc.queries)
			}
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || id != "" {
					t.Fatalf("ошибка %v, идентификатор %q", err, id)
				}
			} else if err != nil || name != "Большой самшит" || description != "Описание D17" || (tc.name != "different ID via article" && tc.name != "old ID reused with another vendorCode" && id != "82") {
				t.Fatalf("карточка: %q, %q, %q, ошибка %v", name, description, id, err)
			}
		})
	}
}

func TestWBUpdateReusesVerifiedCardWhenSellerArticleSearchOmitsIt(t *testing.T) {
	p := NewMockCatalog()
	request := cardFixture("wb")
	transport := p.Executor.client.Transport.(*catalogMockTransport)
	article := request.SellerArticle("wb")
	transport.cards["wb:"+article] = mockCard{
		ID: 82, Offer: article, Barcode: request.Barcode,
		Document: map[string]any{"subjectID": 900003, "title": request.Name},
	}
	var searches []string
	p.Executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/content/v2/get/cards/list" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
			var q struct {
				Settings struct{ Filter struct{ TextSearch string } }
			}
			if err := json.Unmarshal(raw, &q); err != nil {
				t.Fatal(err)
			}
			searches = append(searches, q.Settings.Filter.TextSearch)
			if q.Settings.Filter.TextSearch == article {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"cards":[]}`)), Header: http.Header{}}, nil
			}
		}
		return transport.RoundTrip(r)
	})
	request.Action, request.ExistingID = "update", "82"
	prepared, err := p.Advance(t.Context(), "wb", request, ce.Progress{})
	if err != nil || prepared.Progress.Stage != "update" || !slices.Equal(searches, []string{"82"}) {
		t.Fatalf("preparing update %+v, searches %v, error %v", prepared, searches, err)
	}
	result, err := p.Advance(t.Context(), "wb", request, prepared.Progress)
	if err != nil || result.Progress.Stage != "reconcile" || !slices.Equal(searches, []string{"82", "82"}) {
		t.Fatalf("sending update %+v, searches %v, error %v", result, searches, err)
	}
	checked, err := p.Advance(t.Context(), "wb", request, result.Progress)
	if err != nil || checked.Progress.Stage != "media" || !slices.Equal(searches, []string{"82", "82", "82"}) {
		t.Fatalf("checking update %+v, searches %v, error %v", checked, searches, err)
	}
}
