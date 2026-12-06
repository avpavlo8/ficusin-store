package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestOzonEditorModelPages(t *testing.T) {
	var cursors []string
	var batches [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LastID string `json:"last_id"`
			Filter struct {
				OfferIDs   []string `json:"offer_id"`
				Visibility string
			}
			Limit int
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Filter.Visibility != "ALL" || req.Limit != 100 {
			t.Errorf("unexpected request: %v %v", req, err)
		}
		switch r.URL.Path {
		case "/v3/product/list":
			cursors = append(cursors, req.LastID)
			if req.LastID == "next" {
				items := []map[string]any{{"offer_id": "second"}}
				for len(items) < 100 {
					items = append(items, map[string]any{"offer_id": "archived", "archived": true})
				}
				json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"items": items, "last_id": "terminal", "total": 200}})
				return
			}
			items := []map[string]any{{"offer_id": "first"}, {"offer_id": "discounted", "is_discounted": true}}
			for len(items) < 100 {
				items = append(items, map[string]any{"offer_id": "archived", "archived": true})
			}
			json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"items": items, "last_id": "next", "total": 200}})
		case "/v4/product/info/attributes":
			batches = append(batches, req.Filter.OfferIDs)
			fmt.Fprint(w, `{"result":[{"offer_id":"first","attributes":[{"id":9048,"values":[{"value":" Фикус "},{"value":"Фикус"},{"value":"01a074c97aed7636993f040a8a9e073c"},{"value":"01a074c9-7aed-7636-993f-040a8a9e073c"}]},{"id":85,"values":[{"value":"Бренд"}]}]},{"offer_id":"second","attributes":[{"id":9048,"values":[{"value":"D17"}]}]}],"last_id":"unused"}`)
		default:
			t.Errorf("unexpected URL %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	e := NewMarketplaceExecutor("", "client", "secret")
	e.ozonBase = server.URL
	for _, test := range []struct{ cursor, next, model string }{{"", "100:next", "Фикус"}, {"100:next", "", "D17"}} {
		raw, err := e.ReadEditorReference(t.Context(), "ozon", "models", 0, 0, 0, "", test.cursor)
		var page struct {
			Models []string
			Cursor string
		}
		if err != nil || json.Unmarshal(raw, &page) != nil || !slices.Equal(page.Models, []string{test.model}) || page.Cursor != test.next {
			t.Fatalf("cursor %q: %s (%v)", test.cursor, raw, err)
		}
	}
	if !slices.Equal(cursors, []string{"", "next"}) || len(batches) != 2 || !slices.Equal(batches[0], []string{"first"}) || !slices.Equal(batches[1], []string{"second"}) {
		t.Fatalf("cursors %v batches %v", cursors, batches)
	}
}
