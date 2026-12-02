package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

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
		{"different ID via article", false, []string{"82", "самшит"}, []string{empty, strings.Replace(card, `"nmID":82`, `"nmID":81`, 1)}, "другой nmID"},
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
			}
			if !slices.Equal(queries, tc.queries) {
				t.Fatalf("поисковые запросы: %v, ожидали %v", queries, tc.queries)
			}
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || id != "" {
					t.Fatalf("ошибка %v, идентификатор %q", err, id)
				}
			} else if err != nil || name != "Большой самшит" || description != "Описание D17" || id != "82" {
				t.Fatalf("карточка: %q, %q, %q, ошибка %v", name, description, id, err)
			}
		})
	}
}
