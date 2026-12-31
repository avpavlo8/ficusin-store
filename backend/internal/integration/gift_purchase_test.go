package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestGiftPurchase(t *testing.T) {
	c := NewYooKassaClient("fixture", "fixture", 0, 1)
	a := GiftAttempt{"order-1", 245000}
	req, err := c.GiftRequest(a, "test@example.org")
	if err != nil {
		t.Fatal(err)
	}
	const success = `{"id":"pay-1","test":false,"paid":true,"status":"succeeded","receipt_registration":"succeeded","metadata":{"gift_attempt":"order-1"},"amount":{"value":"2450.00","currency":"RUB"}}`
	response := success
	c.httpClient.Transport = yooKassaRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			item := body["receipt"].(map[string]any)["items"].([]any)[0].(map[string]any)
			if r.Header.Get("Idempotence-Key") != "gift-order-1" || body["capture"] != false || item["payment_subject"] != "payment" || item["payment_mode"] != "advance" || body["metadata"].(map[string]any)["gift_attempt"] != a.ID || item["amount"].(map[string]any)["value"] != "2450.00" {
				t.Fatal(body)
			}
		} else if r.Method != "GET" || r.URL.Path != "/v3/payments/pay-1" {
			t.Fatal(r.URL)
		}
		return yooKassaTestResponse(response), nil
	})
	if _, err = c.CreatePayment(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if err = c.VerifyGiftPayment(t.Context(), a, "pay-1"); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"2450", "2400"}, {"order-1", "order-2"}, {"pay-1", "pay-2"}, {"false", "true"}, {"true", "false"}, {"succeeded", "waiting_for_capture"}, {`"receipt_registration":"succeeded"`, `"receipt_registration":"pending"`}, {"RUB", "USD"}} {
		response = strings.Replace(success, pair[0], pair[1], 1)
		if c.VerifyGiftPayment(t.Context(), a, "pay-1") == nil {
			t.Fatal(pair)
		}
	}
}
