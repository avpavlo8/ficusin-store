package integration

import (
	"context"
	"fmt"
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
