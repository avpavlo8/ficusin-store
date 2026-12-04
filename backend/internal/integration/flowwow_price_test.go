package integration

import (
	"context"
	"fmt"
	"net/http"
	"testing"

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
