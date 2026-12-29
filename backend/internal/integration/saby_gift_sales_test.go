package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGiftSalesToday(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/service/" {
			w.Write([]byte(`{"token":"test"}`))
			return
		}
		if r.Method != "GET" || r.URL.Path != "/retail/order/list" || r.URL.Query().Get("fromDateTime") != "2026-01-02 00:00:00" || r.Header.Get("X-SBISAccessToken") != "test" {
			t.Error("wrong request")
		}
		w.Write([]byte(`{"orders":[{"TotalPrice":40.50,"Payments":[{"KKTFiscalNumber":"1234567890123456","FiscalNumber":123,"CarriedWTZ":"2026-01-02T13:05:00+03:00"}],"SaleNomenclatures":[{"Name":"Подарочный сертификат Фикусин","SerialNumber":"001","Quantity":1,"TotalPrice":40.50}]}]}`))
	}))
	defer server.Close()
	c := NewSabyClient("client", "secret", "key", 278, 6)
	c.authURL, c.apiBase, c.client = server.URL+"/oauth/service/", server.URL, server.Client()
	got, e := c.GiftSales(context.Background(), time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC))
	if e != nil || len(got) != 1 || got[0] != (GiftSale{Number: "001", Receipt: "1234567890123456/123", Time: "13:05", Amount: 4050}) {
		t.Fatal(got, e)
	}
}
func TestGiftSaleExcludesReturnsAndAmbiguity(t *testing.T) {
	for _, field := range []string{"Return", "Refused", "Nonfiscal", "mixed", "serial", "other", "wrongTotal"} {
		p := map[string]any{"KKTFiscalNumber": "1234567890123456", "FiscalNumber": 123, "CarriedWTZ": "2026-01-02 13:05"}
		l := map[string]any{"Name": "Подарочный сертификат Фикусин", "SerialNumber": "001", "Quantity": 1, "TotalPrice": 40}
		o := map[string]any{"Payments": []any{p}, "SaleNomenclatures": []any{l}, "TotalPrice": 40}
		if _, ok := giftSaleFromOrder(o, "2026-01-02"); !ok {
			t.Fatal("baseline")
		}
		switch field {
		case "Return":
			o[field] = true
		case "Refused":
			l[field] = true
		case "Nonfiscal":
			p[field] = true
		case "mixed":
			o["Payments"] = []any{p, p}
		case "serial":
			l["SerialNumber"] = 1
		case "other":
			l["Name"] = "Перлит"
		case "wrongTotal":
			o["TotalPrice"] = 41
		}
		if _, ok := giftSaleFromOrder(o, "2026-01-02"); ok {
			t.Fatal(field)
		}
	}
}

func TestGiftFullPayment(t *testing.T) {
	p := map[string]any{"PayCertificate": float64(50), "CertificateSum": float64(50), "KKTFiscalNumber": "1234567890123456", "FiscalNumber": float64(25), "CarriedWTZ": "2026-01-02 12:00", "Nonfiscal": false}
	o := map[string]any{"Number": float64(23), "Return": false, "Payments": []any{p}, "TotalPrice": float64(50), "ClosedWTZ": "2026-01-02 12:02:11"}
	if sale, ok := giftPaymentFromOrder(o, "2026-01-02"); !ok || sale.PaymentOrder != "23" || sale.Amount != 5000 || sale.Time != "12:02" {
		t.Fatal(sale)
	}
	p["PayCertificate"] = float64(10)
	if _, ok := giftPaymentFromOrder(o, "2026-01-02"); ok {
		t.Fatal("inconsistent payment")
	}
	p["CertificateSum"] = float64(10)
	if sale, ok := giftPaymentFromOrder(o, "2026-01-02"); !ok || !sale.Mixed || sale.Amount != 1000 {
		t.Fatal("mixed payment", sale)
	}
	o["Return"] = true
	if _, ok := giftPaymentFromOrder(o, "2026-01-02"); ok {
		t.Fatal("return")
	}
}
