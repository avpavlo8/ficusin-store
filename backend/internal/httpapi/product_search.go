package httpapi

import (
	"strconv"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
)

func searchPrice(price float64) string {
	whole, fraction, _ := strings.Cut(strconv.FormatFloat(price, 'f', 2, 64), ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + " " + whole[i:]
	}
	if fraction != "00" {
		whole += "," + fraction
	}
	return whole + " ₽"
}

// The canonical page represents all sizes. Never advertise a cheaper
// preorder or an incoming variant as today's minimum.
func productSearchMeta(detail catalog.ProductDetail) (string, string) {
	var low, high float64
	var single catalog.Variant
	count := 0
	for _, v := range detail.Variants {
		if v.Stock <= 0 || v.Price <= 0 {
			continue
		}
		count++
		single = v
		if low == 0 || v.Price < low {
			low = v.Price
		}
		high = max(high, v.Price)
	}
	name := strings.TrimSpace(detail.Name)
	titleName := name
	size := plantSize(detail)
	if size != "" {
		titleName += ", " + size
	}
	title := titleName + " — купить в Рязани"
	intro := name
	if detail.Latin != "" && !strings.EqualFold(name, detail.Latin) {
		intro += " (" + detail.Latin + ")"
	}
	intro += " в Рязани."
	if count > 0 {
		price := searchPrice(low)
		if low != high {
			title += " от " + price
			intro += " В наличии от " + price + "."
		} else {
			title += " за " + price
			intro += " В наличии за " + price + "."
		}
		if count == 1 && detail.CatalogSection == "plants" {
			if h := single.HeightCM; h != nil && *h > 0 {
				intro += " Высота " + strconv.Itoa(*h) + " см."
			}
			if d := single.PotDiameterCM; d != nil && *d > 0 {
				intro += " Диаметр горшка " + strconv.Itoa(*d) + " см."
			}
		}
	} else {
		if size != "" {
			intro += " Размер " + size + "."
		}
		title = titleName + " — цена и наличие в Рязани"
		if short := strings.Join(strings.Fields(detail.ShortDescription), " "); short != "" && len([]rune(short)) <= 90 {
			intro += " " + short
		}
	}
	return title + " | Фикусин", intro + " Самовывоз на Новосёлов, 40А. Доставка по Рязани и России."
}

// A size link must describe exactly what the storefront selects. Keep the
// complete detail untouched for React and for the shared product cache.
func searchSelection(d catalog.ProductDetail, sku string) catalog.ProductDetail {
	if sku != "" {
		for _, v := range d.Variants {
			if v.SKU == sku {
				d.Variants = []catalog.Variant{v}
				if len(v.Images) > 0 {
					d.Images = v.Images
				}
				break
			}
		}
	}
	return d
}

func plantSize(d catalog.ProductDetail) string {
	if d.CatalogSection != "plants" || len(d.Variants) != 1 {
		return ""
	}
	v := d.Variants[0]
	var parts []string
	if h := v.HeightCM; h != nil && *h > 0 {
		parts = append(parts, strconv.Itoa(*h)+" см")
	}
	if diameter := v.PotDiameterCM; diameter != nil && *diameter > 0 {
		parts = append(parts, "D"+strconv.Itoa(*diameter))
	}
	return strings.Join(parts, ", ")
}
