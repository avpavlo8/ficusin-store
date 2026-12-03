package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
)

func TestWBPartialUploadVerifiesEachArticleBeforeRetry(t *testing.T) {
	writes, details := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes++
		}
		switch r.URL.Path {
		case "/api/v2/history/tasks":
			fmt.Fprint(w, `{"data":{"uploadID":42,"status":5}}`)
		case "/api/v2/list/goods/filter":
			nmID := r.URL.Query().Get("filterNmID")
			price, discount := 2000, 25
			if nmID == "12" {
				price, discount = 1500, 0 // same effective price, different seller terms
			}
			fmt.Fprintf(w, `{"data":{"listGoods":[{"nmID":%s,"discount":%d,"sizes":[{"price":%d,"discountedPrice":1500}]}]}}`, nmID, discount, price)
		case "/api/v2/history/goods/task":
			details++
			if r.URL.Query().Get("uploadID") != "42" {
				t.Errorf("details for wrong task: %s", r.URL)
			}
			fmt.Fprint(w, `{"data":{"uploadID":42,"historyGoods":[{"nmID":11,"status":3,"errorText":"price already set"},{"nmID":12,"status":3,"errorText":"price quarantine"},{"nmID":99,"status":3,"errorText":"other card"}]}}`)
		default:
			t.Errorf("unexpected route %s", r.URL)
		}
	}))
	defer server.Close()
	e := NewMarketplaceExecutor("token", "", "")
	e.client, e.wbBase = server.Client(), server.URL
	strike := 2000.0
	items := []procurement.ActionItem{
		{ID: 1, Channel: "wb", ExternalArticle: "11", NewValue: 1500, CompareAtValue: &strike, ExternalOperationID: "42", Attempts: priceCheckMaxAttempts},
		{ID: 2, Channel: "wb", ExternalArticle: "12", NewValue: 1500, CompareAtValue: &strike, ExternalOperationID: "42", Attempts: priceCheckMaxAttempts},
	}
	results := e.ExecuteGroup(context.Background(), items)
	if len(results) != 2 || !results[0].Result.Completed || results[0].Err != nil {
		t.Fatalf("matching card was not confirmed: %+v", results)
	}
	failed := results[1]
	if failed.Result.Completed || failed.Err == nil {
		t.Fatalf("wrong base and discount accepted: %+v", failed)
	}
	message := failed.Err.Error()
	if !strings.Contains(message, "price quarantine") || !strings.Contains(message, "12") || strings.Contains(message, "other card") {
		t.Fatalf("card-specific rejection missing: %s", message)
	}
	if details != 1 || writes != 0 {
		t.Fatalf("details=%d writes=%d", details, writes)
	}
	for i, o := range results {
		if o.ItemID != items[i].ID || o.Result.ExternalOperationID != "42" {
			t.Fatalf("lost upload or item identity: %+v", o)
		}
	}
}

func TestWBRepeatedPriceUploadReadsExistingOperationOrCard(t *testing.T) {
	for _, tc := range []struct{ name, reply, operation string }{
		{"existing upload", `{"data":{"id":42,"alreadyExists":true},"error":false}`, "42"},
		{"already set", `{"error":true,"errorText":"price already set"}`, wbPriceCheckOperation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/upload/task":
					writes++
					fmt.Fprint(w, tc.reply)
				case "/api/v2/history/tasks":
					fmt.Fprint(w, `{"data":{"uploadID":42,"status":6}}`)
				case "/api/v2/list/goods/filter":
					fmt.Fprint(w, `{"data":{"listGoods":[{"nmID":123,"discount":0,"sizes":[{"price":1500,"discountedPrice":1500}]}]}}`)
				default:
					t.Errorf("unexpected endpoint: %s", r.URL.Path)
				}
			}))
			defer server.Close()
			e := NewMarketplaceExecutor("token", "", "")
			e.client, e.wbBase = server.Client(), server.URL
			item := procurement.ActionItem{ID: 1, Channel: "wb", ExternalArticle: "123", NewValue: 1500}
			first, err := e.Execute(context.Background(), item)
			if err != nil || first.Completed || first.ExternalOperationID != tc.operation {
				t.Fatalf("first: %+v %v", first, err)
			}
			item.ExternalOperationID = first.ExternalOperationID
			last, err := e.Execute(context.Background(), item)
			if err != nil || !last.Completed || writes != 1 {
				t.Fatalf("last: %+v %v, writes=%d", last, err, writes)
			}
		})
	}
}
