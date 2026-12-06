package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestEditorArticleRechecksBeforeLinkAndCreate(t *testing.T) {
	for _, ch := range []string{"ozon", "wb"} {
		t.Run(ch, func(t *testing.T) {
			p := NewMockCatalog()
			transport := p.Executor.client.Transport.(*catalogMockTransport)
			uncertain := false
			writes := 0
			p.Executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/v3/product/import" || r.URL.Path == "/content/v2/cards/upload" || r.URL.Path == "/content/v2/cards/update" {
					writes++
				}
				if uncertain {
					return nil, context.DeadlineExceeded
				}
				return transport.RoundTrip(r)
			})
			r := cardFixture(ch)
			want := "selected-article"
			r.Channel.Article = &want
			r.Channel.Mode = "link"
			r.Action = "link"
			r.Channel.ExistingID = "701"
			if ch == "ozon" {
				r.Channel.ExistingID = "id:701"
			}
			checkLink := func(ok bool) {
				t.Helper()
				got, err := p.Advance(t.Context(), ch, r, ce.Progress{})
				if ok {
					if err != nil || got.Status != "linked" || got.Progress.IDs.ProductID != "701" || got.Progress.IDs.OfferID != want {
						t.Fatalf("incorrect link: %+v, %v", got, err)
					}
				} else if err == nil || got.Progress.IDs.ProductID != "" {
					t.Fatalf("stale link accepted: %+v, %v", got, err)
				}
				if writes != 0 {
					t.Fatal("attempt to write while connecting an existing card")
				}
			}
			checkLink(false)
			uncertain = true
			checkLink(false)
			uncertain = false
			transport.cards[ch+":other"] = mockCard{ID: 701, Offer: "other"}
			checkLink(false)
			delete(transport.cards, ch+":other")
			transport.cards[ch+":"+want] = mockCard{ID: 702, Offer: want}
			checkLink(false)
			transport.cards[ch+":"+want] = mockCard{ID: 701, Offer: want}
			checkLink(true)
			delete(transport.cards, ch+":"+want)
			r.Channel.Mode = "create"
			r.Action = "create"
			checked, err := p.Advance(t.Context(), ch, r, ce.Progress{})
			if err != nil || checked.Progress.Stage != "create" {
				t.Fatalf("initial absence not confirmed: %+v, %v", checked, err)
			}
			uncertain = true
			ambiguous, err := p.Advance(t.Context(), ch, r, checked.Progress)
			if err == nil || ambiguous.Progress.Stage != "check" || ambiguous.Progress.CreateAttempted || writes != 0 {
				t.Fatalf("failed final read turned into a create: %+v %v", ambiguous, err)
			}
			uncertain = false
			transport.cards[ch+":"+want] = mockCard{ID: 703, Offer: want, Barcode: "different", Price: 735}
			raced, err := p.Advance(t.Context(), ch, r, checked.Progress)
			if err != nil || raced.Status != "failed" || writes != 0 || transport.cards[ch+":"+want].Price != 735 {
				t.Fatalf("raced create overwrote existing card: %+v writes=%d err=%v", raced, writes, err)
			}
		})
	}
}

func TestFieldsEditedAfterSelectingExistingArticleUseAnUpdate(t *testing.T) {
	for _, ch := range []string{"ozon", "wb"} {
		t.Run(ch, func(t *testing.T) {
			p := NewMockCatalog()
			m := p.Executor.client.Transport.(*catalogMockTransport)
			r := cardFixture(ch)
			offer := r.Marketplace.Article
			unknown := map[string]any{"id": 999666, "values": []any{map[string]any{"value": "old", "dictionary_value_id": 232}}}
			doc := map[string]any{"description_category_id": 900001, "type_id": 900002, "attributes": []any{unknown}, "complex_attributes": []any{map[string]any{"attributes": []any{unknown}}}, "subjectID": 900003, "characteristics": []any{map[string]any{"id": 999666, "value": []string{"old"}}}, "sizes": []any{map[string]any{"skus": []string{r.Barcode}}}}
			m.cards[ch+":"+offer] = mockCard{ID: 701, Offer: offer, Barcode: r.Barcode, Images: r.Images, Price: 775, Document: doc}
			r.Channel.Mode, r.Action = "link", "link"
			r.Channel.ExistingID = "701"
			if ch == "ozon" {
				r.Channel.ExistingID = "id:701"
			}
			r.Channel.Article = &offer
			// A legacy plan with no text overrides must retain the other remote
			// field when only the channel title is edited.
			r.Marketplace.Name, r.Marketplace.Description = "", ""
			const remoteDescription = "Текст на площадке"
			if ch == "wb" {
				doc["description"] = remoteDescription
			} else {
				doc["attributes"] = append(doc["attributes"].([]any), map[string]any{"id": 4191, "values": []any{map[string]any{"value": remoteDescription}}})
			}
			r.Channel.UpdateLinkedContent = true
			name := "Изменённое название"
			r.Channel.Name = &name
			res, err := p.Advance(t.Context(), ch, r, ce.Progress{})
			if err != nil || res.Progress.Stage != "update" || res.Progress.UpdateRequest == nil || res.Progress.IDs.ProductID != "701" {
				t.Fatalf("first stage must establish identity: %+v %v", res, err)
			}
			res, err = p.Advance(t.Context(), ch, r, res.Progress)
			if err != nil {
				t.Fatal(err)
			}
			stored := m.cards[ch+":"+offer]
			raw, _ := json.Marshal(stored.Document)
			if !strings.Contains(string(raw), name) || !strings.Contains(string(raw), remoteDescription) || !strings.Contains(string(raw), "999666") || stored.Price != 775 {
				t.Fatalf("specific edit lost data: %s, price %v, progress %+v", raw, stored.Price, res)
			}
			if ch == "ozon" && !strings.Contains(string(raw), "complex_attributes") {
				t.Fatalf("complex attribute group lost: %s", raw)
			}
		})
	}
}

func TestOzonUpdateKeepsUnknownAttributesInsideTheirOriginalGroup(t *testing.T) {
	value := func(id int64, text string) map[string]any {
		return map[string]any{"id": id, "values": []any{map[string]any{"value": text}}}
	}
	native := []ce.OzonAttributeGroup{{Attributes: []map[string]any{value(1, "before"), value(2, "retired")}}}
	got, err := mergeExistingOzonGroups(native, map[int64][]map[string]any{4: {value(1, "after")}})
	raw, _ := json.Marshal(got)
	if err != nil || len(got) != 1 || !strings.Contains(string(raw), "after") || !strings.Contains(string(raw), "retired") {
		t.Fatal(string(raw), err)
	}
	native = append(native, ce.OzonAttributeGroup{Attributes: []map[string]any{value(1, "second")}})
	if _, err = mergeExistingOzonGroups(native, map[int64][]map[string]any{4: {value(1, "new outside group")}}); err == nil {
		t.Fatal("ambiguous multi-row change was accepted")
	}
}
