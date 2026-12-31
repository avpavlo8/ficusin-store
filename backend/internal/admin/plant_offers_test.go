package admin

import "testing"

func TestPlantOfferBounds(t *testing.T) {
	for _, c := range [][4]int64{{1001, 10, 0, 901}, {1000, 10, 850, 850}, {1001, 10, 850, 901}, {1000, 10, 901, 900}, {1000, 0, 875, 1000}, {1000, 16, 0, 0}} {
		if got := offerRubles(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%v got %d", c, got)
		}
	}
}

func TestIndividualOfferPrices(t *testing.T) {
	for _, tc := range []struct{ base, current, rubles, want int64 }{
		{315700, 284200, 0, 315700}, {324500, 292100, 0, 324500}, {284900, 165036, 2427, 242700},
		{284900, 165036, 2421, 0}, {315700, 284200, 3158, 0}, {315700, 284200, -1, 0},
		{315700, 0, 3000, 0}, {100000, 100000, 850, 0},
	} {
		l := PlantOfferLine{Target: "article", Original: tc.base, Current: tc.current}
		ok := setPlantChoice(&l, PlantChoice{"article", tc.rubles}, "wb")
		if ok != (tc.want != 0) || ok && l.Next != tc.want {
			t.Fatalf("%+v => %v %+v", tc, ok, l)
		}
	}
}
func TestIndividualOfferScope(t *testing.T) {
	l := PlantOfferLine{Original: 315700, Current: 315700, Active: true, Saved: 284200, Target: "a"}
	if plantChanged(l, true) || setPlantChoice(&l, PlantChoice{"b", 0}, "ozon") {
		t.Fatal("unselected or wrong listing")
	}
	if !setPlantChoice(&l, PlantChoice{"a", 0}, "ozon") || !plantChanged(l, true) || plantChanged(l, false) {
		t.Fatal("individual reset must clear a saved offer even when seller price recovered")
	}
	l.Active = false
	l.Saved = 0
	if plantChanged(l, true) {
		t.Fatal("redundant reset")
	}
}
