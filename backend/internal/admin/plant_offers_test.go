package admin

import "testing"

func TestPlantOfferBounds(t *testing.T) {
	for _, c := range [][4]int64{{1001, 10, 0, 901}, {1000, 10, 850, 850}, {1001, 10, 850, 901}, {1000, 10, 901, 900}, {1000, 0, 875, 1000}, {1000, 16, 0, 0}} {
		if got := offerRubles(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%v got %d", c, got)
		}
	}
}
