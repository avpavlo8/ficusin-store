package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestWBContentAndPackagingUpdateDoNotTransmitPrices(t *testing.T) {
	ctx := context.Background()
	for _, packagingOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("packaging=%v", packagingOnly), func(t *testing.T) {
			p := NewMockCatalog()
			r := cardFixture("wb")
			var progress ce.Progress
			for range 20 {
				out, err := p.Advance(ctx, "wb", r, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = out.Progress
				if out.Status == "created" {
					break
				}
			}
			transport := p.Executor.client.Transport.(*catalogMockTransport)
			key := "wb:" + r.SellerArticle("wb")
			card := transport.cards[key]
			card.Document["sizes"] = []any{map[string]any{"chrtID": 42, "techSize": "0", "price": 9555, "skus": []string{r.Barcode}}}
			transport.cards[key] = card
			writes := 0
			p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "/api/v2/") {
					t.Fatalf("content accessed pricing API: %s", req.URL.Path)
				}
				if req.URL.Path == "/content/v2/cards/update" {
					writes++
					body, err := io.ReadAll(req.Body)
					if err != nil {
						t.Fatal(err)
					}
					req.Body = io.NopCloser(strings.NewReader(string(body)))
					var rows []struct {
						Sizes []map[string]any `json:"sizes"`
					}
					if err := json.Unmarshal(body, &rows); err != nil || len(rows) != 1 || len(rows[0].Sizes) != 1 {
						t.Fatalf("invalid update: %s", body)
					}
					size := rows[0].Sizes[0]
					if _, hasPrice := size["price"]; hasPrice || size["chrtID"] != float64(42) || size["skus"].([]any)[0] != r.Barcode {
						t.Fatalf("wrong size: %+v", size)
					}
				}
				return transport.RoundTrip(req)
			})
			r.Action, r.ExistingID, r.WBPrice, r.PackagingOnly = "update", progress.IDs.ProductID, "", packagingOnly
			r.Packaging.Width += 1
			progress = ce.Progress{}
			for i := 0; i < 10 && writes == 0; i++ {
				out, err := p.Advance(ctx, "wb", r, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = out.Progress
			}
			if writes != 1 {
				t.Fatalf("actual content writes = %d", writes)
			}
		})
	}
}

func TestWBPriceReaderDistinguishesUnpricedCardFromIncompleteResponse(t *testing.T) {
	for _, tc := range []struct {
		name, reply   string
		unset, failed bool
	}{
		{"zero", `[{"nmID":123,"currencyIsoCode4217":"RUB","discount":0,"clubDiscount":0,"sizes":[{"price":0,"discountedPrice":0,"clubDiscountedPrice":0}]}]`, true, false},
		{"missing", `[]`, false, true},
		{"another card", `[{"nmID":124,"sizes":[{"price":0,"discountedPrice":0,"clubDiscountedPrice":0}]}]`, false, true},
		{"empty", `[{"nmID":123,"currencyIsoCode4217":"RUB","discount":0,"clubDiscount":0,"sizes":[]}]`, false, true},
		{"unknown", `[{"nmID":123,"currencyIsoCode4217":"RUB","discount":0,"clubDiscount":0,"sizes":[{}]}]`, false, true},
		{"multiple prices", `[{"nmID":123,"currencyIsoCode4217":"RUB","discount":0,"clubDiscount":0,"sizes":[{"price":0,"discountedPrice":0,"clubDiscountedPrice":0},{"price":100,"discountedPrice":100,"clubDiscountedPrice":100}]}]`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := NewMockCatalog().Executor
			executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"listGoods":` + tc.reply + `}}`)), Header: make(http.Header)}, nil
			})
			read, err := (&EditorPricePublisher{Marketplaces: executor}).ReadSellerPrice(context.Background(), "wb", "123", "")
			if (err != nil) != tc.failed || read.Unset != tc.unset {
				t.Fatalf("read %+v, error %v", read, err)
			}
		})
	}
}

func TestWBConfirmedPriceCanDecreaseIncreaseOrStartFromExplicitZero(t *testing.T) {
	for _, old := range []float64{2500, 100, 0} {
		t.Run(fmt.Sprint(old), func(t *testing.T) {
			ctx := context.Background()
			executor := NewMockCatalog().Executor
			transport := executor.client.Transport.(*catalogMockTransport)
			transport.cards["wb:plant"] = mockCard{ID: 124, Offer: "plant", Price: old, BasePrice: old}
			writes := 0
			executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v2/upload/task" {
					writes++
				}
				return transport.RoundTrip(req)
			})
			p := &EditorPricePublisher{Marketplaces: executor, Mock: true}
			was, compare := int64(old*100), int64(200000)
			r := ce.Request{Action: "price", Price: &ce.PriceRequest{TargetID: "124", PreviousMinor: &was, PriceMinor: 150000, CompareAtMinor: &compare}}
			var progress ce.Progress
			var result ce.Result
			for range 4 {
				var err error
				result, err = p.Advance(ctx, "wb", r, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = result.Progress
			}
			card := transport.cards["wb:plant"]
			if writes != 1 || result.Status != "synced" || card.BasePrice != 2000 || card.Discount != 25 || card.Price != 1500 {
				t.Fatalf("writes=%d result=%+v applied=%+v", writes, result, card)
			}
		})
	}
}

func TestWBRecoveryReadbackVerifiesApprovedBaseAndDiscount(t *testing.T) {
	ctx := context.Background()
	p := NewMockCatalog()
	r := cardFixture("wb")
	r.Action = "create"
	r.WBInitialPrice = &ce.WBInitialPrice{BaseRubles: 2000, Discount: 25}
	tr := p.Executor.client.Transport.(*catalogMockTransport)
	key := "wb:" + r.SellerArticle("wb")
	card := mockCard{ID: 123, Offer: r.SellerArticle("wb"), Barcode: r.Barcode, Images: r.Images, Price: 1500, BasePrice: 1500}
	tr.cards[key] = card
	state := ce.Progress{Stage: "price-readback", IDs: ce.RemoteIDs{ProductID: "123", OfferID: card.Offer}}
	got, err := p.Advance(ctx, "wb", r, state)
	if err != nil || got.Status != "queued" || got.Progress.Stage != "price-readback" {
		t.Fatalf("same effective price with wrong base and discount: %+v, %v", got, err)
	}
	card.BasePrice, card.Discount = 2000, 25
	tr.cards[key] = card
	got, err = p.Advance(ctx, "wb", r, got.Progress)
	if err != nil || got.Status != "created" {
		t.Fatalf("correct tuple: %+v, %v", got, err)
	}
}

func TestWBPublicationAlreadySetVerifiesWithoutResubmitting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		message string
		fail    bool
	}{
		{"already set", 400, "Specified prices and discounts are already set", false},
		{"business response", 200, "Specified prices and discounts are already set", false},
		{"other bad request", 400, "Invalid discount", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			p := NewMockCatalog()
			r := cardFixture("wb")
			r.Action, r.WBPrice = "create", "1500"
			tr := p.Executor.client.Transport.(*catalogMockTransport)
			key := "wb:" + r.SellerArticle("wb")
			card := mockCard{ID: 123, Offer: r.SellerArticle("wb"), Barcode: r.Barcode, Images: r.Images, Price: 1500, BasePrice: 2000, Discount: 25}
			tr.cards[key] = card
			writes := 0
			p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/api/v2/upload/task" {
					return tr.RoundTrip(req)
				}
				writes++
				body := fmt.Sprintf(`{"data":null,"error":true,"errorText":%q}`, tc.message)
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})
			state := ce.Progress{Stage: "price", IDs: ce.RemoteIDs{ProductID: "123", OfferID: card.Offer}}
			got, err := p.Advance(ctx, "wb", r, state)
			if tc.fail {
				if err == nil || !strings.Contains(err.Error(), tc.message) {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err != nil || got.Progress.Stage != "price-readback" || got.Status != "queued" {
				t.Fatalf("upload: %+v %v", got, err)
			}
			got, err = p.Advance(ctx, "wb", r, got.Progress)
			if err != nil || got.Status != "queued" || got.Progress.Stage != "price-readback" {
				t.Fatalf("wrong base and discount accepted: %+v %v", got, err)
			}
			card.BasePrice, card.Discount = 1500, 0
			tr.cards[key] = card
			got, err = p.Advance(ctx, "wb", r, got.Progress)
			if err != nil || got.Status != "created" || writes != 1 {
				t.Fatalf("confirmation: %+v %v, writes=%d", got, err, writes)
			}
		})
	}
}

func TestWBTitlePreservesMediaAndReadsBack(t *testing.T) {
	p := NewMockCatalog()
	writes := 0
	title := "old"
	p.Executor.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		var response string
		switch req.URL.Path {
		case "/content/v2/get/cards/list":
			response = fmt.Sprintf(`{"cards":[{"nmID":123,"vendorCode":"olive","sizes":[{"price":200,"skus":["456"]}],"title":%q,"dimensions":{"width":11},"characteristics":[{"id":123}],"brand":"a","description":"saved","photos":[],"video":"player","imtID":98}]}`, title)
		case "/content/v2/cards/update":
			writes++
			body, _ := io.ReadAll(req.Body)
			for _, key := range []string{"price", "photos", "video", "imtID"} {
				if strings.Contains(string(body), key) {
					t.Fatal(string(body))
				}
			}
			for _, value := range []string{"saved", "456", "width", "new", "olive", "characteristics"} {
				if !strings.Contains(string(body), value) {
					t.Fatal(string(body))
				}
			}
			response = `{"error":false}`
		default:
			t.Fatal(req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{}}, nil
	})
	s := ce.Progress{Stage: ce.WBTitleWrite, WBSiteTitle: "new", IDs: ce.RemoteIDs{ProductID: "123", OfferID: "wrong", Barcode: "456"}}
	advance := func() ce.Result {
		result, err := p.Advance(context.Background(), "wb", ce.Request{}, s)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if advance().Status != "needs_attention" || writes != 0 {
		t.Fatal("wrong article")
	}
	s.IDs.OfferID = "olive"
	s = advance().Progress
	if s.Stage != ce.WBTitleRead || advance().Status != "queued" || writes != 1 {
		t.Fatalf("writes=%d stage=%s", writes, s.Stage)
	}
	title = "new"
	if result := advance(); result.Progress.WBTitleConfirmed != "new" || result.Status != "needs_attention" || writes != 1 {
		t.Fatal(result)
	}
}

func TestWBTitleHeight(t *testing.T) {
	for _, value := range []any{38.0, []any{"38"}} {
		plant := map[string]any{"id": 5147018.0, "value": value}
		box := map[string]any{"id": 90846.0, "value": 50.0}
		card := map[string]any{"characteristics": []any{plant, box}}
		if changed, ok := wbMatchPlantHeight(card, 30); !changed || !ok || box["value"] != 50.0 {
			t.Fatal(card)
		}
		if changed, ok := wbMatchPlantHeight(card, 30); changed || !ok {
			t.Fatal(card)
		}
		card["characteristics"] = []any{box}
		if _, ok := wbMatchPlantHeight(card, 30); ok {
			t.Fatal("missing field")
		}
	}
}
