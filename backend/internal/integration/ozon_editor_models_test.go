package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestOzonEditorModelPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LastID string `json:"last_id"`
			Filter map[string]string
		}
		if r.URL.Path != "/v4/product/info/attributes" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Filter["visibility"] != "ALL" {
			t.Error("expected Ozon seller catalog attributes request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.LastID == "next" {
			_, _ = w.Write([]byte(`{"result":[{"attributes":[{"id":9048,"values":[{"value":"Фикус"}]}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":[{"attributes":[{"id":9048,"values":[{"value":" Юкка "}]},{"id":85,"values":[{"value":"Бренд"}]}]},{"attributes":[{"id":9048,"values":[{"value":"Юкка"},{"value":""}]}]}],"last_id":"next"}`))
	}))
	defer server.Close()
	e := NewMarketplaceExecutor("", "client", "secret")
	e.ozonBase = server.URL
	for _, test := range []struct{ cursor, next, model string }{{"", "next", "Юкка"}, {"next", "", "Фикус"}} {
		raw, err := e.ReadEditorReference(t.Context(), "ozon", "models", 0, 0, 0, "", test.cursor)
		var result struct {
			Models []string
			Cursor string
		}
		if err != nil || json.Unmarshal(raw, &result) != nil || !slices.Equal(result.Models, []string{test.model}) || result.Cursor != test.next {
			t.Fatalf("cursor %q: %s (%v)", test.cursor, raw, err)
		}
	}
}
