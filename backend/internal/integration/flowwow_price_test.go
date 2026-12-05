package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestConfirmedFlowwowPriceReadsAndChangesOnlyPrice(t *testing.T) {
	ctx := context.Background()
	c := NewMockFlowwowClient()
	product := flowwowFixtureRequest()
	p := ce.Progress{}
	for i := 0; i < 3; i++ {
		r, e := c.Advance(ctx, "flowwow", product, p)
		if e != nil {
			t.Fatal(e)
		}
		p = r.Progress
	}
	seller := &EditorPricePublisher{Flowwow: c}
	remote := p.IDs.ProductID
	original, e := seller.ReadSellerPrice(ctx, "flowwow", remote, product.SKU)
	if e != nil {
		t.Fatal(e)
	}
	different := int64(10000)
	req := ce.Request{Action: "price", ExistingID: product.SKU, Price: &ce.PriceRequest{PriceMinor: 147800, TargetID: remote, FlowwowShop: original.Shop, FlowwowCategory: original.Category, PreviousMinor: &different}}
	r, e := seller.Advance(ctx, "flowwow", req, ce.Progress{})
	if e != nil || r.Status != "failed" {
		t.Fatalf("stale comparison %+v %v", r, e)
	}
	req.Price.PreviousMinor = &original.Minor
	p = ce.Progress{}
	for i := 0; i < 3; i++ {
		r, e = seller.Advance(ctx, "flowwow", req, p)
		if e != nil {
			t.Fatal(e)
		}
		p = r.Progress
	}
	if r.Status != "synced" {
		t.Fatal(r)
	}
	actual, e := c.find(ctx, product.SKU, remote)
	if e != nil || actual == nil || fmt.Sprint(actual.ProductID) != remote || !flowwowPriceEqual(actual.Price, 147800) || actual.Name != product.Name || actual.Stock != 5 {
		t.Fatal(actual, e)
	}
	// A seller discount on the card lowers proceeds even when the published base is unchanged.
	if _, e = c.batch(ctx, "PUT", "prices/put", "offers", map[string]any{"offerId": product.SKU, "price": "1478.00", "discount": "10"}); e != nil {
		t.Fatal(e)
	}
	discounted, e := seller.ReadSellerPrice(ctx, "flowwow", remote, product.SKU)
	if e != nil || discounted.Minor != 133020 {
		t.Fatalf("effective price: %+v %v", discounted, e)
	}
	req.Price.PreviousMinor = &discounted.Minor
	req.Price.Automatic = true
	if runDiscountSteps(t, seller, "flowwow", req) != "synced" {
		t.Fatal("discount not reconciled")
	}
	actual, e = c.find(ctx, product.SKU, remote)
	if e != nil || actual.Discount != "0" || actual.Price != "1478.00" {
		t.Fatalf("unexpected protected price: %+v %v", actual, e)
	}

}

func TestFlowwowPricesBatchChecksEachLinkedSize(t *testing.T) {
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	targets := map[string]string{"invalid": "wrong"}
	for i := 1; i <= 53; i++ {
		offer := fmt.Sprintf("size-%d", i)
		targets[fmt.Sprint(i)] = offer
		card := FlowwowProduct{ProductID: int64(i), OfferID: offer, Price: "1490.99", Currency: "RUB", SubCategoryID: 14}
		switch i {
		case 1:
			card.Discount = "15"
		case 2:
			card.OfferID = "different-size"
		case 3:
			card.IsArchived = true
		case 4:
			mock.cards["another-id-4"] = card
		case 5:
			continue
		}
		mock.cards[offer] = card
	}
	calls := 0
	client.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/apiseller/products" {
			t.Fatalf("unexpected marketplace operation %s", r.URL.Path)
		}
		return mock.RoundTrip(r)
	})
	prices, err := (&EditorPricePublisher{Flowwow: client}).ReadFlowwowSellerPrices(context.Background(), targets)
	if err != nil || calls != 2 || len(prices) != 48 {
		t.Fatalf("calls=%d confirmed=%d error=%v", calls, len(prices), err)
	}
	for i := 1; i <= 53; i++ {
		price, ok := prices[fmt.Sprint(i)]
		if ok != (i > 5) || ok && (price.Minor != 149099 || price.Category != 14 || price.Shop != "255831") {
			t.Fatalf("id=%d readback=%+v found=%v", i, price, ok)
		}
	}
}

func TestFlowwowPriceReadsAcrossWriteBoundary(t *testing.T) {
	for _, scenario := range []string{"temporary read lock", "failed initial read", "failed read before put", "failed confirmation read", "lost put reply", "locked put", "stale previous price", "wrong discount", "other target", "read service unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			c := NewFlowwowClient("private", "42")
			previous := int64(10000)
			r := ce.Request{Action: "price", ExistingID: "offer", Price: &ce.PriceRequest{PreviousMinor: &previous, PriceMinor: 15000, TargetID: "35", FlowwowShop: "42", FlowwowCategory: 14}}
			s := ce.Progress{}
			if scenario == "failed read before put" || scenario == "lost put reply" || scenario == "locked put" {
				s.Stage = "price-send"
			}
			if scenario == "failed confirmation read" {
				s.Stage = "price-verify"
				s.Ambiguous = true
			}
			reads, puts := 0, 0
			c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				reply := func(status int, body string) *http.Response {
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Retry-After": []string{"180"}}}
				}
				switch req.Method + " " + req.URL.Path {
				case "POST /apiseller/products":
					reads++
					if strings.HasPrefix(scenario, "failed") || scenario == "temporary read lock" && reads == 2 {
						return reply(423, `{"message":"Каталог занят"}`), nil
					}
					if scenario == "read service unavailable" {
						return reply(503, ""), nil
					}
					price, discount, offer := "100.00", "0", "offer"
					if scenario == "stale previous price" {
						price = "125.00"
					}
					if scenario == "wrong discount" {
						discount = "20"
					}
					if scenario == "other target" {
						offer = "unrelated"
					}
					if puts > 0 && scenario != "locked put" {
						price = "150.00"
					}
					return reply(200, fmt.Sprintf(`{"total":1,"items":[{"offerId":%q,"productId":35,"price":%q,"discount":%q,"currencyCode":"RUB","subCategoryId":14}]}`, offer, price, discount)), nil
				case "PUT /apiseller/prices/put":
					puts++
					if scenario == "lost put reply" {
						return nil, errors.New("connection lost after write")
					}
					if scenario == "locked put" {
						return reply(423, ""), nil
					}
					return reply(200, `{"data":[{"offerId":"offer","productId":35}]}`), nil
				default:
					t.Fatalf("unexpected marketplace operation: %v", req.URL)
					return nil, nil
				}
			})
			publisher := &EditorPricePublisher{Flowwow: c}
			step := func() ce.Result {
				priorReads := reads
				out, err := publisher.Advance(t.Context(), "flowwow", r, s)
				if err != nil || reads != priorReads+1 {
					t.Fatalf("expected exactly one read, reads=%d prior=%d result=%+v err=%v", reads, priorReads, out, err)
				}
				s = out.Progress
				return out
			}
			switch scenario {
			case "temporary read lock":
				if out := step(); out.Status != "queued" || s.Stage != "price-send" {
					t.Fatal(out)
				}
				if out := step(); out.Status != "queued" || s.Stage != "price-send" || s.Ambiguous || puts != 0 || out.RetryAfter != 3*time.Minute {
					t.Fatal(out)
				}
				if out := step(); out.Status != "queued" || s.Stage != "price-verify" || s.LockedReads != 0 || puts != 1 {
					t.Fatal(out)
				}
				if out := step(); out.Status != "synced" || puts != 1 {
					t.Fatal(out)
				}
			case "failed initial read", "failed read before put", "failed confirmation read", "read service unavailable":
				before := s.Stage
				for n := 1; n <= 3; n++ {
					out := step()
					if puts != 0 || s.LockedReads != n {
						t.Fatal(out)
					}
					if n < 3 && (out.Status != "queued" || s.Stage != before || out.RetryAfter < time.Duration(n)*time.Minute) {
						t.Fatal(out)
					}
					if n == 3 && (before == "price-verify" && (out.Status != "needs_attention" || s.Stage != "price-verify" || !s.Ambiguous) || before != "price-verify" && (out.Status != "failed" || s.Stage != "price-rejected")) {
						t.Fatal(out)
					}
				}
			case "lost put reply", "locked put":
				if out := step(); out.Status != "queued" || s.Stage != "price-verify" || !s.Ambiguous || puts != 1 {
					t.Fatal(out)
				}
				out := step()
				if puts != 1 || scenario == "lost put reply" && out.Status != "synced" || scenario == "locked put" && s.Stage != "price-verify" {
					t.Fatal(out)
				}
			default:
				if out := step(); out.Status != "failed" || s.Stage != "price-rejected" || puts != 0 {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestFlowwowPriceBatchKeepsConfirmedPricesAfterLaterLock(t *testing.T) {
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	targets := map[string]string{}
	for id := 1; id <= 51; id++ {
		offer := fmt.Sprintf("offer-%d", id)
		targets[fmt.Sprint(id)] = offer
		mock.cards[offer] = FlowwowProduct{ProductID: int64(id), OfferID: offer, Price: "123.00", Currency: "RUB", SubCategoryID: 14}
	}
	reads := 0
	client.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		reads++
		if reads == 2 {
			return &http.Response{StatusCode: 423, Body: io.NopCloser(strings.NewReader(`{"message":"Каталог занят"}`)), Header: http.Header{}}, nil
		}
		return mock.RoundTrip(req)
	})
	prices, err := (&EditorPricePublisher{Flowwow: client}).ReadFlowwowSellerPrices(t.Context(), targets)
	var locked *FlowwowError
	if !errors.As(err, &locked) || locked.Status != 423 || len(prices) != 50 || prices["1"].Minor != 12300 || prices["51"].Minor != 0 {
		t.Fatalf("confirmed=%d first=%+v unconfirmed=%+v error=%v", len(prices), prices["1"], prices["51"], err)
	}
}
