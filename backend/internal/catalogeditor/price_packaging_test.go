package catalogeditor

import "testing"

func TestIndependentWBIncrease(t *testing.T) {
	old, zero := int64(165036), int64(0)
	p := PriceRequest{Automatic: true, TargetID: "123", PreviousMinor: &old, PriceMinor: 242700, CompareAtMinor: &zero}
	if !independentWBIncrease(&p, "wb", "formula") || independentWBIncrease(&p, "ozon", "formula") || independentWBIncrease(&p, "wb", "explicit") {
		t.Fatal("unexpected channel or price source")
	}
	for _, edit := range []func(*PriceRequest){
		func(q *PriceRequest) { q.PreviousMinor = nil }, func(q *PriceRequest) { q.PriceMinor = old - 1 },
		func(q *PriceRequest) { q.WBPreviousLinkID = "456" }, func(q *PriceRequest) { q.SellerProtection = true },
		func(q *PriceRequest) { q.Automatic = false }, func(q *PriceRequest) { q.CompareAtMinor = &old },
	} {
		q := p
		edit(&q)
		if independentWBIncrease(&q, "wb", "formula") {
			t.Fatal("unsafe price allowed", q)
		}
	}
}
