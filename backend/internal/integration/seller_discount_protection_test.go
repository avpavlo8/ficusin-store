package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestOzonProtectsOnlyLossMakingParticipation(t *testing.T) {
	for _, harmful := range []bool{false, true} {
		t.Run(fmt.Sprint(harmful), func(t *testing.T) {
			seller := 1000
			if harmful {
				seller = 900
			}
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v5/product/info/prices":
					fmt.Fprintf(w, `{"items":[{"product_id":42,"offer_id":"plant","price":{"price":"1000","marketing_price":"800","marketing_seller_price":%d,"min_price":"1000","min_price_for_auto_actions_enabled":true,"currency_code":"RUB"}}]}`, seller)
				case "/v1/actions":
					fmt.Fprint(w, `{"result":[{"id":11,"is_participating":true},{"id":22,"is_participating":true}]}`)
				case "/v2/actions/products":
					var req struct {
						Action int64 `json:"action_id"`
					}
					json.NewDecoder(r.Body).Decode(&req)
					price := 1000
					if req.Action == 22 {
						price = seller
					}
					fmt.Fprintf(w, `{"products":[{"id":999,"action_price":{"amount":"1","currency":"RUB"}},{"id":42,"action_price":{"amount":"%d","currency":"RUB"}}]}`, price)
				case "/v1/actions/products/update":
					var req struct {
						Action   int64 `json:"action_id"`
						Products []struct {
							ID    int64       `json:"product_id"`
							Price actionMoney `json:"action_price"`
						} `json:"products"`
					}
					json.NewDecoder(r.Body).Decode(&req)
					if req.Action != 22 || len(req.Products) != 1 || req.Products[0].ID != 42 || req.Products[0].Price.Currency != "RUB" || req.Products[0].Price.Amount != 1000 {
						t.Errorf("changed neutral promotion or wrong price: %+v", req)
					}
					seller = 1000
					writes++
					fmt.Fprint(w, `{"active_product_ids":[42]}`)
				default:
					t.Errorf("unexpected write or read %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			executor := NewMarketplaceExecutor("wb", "test", "test")
			executor.ozonBase = server.URL
			executor.client = server.Client()
			p := &EditorPricePublisher{Marketplaces: executor}
			req := ce.Request{Action: "price", Price: &ce.PriceRequest{Automatic: true, SellerProtection: true, TargetID: "plant", PriceMinor: 100000}}
			status := runDiscountSteps(t, p, "ozon", req)
			want := 0
			if harmful {
				want = 1
			}
			if status != "synced" || writes != want {
				t.Fatalf("status=%s writes=%d", status, writes)
			}
		})
	}
}

func runDiscountSteps(t *testing.T, p *EditorPricePublisher, ch string, req ce.Request) string {
	t.Helper()
	var progress ce.Progress
	for i := 0; i < 8; i++ {
		res, err := p.Advance(context.Background(), ch, req, progress)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "queued" {
			return res.Status
		}
		progress = res.Progress
	}
	t.Fatal("no confirmed result")
	return ""
}

func TestWBProtectionLeavesRetailPriceAndPlatformBenefitsAlone(t *testing.T) {
	club := 10
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/list/goods/filter":
			fmt.Fprintf(w, `{"data":{"listGoods":[{"nmID":123,"currencyIsoCode4217":"RUB","discount":0,"clubDiscount":%d,"sizes":[{"price":1000,"discountedPrice":1000,"clubDiscountedPrice":%d}]}]}}`, club, 10*(100-club))
		case "/api/v2/upload/task/club-discount":
			var req struct {
				Data []map[string]int64 `json:"data"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if len(req.Data) != 1 || len(req.Data[0]) != 2 || req.Data[0]["nmID"] != 123 {
				t.Errorf("unexpected WB fields: %+v", req)
			} else if d, ok := req.Data[0]["clubDiscount"]; !ok || d != 0 {
				t.Errorf("unexpected discount: %+v", req)
			}
			club = 0
			writes++
			fmt.Fprint(w, `{"error":false,"data":{"id":4}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	executor := NewMarketplaceExecutor("wb", "test", "test")
	executor.wbBase = server.URL
	executor.client = server.Client()
	p := &EditorPricePublisher{Marketplaces: executor}
	req := ce.Request{Action: "price", Price: &ce.PriceRequest{Automatic: true, SellerProtection: true, TargetID: "123", PriceMinor: 100000}}
	if runDiscountSteps(t, p, "wb", req) != "synced" || runDiscountSteps(t, p, "wb", req) != "synced" || writes != 1 {
		t.Fatalf("WB writes=%d", writes)
	}
}

func TestOzonFloorPreservesNeutralPromotionAndBuyerDiscount(t *testing.T) {
	floor, enabled, writes := 0, false, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v5/product/info/prices":
			fmt.Fprintf(w, `{"items":[{"product_id":42,"offer_id":"plant","price":{"price":1000,"marketing_price":900,"marketing_seller_price":1000,"min_price":%d,"currency_code":"RUB"}}]}`, floor)
		case "/v1/product/action/timer/status":
			fmt.Fprintf(w, `{"statuses":[{"product_id":"42","min_price_for_auto_actions_enabled":%t}]}`, enabled)
		case "/v1/product/import/prices":
			var body struct {
				Prices []map[string]any `json:"prices"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Prices) != 1 {
				t.Error("invalid price payload", err)
				return
			}
			fields := body.Prices[0]
			if len(fields) != 5 || fields["price"] != "1000.00" || fields["offer_id"] != "plant" || fields["min_price"] != "1000.00" || fields["min_price_for_auto_actions_enabled"] != true {
				t.Errorf("unexpected price change: %v", fields)
			}
			floor, enabled = 1000, true
			writes++
			fmt.Fprint(w, `{"result":[{"updated":true}]}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	e := NewMarketplaceExecutor("wb", "test", "test")
	e.ozonBase, e.client = server.URL, server.Client()
	p := &EditorPricePublisher{Marketplaces: e}
	req := ce.Request{Action: "price", Price: &ce.PriceRequest{Automatic: true, SellerProtection: true, TargetID: "plant", PriceMinor: 100000}}
	if got := runDiscountSteps(t, p, "ozon", req); got != "synced" || writes != 1 {
		t.Fatalf("status=%s writes=%d", got, writes)
	}
}

func TestWBAutomaticPriceIgnoresFortyPercentPlatformDiscount(t *testing.T) {
	// WB reports the buyer benefit in sales statistics, separately from seller prices.
	saleDate := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	writes, priceReads := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes++
			t.Errorf("unexpected write: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected write", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/v1/supplier/sales":
			fmt.Fprint(w, `[{"nmId":123,"saleID":"S1","srid":"order1","date":"2026-12-01T12:00:00","spp":40,"priceWithDisc":1000,"finishedPrice":600}]`)
		case "/api/v2/list/goods/filter":
			priceReads++
			fmt.Fprint(w, `{"data":{"listGoods":[{"nmID":123,"currencyIsoCode4217":"RUB","discount":20,"clubDiscount":0,"sizes":[{"price":1250,"discountedPrice":1000,"clubDiscountedPrice":1000}]}]}}`)
		default:
			t.Errorf("unexpected read %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	e := NewMarketplaceExecutor("test", "", "")
	e.wbBase, e.wbReportsBase, e.client = server.URL, server.URL, server.Client()
	sales, err := e.FetchSales(context.Background(), "wb", saleDate, saleDate.Add(24*time.Hour))
	if err != nil || len(sales) != 1 || sales[0].GrossRUB != 600 {
		t.Fatalf("unexpected buyer price: %+v, %v", sales, err)
	}
	p := &EditorPricePublisher{Marketplaces: e}
	target := int64(100000)
	for _, protection := range []bool{false, true} {
		req := ce.Request{Action: "price", Price: &ce.PriceRequest{Automatic: true, SellerProtection: protection, PreviousMinor: &target, TargetID: "123", PriceMinor: target}}
		if got := runDiscountSteps(t, p, "wb", req); got != "synced" {
			t.Fatalf("protection=%v: %s", protection, got)
		}
	}
	if writes != 0 || priceReads != 2 {
		t.Fatalf("writes=%d price reads=%d", writes, priceReads)
	}
}

func TestWBIncompleteOrInconsistentPricesBlockPreparedWrites(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"missing currency", "currencyIsoCode4217", nil}, {"wrong currency", "currencyIsoCode4217", "KZT"},
		{"missing club percentage", "clubDiscount", nil}, {"missing seller percentage", "discount", nil},
		{"missing club price", "clubDiscountedPrice", nil}, {"club price mismatch", "clubDiscountedPrice", 951},
		{"missing base", "price", nil}, {"seller price mismatch", "discountedPrice", 999},
		{"empty amount", "clubDiscountedPrice", ""}, {"fraction of kopeck", "clubDiscountedPrice", 900.001},
		{"second size missing club price", "sizes", []any{map[string]int{"price": 1000, "discountedPrice": 1000, "clubDiscountedPrice": 900}, map[string]int{"price": 1000, "discountedPrice": 1000}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			size := map[string]any{"price": 1000, "discountedPrice": 1000, "clubDiscountedPrice": 900}
			card := map[string]any{"nmID": 123, "currencyIsoCode4217": "RUB", "discount": 0, "clubDiscount": 10, "sizes": []any{size}}
			fields := size
			if _, ok := card[tc.field]; ok {
				fields = card
			}
			if tc.value == nil {
				delete(fields, tc.field)
			} else {
				fields[tc.field] = tc.value
			}
			reads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v2/list/goods/filter" {
					t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected call", 400)
					return
				}
				reads++
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"listGoods": []any{card}}})
			}))
			defer server.Close()
			e := NewMarketplaceExecutor("test", "", "")
			e.wbBase, e.client = server.URL, server.Client()
			p := &EditorPricePublisher{Marketplaces: e}
			previous := int64(100000)
			for _, protection := range []bool{false, true} {
				target := int64(105000)
				if protection {
					target = previous
				}
				req := ce.Request{Action: "price", Price: &ce.PriceRequest{Automatic: true, SellerProtection: protection, PreviousMinor: &previous, TargetID: "123", PriceMinor: target}}
				if _, err := p.Advance(context.Background(), "wb", req, ce.Progress{Stage: "price-send", Native: json.RawMessage(`{"Kind":"wb-club"}`)}); err == nil {
					t.Fatal("unconfirmed read allowed")
				}
			}
			if reads != 2 {
				t.Fatalf("reads=%d", reads)
			}
		})
	}
}
