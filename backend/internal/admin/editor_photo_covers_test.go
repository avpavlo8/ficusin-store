package admin

import (
	"slices"
	"testing"
)

func TestEditorMarketplacePhotoCovers(t *testing.T) {
	const a, b, c = "https://shop.example/a.png", "https://shop.example/b.png", "https://shop.example/c.png"
	order := []EditorOrderedPhoto{{URL: a}, {URL: b, MarketplaceOnly: true}, {URL: c}}
	v := EditorVariantPlan{VariantID: 1, PhotoOrder: &order, PhotoCovers: map[string]string{"wb": b, "ozon": c}}
	check := func(channel string, want ...string) {
		t.Helper()
		got := v.publicationGallery(channel, *v.galleryChannel(channel))
		if got == nil || !slices.Equal(*got, want) {
			t.Fatalf("%s expected %v, got %v", channel, want, got)
		}
	}
	check("wb", b, a, c)
	check("ozon", c, a, b)
	check("flowwow", a, b, c)
	check("saby", a)
	v.markMarketplaceCovers()
	if !slices.Equal(editorOrderedURLs(v.PhotoOrder, true), []string{a}) {
		t.Fatal("marketplace cover became visible on the storefront")
	}
	checkPlan := func(variant EditorVariantPlan, valid bool) {
		t.Helper()
		err := ValidateEditorPlan(EditorPlan{Variants: []EditorVariantPlan{variant}}, false)
		if (err == nil) != valid {
			t.Fatalf("covers %v validity %v: %v", variant.PhotoCovers, valid, err)
		}
	}
	checkPlan(v, true)
	for _, covers := range []map[string]string{{"ozon": "https://shop.example/missing.png"}, {"flowwow": a}, {"wb": ""}} {
		bad := v
		bad.PhotoCovers = covers
		checkPlan(bad, false)
	}
	stored := EditorPlan{Variants: []EditorVariantPlan{v}}
	legacy := EditorPlan{Variants: []EditorVariantPlan{{VariantID: 1}}}
	inheritEditorChannelGalleries(&legacy, stored)
	if legacy.Variants[0].PhotoCovers["wb"] != b || legacy.Variants[0].PhotoCovers["ozon"] != c {
		t.Fatal("older client discarded covers")
	}
	filtered := []EditorOrderedPhoto{{URL: c}, {URL: a}}
	legacy = EditorPlan{Variants: []EditorVariantPlan{{VariantID: 1, PhotoOrder: &filtered}}}
	inheritEditorChannelGalleries(&legacy, stored)
	if len(legacy.Variants[0].PhotoCovers) != 1 || legacy.Variants[0].PhotoCovers["ozon"] != c {
		t.Fatal("removed cover retained or surviving cover dropped")
	}
	legacy.Variants[0].PhotoCovers = map[string]string{}
	inheritEditorChannelGalleries(&legacy, stored)
	if len(legacy.Variants[0].PhotoCovers) != 0 {
		t.Fatal("explicit reset lost")
	}
	// A cover-only edit to a legacy card cannot replace another channel's media.
	own := []string{c, b}
	v.PhotoOrder = nil
	v.PhotoCovers = map[string]string{"wb": b}
	v.Marketplace.WB.Gallery = &own
	checkPlan(v, true)
	check("wb", b, c)
	if v.publicationGallery("ozon", v.Marketplace.Ozon) != nil || !slices.Equal(own, []string{c, b}) {
		t.Fatal("legacy gallery mutated")
	}
}
