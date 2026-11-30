package integration

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFlowwowStockOnlyConfirmsRefusedZeroForSameHiddenCard(t *testing.T) {
	const refused = "Товар не может иметь доступное количество"
	for _, tc := range []struct {
		name, message, card string
		stock, reads        int
		accepted            bool
	}{
		{"hidden zero", refused, `{"offerId":"SITE-1","productId":10,"isActive":false,"stock":0}`, 0, 1, true},
		{"active zero", refused, `{"offerId":"SITE-1","productId":10,"isActive":true,"stock":0}`, 0, 1, false},
		{"missing activity", refused, `{"offerId":"SITE-1","productId":10,"stock":0}`, 0, 1, false},
		{"missing stock", refused, `{"offerId":"SITE-1","productId":10,"isActive":false}`, 0, 1, false},
		{"hidden positive", refused, `{"offerId":"SITE-1","productId":10,"isActive":false,"stock":2}`, 0, 1, false},
		{"wrong card ID", refused, `{"offerId":"SITE-1","productId":11,"isActive":false,"stock":0}`, 0, 1, false},
		{"wrong offer ID", refused, `{"offerId":"SITE-2","productId":10,"isActive":false,"stock":0}`, 0, 1, false},
		{"archived card", refused, `{"offerId":"SITE-1","productId":10,"isArchived":true,"isActive":false,"stock":0}`, 0, 1, false},
		{"other error", "Склад недоступен", `{"offerId":"SITE-1","productId":10,"isActive":false,"stock":0}`, 0, 0, false},
		{"positive desired stock", refused, `{"offerId":"SITE-1","productId":10,"isActive":false,"stock":0}`, 2, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewFlowwowClient("secret", "255831")
			writes, reads := 0, 0
			client.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				var body string
				switch {
				case r.Method == http.MethodPut && r.URL.Path == "/apiseller/stocks/put":
					writes++
					encoded, _ := json.Marshal(tc.message)
					body = `{"data":[],"errors":[{"offerId":"SITE-1","productId":10,"message":` + string(encoded) + `}]}`
				case r.Method == http.MethodPost && r.URL.Path == "/apiseller/products":
					reads++
					var filter struct {
						ProductIDs  []int64 `json:"productIds"`
						WithArchive *bool   `json:"withArchive"`
					}
					if err := json.NewDecoder(r.Body).Decode(&filter); err != nil || len(filter.ProductIDs) != 1 || filter.ProductIDs[0] != 10 || filter.WithArchive == nil || *filter.WithArchive {
						t.Fatalf("readback must target the exact non-archived card: %+v, %v", filter, err)
					}
					body = `{"items":[` + tc.card + `]}`
				default:
					t.Fatalf("unexpected seller request %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			err := client.SyncStock(context.Background(), "SITE-1", "10", tc.stock)
			if writes != 1 || reads != tc.reads || (err == nil) != tc.accepted {
				t.Fatalf("writes=%d, reads=%d, error=%v", writes, reads, err)
			}
			var validation *FlowwowValidationError
			if !tc.accepted && (!errors.As(err, &validation) || validation.Message != "Flowwow: товар не принят — "+tc.message) {
				t.Fatalf("original refusal lost: %v", err)
			}
		})
	}
}
