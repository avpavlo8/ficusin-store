package order

import (
	"slices"
	"testing"
)

func TestSamplePromoCodes(t *testing.T) {
	codes, err := samplePromoCodes([]int{0, 4217, 99999}, 3)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{"00000", "04217", "99999"}) {
		t.Fatal(codes)
	}
	if _, err := samplePromoCodes([]int{12345}, 2); err == nil {
		t.Fatal("insufficient codes")
	}
}
