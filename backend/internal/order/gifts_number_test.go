package order

import (
	"strings"
	"testing"
)

func TestSabyGiftNumber(t *testing.T) {
	for _, number := range []string{"1", "01", "001", "0001", "AB-123_4", strings.Repeat("9", 64)} {
		if !sabyNumber.MatchString(number) {
			t.Errorf("rejected Saby number %q", number)
		}
	}
	for _, number := range []string{"", "10 1", "1/2", "---", strings.Repeat("9", 65)} {
		if sabyNumber.MatchString(number) {
			t.Errorf("accepted invalid Saby number %q", number)
		}
	}
}
