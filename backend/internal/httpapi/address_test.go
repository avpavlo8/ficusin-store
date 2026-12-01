package httpapi

import "testing"

func TestHouseSuggestionsKeepTheSelectedCityAndOmitTheRegion(t *testing.T) {
	components := []addressComponent{
		{Name: "Рязанская область", Kind: []string{"PROVINCE"}},
		{Name: "Рязань", Kind: []string{"LOCALITY"}},
		{Name: "улица Новосёлов", Kind: []string{"STREET"}},
		{Name: "40А", Kind: []string{"HOUSE"}},
	}
	if got := houseInCity(components, "Рязань, Рязанская область, Россия"); got != "улица Новосёлов, 40А" {
		t.Errorf("house in the selected city = %q", got)
	}
	if got := houseInCity(components, "Москва"); got != "" {
		t.Errorf("house from a different city was offered: %q", got)
	}
	if got := houseInCity(components[:3], "Рязань"); got != "" {
		t.Errorf("street without a house was offered: %q", got)
	}
}
