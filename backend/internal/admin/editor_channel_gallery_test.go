package admin

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestEditorChannelGalleryValidation(t *testing.T) {
	for channel, limit := range map[string]int{"flowwow": 6, "ozon": 15, "wb": 30} {
		t.Run(channel, func(t *testing.T) {
			var photos []string
			for i := range limit {
				photos = append(photos, fmt.Sprintf("https://cdn.example.test/%d.jpg", i))
			}
			if err := validateEditorChannelGallery(channel, EditorChannel{Gallery: &photos}); err != nil {
				t.Fatal(err)
			}
			for _, bad := range [][]string{{}, append(slices.Clone(photos), "https://cdn.example.test/excess.jpg"), {photos[0], photos[0]}, {"https://127.0.0.1/a.jpg"}, {"https://evil.local./a.jpg"}, {"https://cdn.example.test/a.mp4?v=1"}, {"https://user@cdn.example.test/a.jpg"}} {
				if err := validateEditorChannelGallery(channel, EditorChannel{Gallery: &bad}); err == nil {
					t.Fatalf("invalid gallery accepted %v", bad)
				}
			}
		})
	}
}

func TestEditorChannelGalleryBindsToExactChannelAndVariant(t *testing.T) {
	photos := []string{"https://example.test/one.jpg"}
	offer := "sku-test"
	base := &ce.GalleryBaseline{ProductID: "73", OfferID: offer, Photos: []string{}}
	p := EditorPlan{Variants: []EditorVariantPlan{{VariantID: 1, Flowwow: EditorChannel{Article: &offer, Gallery: &photos, GalleryBase: base}}}}
	current := EditorPlan{Variants: []EditorVariantPlan{{VariantID: 1, Flowwow: EditorChannel{Article: &offer}}, {VariantID: 2, Flowwow: EditorChannel{Article: &offer}}}}
	inheritEditorChannelGalleries(&current, p)
	if !current.Variants[0].Flowwow.SameGallery(p.Variants[0].Flowwow) || current.Variants[0].Marketplace.Ozon.Gallery != nil || current.Variants[1].Flowwow.Gallery != nil {
		t.Fatal("gallery lost or leaked into another target")
	}
	ch := current.Variants[0].Flowwow
	if err := verifyEditorGalleryTarget("flowwow", "update", offer, ch); err != nil {
		t.Fatal(err)
	}
	if err := verifyEditorGalleryTarget("flowwow", "update", "other", ch); err == nil {
		t.Fatal("gallery bound to wrong offer")
	}
	if err := verifyEditorGalleryTarget("flowwow", "create", "", ch); err == nil {
		t.Fatal("stale baseline accepted for creation")
	}
	ch.GalleryBase = nil
	if err := verifyEditorGalleryTarget("flowwow", "update", offer, ch); err == nil {
		t.Fatal("linked update without baseline")
	}

	request := ce.Request{Channel: current.Variants[0].Marketplace.Ozon, Marketplace: current.Variants[0].Marketplace}
	before, _ := json.Marshal(request)
	request.Marketplace.WB = current.Variants[0].Marketplace.WB
	request.Marketplace.WB.Gallery, request.Marketplace.WB.GalleryBase = &photos, base
	request.Marketplace.WB.UpdateLinkedContent = true
	after, _ := json.Marshal(request)
	if editorPublicationFingerprint("ozon", before) != editorPublicationFingerprint("ozon", after) {
		t.Fatal("WB gallery edit requeued Ozon")
	}
}

func TestEditorGalleryRevisionPreservesUncertainOzonWrites(t *testing.T) {
	photos := []string{"https://example.test/one.jpg"}
	b := &ce.GalleryBaseline{ProductID: "73", OfferID: "offer", Photos: []string{}}
	ch := EditorChannel{Gallery: &photos, GalleryBase: b}
	const issue = "Ozon: после объединения получится 18 фото, максимум 15. На Ozon уже 14 фото. Выберите, какие фотографии оставить."
	p := ce.Progress{Stage: "update", IDs: ce.RemoteIDs{ProductID: b.ProductID, OfferID: b.OfferID}, CreateAttempted: true}
	if !canReviseEditorGallery("ozon", "needs_attention", issue, p, ch) {
		t.Fatal("known pre-write failure was not replaceable")
	}
	for _, mutate := range []func(*ce.Progress){func(p *ce.Progress) { p.Ambiguous = true }, func(p *ce.Progress) { p.TaskID = 71 }, func(p *ce.Progress) { p.Stage = "reconcile" }, func(p *ce.Progress) { p.IDs.ProductID = "99" }} {
		other := p
		mutate(&other)
		if canReviseEditorGallery("ozon", "needs_attention", issue, other, ch) {
			t.Fatalf("replayed unsafe receipt %+v", other)
		}
	}
}

func TestEditorUnifiedGalleryLimits(t *testing.T) {
	var photo EditorOrderedPhoto
	if json.Unmarshal([]byte(`{"url":"https://example.test/a.jpg"}`), &photo) == nil {
		t.Fatal("missing photo visibility accepted")
	}
	for _, channel := range []string{"ozon", "wb", "flowwow"} {
		t.Run(channel, func(t *testing.T) {
			var photos []EditorOrderedPhoto
			for i := range 31 {
				photos = append(photos, EditorOrderedPhoto{URL: fmt.Sprintf("https://cdn.example.test/%d.jpg", i), MarketplaceOnly: true})
			}
			v := EditorVariantPlan{VariantID: 1, PhotoOrder: &photos}
			plan := EditorPlan{Variants: []EditorVariantPlan{v}}
			if err := ValidateEditorPlan(plan, false); err != nil {
				t.Fatal("disconnected gallery", err)
			}
			plan.Variants[0].galleryChannel(channel).Enabled = true
			err := ValidateEditorPlan(plan, false)
			if (err == nil) != (channel == "flowwow") {
				t.Fatalf("unexpected publication limit result %v", err)
			}
		})
	}
}

func TestEditorWBGalleryBaselineCopies(t *testing.T) {
	photos := []string{"https://shop.example/good.webp"}
	base := ce.GalleryBaseline{ProductID: "73", OfferID: "sku", Photos: photos, PhotoSources: slices.Clone(photos)}
	ch := EditorChannel{Gallery: &photos, GalleryBase: &base}
	if err := validateEditorChannelGallery("wb", ch); err != nil {
		t.Fatal(err)
	}
	if err := validateEditorChannelGallery("ozon", ch); err == nil {
		t.Fatal("WB photo snapshots leaked to Ozon")
	}
	for _, sources := range [][]string{{}, {"https://localhost/a.webp"}, {"https://127.0.0.1/a.webp"}, {"http://shop.example/a.png"}} {
		invalid := base
		invalid.PhotoSources = sources
		mutated := ch
		mutated.GalleryBase = &invalid
		if err := validateEditorChannelGallery("wb", mutated); err == nil {
			t.Fatalf("invalid photo baseline accepted %v", sources)
		}
		if mutated.SameGallery(ch) {
			t.Fatal("changed snapshot confused with previous choice")
		}
	}
}

func TestEditorChangeRouting(t *testing.T) {
	for _, channel := range []string{"wb", "ozon", "flowwow"} {
		before := []byte(`{"productId":3,"variantId":7,"action":"update","existingId":"A","priceMinor":400,"images":["a","b"],"marketplace":{"wb":{},"ozon":{}}}`)
		after := func(field string, value any) []byte {
			var request map[string]any
			if err := json.Unmarshal(before, &request); err != nil {
				t.Fatal(err)
			}
			request[field] = value
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
		for _, field := range []string{"priceMinor", "wbPrice", "ozonPrice"} {
			if !sameEditorUpdate(channel, before, after(field, 500)) {
				t.Fatalf("%s resent for %s", channel, field)
			}
		}
		for field, value := range map[string]any{"action": "create", "existingId": "B", "images": []string{"b", "a"}, "variantId": 9, "name": "new", "attributes": map[string]any{"height": 42}} {
			if sameEditorUpdate(channel, before, after(field, value)) {
				t.Fatalf("%s lost %s", channel, field)
			}
		}
	}
}
