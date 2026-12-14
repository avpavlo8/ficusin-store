package integration

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestEditorSaveReadbackConfirmsMatchingWBAndOzonWithoutWritingAgain(t *testing.T) {
	for _, ch := range []string{"wb", "ozon"} {
		t.Run(ch, func(t *testing.T) {
			ctx := context.Background()
			p := NewMockCatalog()
			r := cardFixture(ch)
			var s ce.Progress
			for range 20 {
				result, err := p.Advance(ctx, ch, r, s)
				if err != nil {
					t.Fatal(err)
				}
				s = result.Progress
				if result.Status == "created" {
					break
				}
			}
			if s.IDs.ProductID == "" {
				t.Fatal("missing test card")
			}
			r.Action = "update"
			r.ExistingID = s.IDs.OfferID
			if ch == "wb" {
				r.ExistingID = s.IDs.ProductID
			}
			// Read a canonical snapshot. Also exercise the platform's read of the
			// exact seller offer and internal product identity on each Save.
			current, ids, err := p.hydrateCatalogUpdate(ctx, ch, ce.Request{ExistingID: r.ExistingID})
			if err != nil {
				t.Fatal(err)
			}
			r.Images = ids.Gallery.Photos
			s = ce.Progress{Stage: "verify-gallery-on-save", Ambiguous: true, IDs: ids, UpdateRequest: &current}
			result, err := p.Advance(ctx, ch, r, s)
			if err != nil || result.Status != "synced" || result.Progress.Ambiguous {
				t.Fatalf("matching card not confirmed: %+v %v", result, err)
			}
			s.IDs.ProductID = "unrelated"
			result, err = p.Advance(ctx, ch, r, s)
			if err != nil || result.Status != "needs_attention" {
				t.Fatalf("wrong card confirmed: %+v %v", result, err)
			}
			s.IDs = ids
			if ch == "ozon" {
				_, site := catalogContent(current)
				current.Description = "description from a different import"
				result, err = p.Advance(ctx, ch, r, s)
				if err != nil || result.Status != "needs_attention" {
					t.Fatalf("partial import marked complete: %+v %v", result, err)
				}
				s.Stage = ce.OzonImportSkipped
				s.CurrentOzonDescription = site
				current.Action, current.ExistingID = "updating", ids.OfferID
				result, err = p.verifyEditorGalleryOnSave(ctx, ch, r, s)
				if site == "" || err != nil || result.Status != "synced" {
					t.Fatalf("current site text: %q %s %v", site, result.Message, err)
				}
				current.Channel.Description = &current.Description
				result, err = p.verifyEditorGalleryOnSave(ctx, ch, r, s)
				if err != nil || result.Status != "needs_attention" {
					t.Fatal("overrode explicit Ozon copy")
				}
				current.Channel.Description = nil
				current.Packaging.Weight += 10
				result, err = p.verifyEditorGalleryOnSave(ctx, ch, r, s)
				if err != nil || result.Status != "needs_attention" {
					t.Fatal("masked packaging mismatch")
				}
			}
		})
	}
}

func TestOzonPollingTimeoutChecksLinkedCardWithoutResending(t *testing.T) {
	p := NewMockCatalog()
	r := cardFixture("ozon")
	var progress ce.Progress
	for range 20 {
		result, err := p.Advance(t.Context(), "ozon", r, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress = result.Progress
		if result.Status == "created" {
			break
		}
	}
	snapshot, ids, err := p.hydrateCatalogUpdate(t.Context(), "ozon", ce.Request{ExistingID: progress.IDs.OfferID})
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Action = "updating"
	snapshot.ExistingID = ids.OfferID
	snapshot.Images = ids.Gallery.Photos
	r.Action, r.ExistingID = "update", ids.OfferID
	code := http.StatusOK
	pollBody := `{"result":{"items":[]}}`
	transport := p.Executor.client.Transport
	p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1/product/import/info":
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(pollBody))}, nil
		case "/v3/product/import":
			t.Fatal("polling timeout resent the import")
		}
		return transport.RoundTrip(req)
	})
	receipt := ce.Progress{Stage: "ozon-poll", TaskID: 6222460274, Checks: ce.OzonImportPollLimit, IDs: ids, UpdateRequest: &snapshot}
	result, err := p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "synced" || result.Progress.TaskID != receipt.TaskID {
		t.Fatalf("matching card not confirmed: %+v %v", result, err)
	}
	pollBody = `{"result":{"items":[{"offer_id":"` + ids.OfferID + `","status":"pending"}]}}`
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "needs_attention" {
		t.Fatalf("pending task marked synced: %+v %v", result, err)
	}
	skippedBody := `{"result":{"items":[{"offer_id":"` + ids.OfferID + `","status":"skipped","product_id":`
	pollBody = skippedBody + ids.ProductID + `}]}}`
	receipt.Checks = 0
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "synced" || result.Progress.TaskID != receipt.TaskID {
		t.Fatalf("skipped update not confirmed from live card: %+v %v", result, err)
	}
	code = 404
	pollBody = `{"code":5,"message":"task not found id: 6222460274"}`
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "synced" {
		t.Fatalf("missing task not reconciled: %v %v", result.Message, err)
	}
	code = 200
	pollBody = skippedBody + `1}]}}`
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "needs_attention" {
		t.Fatalf("skipped task for another product was accepted: %+v %v", result, err)
	}
	pollBody = skippedBody + ids.ProductID + `}]}}`
	snapshot.Description = "Не подтверждённое новое описание"
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "needs_attention" {
		t.Fatalf("different content marked synced: %+v %v", result, err)
	}
	r.Action, r.ExistingID = "create", ""
	receipt.UpdateRequest = nil
	result, err = p.Advance(t.Context(), "ozon", r, receipt)
	if err != nil || result.Status != "needs_attention" {
		t.Fatalf("unknown creation marked synced: %+v %v", result, err)
	}
}

func TestLostWBContentReplyNeverRepeatsWrite(t *testing.T) {
	ctx := context.Background()
	p := NewMockCatalog()
	r := cardFixture("wb")
	var state ce.Progress
	for range 20 {
		result, err := p.Advance(ctx, "wb", r, state)
		if err != nil {
			t.Fatal(err)
		}
		state = result.Progress
		if result.Status == "created" {
			break
		}
	}
	r.Action, r.ExistingID = "update", state.IDs.ProductID
	initial, err := p.Advance(ctx, "wb", r, ce.Progress{})
	if err != nil {
		t.Fatal(err)
	}
	transport := p.Executor.client.Transport
	writes := 0
	p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/content/v2/cards/update" {
			writes++
			return nil, context.DeadlineExceeded
		}
		return transport.RoundTrip(req)
	})
	next, err := p.Advance(ctx, "wb", r, initial.Progress)
	if err != nil || next.Progress.Stage != "wb-content-readback" {
		t.Fatalf("timeout: %+v %v", next, err)
	}
	for range 2 {
		res, err := p.Advance(ctx, "wb", r, next.Progress)
		if err != nil || res.Progress.Stage == "update" {
			t.Fatalf("readback: %+v %v", res, err)
		}
	}
	if writes != 1 {
		t.Fatalf("card writes = %d, want 1", writes)
	}
}

func TestOzonReadbackUsesSubmittedPrecisionAndDictionaryIDs(t *testing.T) {
	a := ce.Request{Packaging: ce.Packaging{Length: 2.01, Width: 5, Height: 3, Weight: 11.2}}
	b := a
	b.Packaging.Length, b.Packaging.Weight = 2.1, 12
	attrs := func(label string, id int64) []map[string]any {
		return []map[string]any{{"id": int64(4), "complex_id": int64(0), "values": []map[string]any{{"value": label, "dictionary_value_id": id}}}, {"id": int64(5), "complex_id": int64(0), "values": []map[string]any{{"value": "abc"}}}}
	}
	live := attrs("новая подпись", 17)
	live[0], live[1] = live[1], live[0]
	if issue := ozonFieldDifference(a, b, attrs("старая", 17), live); issue != "" {
		t.Fatal(issue)
	}
	if ozonFieldDifference(a, b, attrs("старая", 18), live) == "" {
		t.Fatal("different dictionary entry")
	}
	b.Packaging.Weight = 13
	if ozonFieldDifference(a, b, live, live) == "" {
		t.Fatal("different weight")
	}
}

func TestSabyRequestReadbackIncludesKit(t *testing.T) {
	a := ce.Request{SabyBundle: []ce.SabyBundlePart{{NomenclatureID: 17, Quantity: 1}}}
	if !sameSabyRequest(a, a) || sameSabyRequest(a, ce.Request{}) {
		t.Fatal("kit identity not checked")
	}
}

func TestOzonGrossWeightInSubmissionAndReadback(t *testing.T) {
	r := ce.Request{Action: "updating", Packaging: ce.Packaging{Weight: 399.8}, Schema: []ce.Attribute{{ID: 4497, Name: "Вес с упаковкой, г", Type: "Integer"}}, Channel: ce.Channel{Attributes: map[string]any{"4497": "300"}}}
	sent, err := ozonSubmissionAttributes(r)
	if err != nil || len(sent) != 1 || sent[0]["values"].([]map[string]any)[0]["value"] != "400" {
		t.Fatal(sent, err)
	}
	live, err := catalogAttributes("ozon", r)
	if err != nil || len(live) != 1 || live[0]["values"].([]map[string]any)[0]["value"] != "300" {
		t.Fatal("masked seller value", live, err)
	}
	r.Schema[0].Name = "Вес без упаковки, г"
	sent, err = ozonSubmissionAttributes(r)
	if err != nil || sent[0]["values"].([]map[string]any)[0]["value"] != "300" {
		t.Fatal("overrode a different field")
	}
}
