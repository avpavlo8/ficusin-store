package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditorSellerArticleRequiresCompleteSearch(t *testing.T) {
	for _, tc := range []struct {
		ch, wire string
		absent   bool
	}{
		{"ozon", `{"items":[]}`, true}, {"wb", `{"cards":[]}`, true}, {"flowwow", `{"items":[],"total":0}`, true},
		{"wb", `{"cards":[],"cursor":{"total":5}}`, false},
		{"ozon", `{}`, false}, {"wb", `{}`, false}, {"flowwow", `{}`, false},
		{"ozon", `{"items":[{"id":21,"offer_id":"19"}]}`, false},
		{"wb", `{"cards":[{"nmID":0,"vendorCode":"81"}]}`, false},
		{"flowwow", `{"total":2,"items":[{"productId":31,"offerId":"81","type":1,"subCategoryId":14}]}`, false},
	} {
		t.Run(tc.ch+tc.wire, func(t *testing.T) {
			requests := 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				var q map[string]any
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				switch tc.ch {
				case "ozon":
					if r.URL.Path != "/v3/product/info/list" || fmt.Sprint(q["offer_id"]) != "[81]" {
						t.Fatalf("wrong seller lookup %+v", q)
					}
				case "wb":
					if r.URL.Path != "/content/v2/get/cards/list" || q["settings"].(map[string]any)["filter"].(map[string]any)["textSearch"] != "81" {
						t.Fatalf("wrong WB search %+v", q)
					}
				case "flowwow":
					if r.URL.Path != "/apiseller/products" || fmt.Sprint(q["offerIds"]) != "[81]" || q["withArchive"] != true {
						t.Fatalf("wrong Flowwow search %+v", q)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.wire)
			})
			var err error
			if tc.ch == "flowwow" {
				c := NewMockFlowwowClient()
				c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, r)
					return w.Result(), nil
				})
				_, err = c.ReadEditorCardByArticle(context.Background(), tc.ch, "81")
			} else {
				srv := httptest.NewServer(handler)
				defer srv.Close()
				e := NewMarketplaceExecutor("test", "test", "test")
				e.wbContentBase, e.ozonBase = srv.URL, srv.URL
				_, err = e.ReadEditorCardByArticle(context.Background(), tc.ch, "81")
			}
			if requests != 1 || (err == nil) != tc.absent {
				t.Fatalf("absent=%t reads=%d err=%v", tc.absent, requests, err)
			}
		})
	}
}

func TestFlowwowArticleHydratesExactActiveListing(t *testing.T) {
	c := NewMockFlowwowClient()
	c.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/apiseller/products" {
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"total":1,"items":[{"productId":70081,"offerId":"81","type":1,"subCategoryId":14,"name":"Самшит D13","description":"Описание D13","properties":{"height":{"val":25,"measure":3}}}]}`))}, nil
	})
	card, err := c.ReadEditorCardByArticle(context.Background(), "flowwow", "81")
	if err != nil || card == nil || card.ExternalIDs.ProductID != "70081" || card.Card.Name != "Самшит D13" || card.Card.Channel.Category.ID != "14" || card.Card.Channel.Attributes["height"] == nil {
		t.Fatalf("%+v %v", card, err)
	}
}
