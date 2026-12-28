package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestExpressQuoteAndDispatch(t *testing.T) {
	now := time.Now().In(Moscow)
	slot := time.Date(now.Year(), now.Month(), now.Day()+1, 10, 0, 0, 0, Moscow)
	accepted := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock" {
			t.Error("wrong credentials")
		}
		var in fields
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
		}
		checkCar := func(key string) {
			req, _ := in[key].(map[string]any)
			options, _ := req["cargo_options"].([]any)
			if len(options) != 1 || options[0] != "auto_courier" {
				t.Errorf("car required for %s", key)
			}
		}
		switch r.URL.Path {
		case "/offers/calculate":
			checkCar("requirements")
			if in["requirements"].(map[string]any)["skip_door_to_door"] != false {
				t.Error("door delivery required")
			}
			json.NewEncoder(w).Encode(fields{"offers": []fields{{"taxi_class": "express", "price": fields{"total_price": "100", "total_price_with_vat": "120.50", "currency": "RUB"}, "delivery_interval": fields{"from": slot.Add(time.Hour), "to": slot.Add(90 * time.Minute)}, "payload": "private", "offer_ttl": slot.Add(time.Minute)}}})
		case "/claims/create":
			checkCar("client_requirements")
			if in["skip_door_to_door"] != false {
				t.Error("door delivery must be preserved")
			}
			if in["auto_accept"] != false || in["offer_payload"] != "private" || r.URL.Query().Get("request_id") != "stable" {
				t.Error("unsafe create")
			}
			json.NewEncoder(w).Encode(fields{"id": "claim"})
		case "/claims/info":
			json.NewEncoder(w).Encode(fields{"id": "claim", "version": 2, "status": "ready_for_approval", "pricing": fields{"currency": "RUB", "offer": fields{"price_with_vat": "140.00", "valid_until": slot}}})
		case "/claims/accept":
			if in["version"] != float64(2) {
				t.Error("version")
			}
			accepted++
			w.Write([]byte("{}"))
		case "/claims/tracking-links":
			w.Write([]byte(`{"route_points":[{"type":"source","sharing_link":"https://example.org/shop"},{"type":"destination","sharing_link":"https://example.org/customer"}]}`))
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	e := &Express{"mock", server.URL + "/", server.Client()}
	box := Parcel{LengthCM: 40, WidthCM: 20, HeightCM: 20, WeightGrams: 1500}
	ctx := context.Background()
	q, err := e.quoteAt(ctx, "Ленина, 21", box, 40, slot)
	if err != nil || !q.Immediate || q.Fee != 12050 || !e.Valid(q, box, slot) || e.Valid(q, box, q.Expires) {
		t.Fatalf("quote %v %v", q, err)
	}
	tampered := q
	tampered.Fee--
	if e.Valid(tampered, box, slot) {
		t.Fatal("fee changed")
	}
	tampered = q
	tampered.Address += "1"
	if e.Valid(tampered, box, slot) {
		t.Fatal("address changed")
	}
	if _, err = e.Prepare(ctx, "stable", q, "Имя", "+70000000000", "", 1200); err != nil {
		t.Fatal(err)
	}
	c, err := e.Claim(ctx, "claim")
	if err != nil || c.Price() != 14000 || accepted != 0 {
		t.Fatal("incorrect pricing or premature acceptance")
	}
	if err = e.Accept(ctx, c); err != nil || accepted != 1 {
		t.Fatal("acceptance failed")
	}
	if e.Tracking(ctx, c.ID) != "https://example.org/customer" {
		t.Fatal("wrong tracking link")
	}
}
