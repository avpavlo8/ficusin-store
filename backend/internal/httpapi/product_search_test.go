package httpapi

import (
	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
	"strings"
	"testing"
)

func TestSearchDimensions(t *testing.T) {
	h, d := 30, 10
	for _, tc := range []struct{ name, want string }{
		{"Фикус D10", "Фикус D10, 30 см"},
		{"Фикус D 10(кашпо)", "Фикус D 10(кашпо), 30 см"},
		{"Фикус 30 см", "Фикус 30 см, D10"},
		{"Фикус 130 см", "Фикус 130 см, 30 см, D10"},
		{"Лимон D9", "Лимон, 30 см"},
		{"AD9", "AD9, 30 см, D10"},
	} {
		product := catalog.ProductDetail{Name: tc.name, CatalogSection: "plants", Variants: []catalog.Variant{{HeightCM: &h, PotDiameterCM: &d, Price: 100, Stock: 1}}}
		title, description := productSearchMeta(product)
		if !strings.HasPrefix(title, tc.want+" — ") {
			t.Errorf("%s got %s", tc.name, title)
		}
		if tc.name == "Лимон D9" && (strings.Contains(description, "D9") || strings.Contains(description, "Диаметр") || plantSize(product) != "30 см") {
			t.Error(description)
		}
	}
}
