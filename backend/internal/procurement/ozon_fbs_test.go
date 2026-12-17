package procurement

import (
	"reflect"
	"strings"
	"testing"
)

func TestOzonFBSFallback(t *testing.T) {
	s := unifiedSettings(t)
	box := &PricingPackage{LengthCM: 100, WidthCM: 20, HeightCM: 20, Category: "plants"}
	q := UnifiedChannelQuotes(s, 1000, box)
	o := q["ozon"]
	if o.PriceRUB == nil || *o.Costs.LogisticsRUB != 128 || *o.Costs.PackagingRUB != 160 || *o.ContributionRUB < 600 || !strings.Contains(strings.Join(o.Notes, " "), "30.10.2026") {
		t.Fatalf("40 l: %+v", o)
	}
	s.Economics.Unified.Norms = append(s.Economics.Unified.Norms, LogisticsNorm{MaxLiters: 40, Samples: 2, OzonRUB: 321})
	history := UnifiedChannelQuotes(s, 1000, box)
	if *history["ozon"].Costs.LogisticsRUB != 321 {
		t.Fatal("historical rate lost")
	}
	for _, k := range []string{"site", "wb"} {
		if !reflect.DeepEqual(q[k], history[k]) {
			t.Fatal(k)
		}
	}
	p := s.Economics.Unified
	p.Norms[len(p.Norms)-1].Samples = 0
	if got := UnifiedChannelQuotes(s, 1000, box)["ozon"]; got.PriceRUB == nil || *got.Costs.LogisticsRUB != 128 {
		t.Fatal(got)
	}
	p.Norms = nil
	for _, tc := range []struct{ l, fee float64 }{{.2, 70}, {3, 81}, {32, 124}, {35, 124}, {35.001, 128}, {40, 128}, {40.001, 131}, {800, 675}, {801, 739}} {
		b := &PricingPackage{LengthCM: 10, WidthCM: 10, HeightCM: tc.l * 10}
		if tc.l > 100 {
			b.LengthCM = 100
			b.HeightCM = tc.l
		}
		got := UnifiedChannelQuotes(s, 1000, b)["ozon"]
		if got.PriceRUB == nil || *got.Costs.LogisticsRUB != tc.fee {
			t.Fatalf("%v: %+v", tc, got)
		}
	}
	box.Category = "pots"
	if UnifiedChannelQuotes(s, 1000, box)["ozon"].PriceRUB != nil {
		t.Fatal("unrelated category")
	}
}
func TestOzonFBSPriceTierUsesSellerPrice(t *testing.T) {
	s := unifiedSettings(t)
	p := s.Economics.Unified
	p.Norms = nil
	p.MaterialsRUB = 0
	p.LargeBoxRUB = 0
	p.MarkupRate = 1
	s.TaxRate = 0
	s.Economics.Channels["ozon"] = ChannelCosts{CommissionRate: amount(0), AcquiringRate: amount(0), OtherRate: amount(0), PackagingRUB: amount(0), LogisticsRUB: amount(0), LossRUB: amount(0)}
	for _, tc := range []struct {
		cost  float64
		price int64
	}{{90.5, 300}, {90.51, 310}} {
		q := UnifiedChannelQuotes(s, tc.cost, &PricingPackage{LengthCM: 100, WidthCM: 20, HeightCM: 20})["ozon"]
		if q.PriceRUB == nil || *q.PriceRUB != tc.price {
			t.Fatalf("%+v => %+v", tc, q)
		}
	}
}
