package integration

import (
	"slices"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestExplicitChannelGalleryReplacesInOrder(t *testing.T) {
	for _, channel := range []string{"ozon", "wb", "flowwow"} {
		t.Run(channel, func(t *testing.T) {
			ctx := t.Context()
			var publisher ce.Publisher
			var read func() *ce.RemoteCard
			r := cardFixture(channel)
			if channel == "flowwow" {
				c := NewMockFlowwowClient()
				publisher, r = c, flowwowFixtureRequest()
				read = func() *ce.RemoteCard {
					card, err := c.ReadEditorCardByArticle(ctx, channel, r.SKU)
					if err != nil {
						t.Fatal(err)
					}
					return card
				}
			} else {
				c := NewMockCatalog()
				publisher = c
				read = func() *ce.RemoteCard {
					card, err := c.Executor.ReadEditorCardByArticle(ctx, channel, r.SellerArticle(channel))
					if err != nil {
						t.Fatal(err)
					}
					return card
				}
			}
			publish := func() ce.Result {
				t.Helper()
				var result ce.Result
				for range 18 {
					var err error
					result, err = publisher.Advance(ctx, channel, r, result.Progress)
					if err != nil {
						t.Fatal(err)
					}
					if result.Status != "queued" {
						return result
					}
				}
				t.Fatalf("publication did not finish: %+v", result)
				return result
			}
			const a = "https://images.example.test/a.jpg"
			const b = "https://images.example.test/b.jpg"
			const c = "https://images.example.test/c.jpg"
			r.Images = []string{a, b, c}
			r.Channel.Gallery = &r.Images
			r.Action = "create"
			got := publish()
			if got.Status != "created" && got.Status != "synced" {
				t.Fatalf("create: %+v", got)
			}
			card := read()
			if card == nil || card.Gallery == nil || !slices.Equal(*card.Gallery, r.Images) {
				t.Fatalf("create gallery: %+v", card)
			}
			r.Action, r.ExistingID = "update", card.ExternalIDs.ProductID
			if channel == "ozon" {
				r.ExistingID = card.ExternalIDs.OfferID
			}
			r.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: card.ExternalIDs.ProductID, OfferID: card.ExternalIDs.OfferID, Photos: slices.Clone(*card.Gallery)}
			r.Images = []string{c, a}
			got = publish()
			if got.Status != "synced" {
				t.Fatalf("update: %+v", got)
			}
			if card = read(); card.Gallery == nil || !slices.Equal(*card.Gallery, r.Images) {
				t.Fatalf("expected ordered replacement, got %+v", card.Gallery)
			}
			// The initial baseline is stale, but the approved replacement is already there.
			if got = publish(); got.Status != "synced" {
				t.Fatalf("repeat: %+v", got)
			}
			r.Images = []string{b}
			if got = publish(); got.Status != "needs_attention" {
				t.Fatalf("stale gallery overwritten: %+v", got)
			}
			if !slices.Equal(*read().Gallery, []string{c, a}) {
				t.Fatal("remote gallery changed despite conflict")
			}
			r.PreserveChannelGallery = true
			if got = publish(); got.Status != "synced" {
				t.Fatalf("preserve: %+v", got)
			}
			if !slices.Equal(*read().Gallery, []string{c, a}) {
				t.Fatal("normal save changed seller photos")
			}
		})
	}
}

func TestFlowwowOrdinaryContentSaveRetainsSellerPhotos(t *testing.T) {
	const cover = "https://images.example.test/infographic.jpg"
	const old = "https://images.example.test/original.jpg"
	const added = "https://images.example.test/site-changed.jpg"
	for _, tc := range []struct {
		name             string
		before           *ce.SitePhotoBaseline
		live, site, want []string
	}{
		{"unknown origin", nil, []string{cover, old}, []string{added}, []string{cover, old}},
		{"same site", &ce.SitePhotoBaseline{Before: []string{old}}, []string{cover, old}, []string{old}, []string{cover, old}},
		{"changed site with seller artwork", &ce.SitePhotoBaseline{Before: []string{old}}, []string{cover, old}, []string{added}, []string{cover, added}},
		{"owned gallery changed", &ce.SitePhotoBaseline{Before: []string{old}}, []string{old}, []string{added, old}, []string{added, old}},
		{"linked gallery", &ce.SitePhotoBaseline{Before: []string{old}, Unmanaged: []string{old}}, []string{old}, []string{added}, []string{old}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewMockFlowwowClient()
			ctx := t.Context()
			r := flowwowFixtureRequest()
			r.Images = tc.live
			r.Action = "create"
			var progress ce.Progress
			for range 3 {
				got, err := c.Advance(ctx, "flowwow", r, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = got.Progress
			}
			r.Action, r.Name, r.Images = "update", "Новое название", tc.site
			r.Channel.Name = &r.Name
			progress = ce.Progress{SitePhotos: tc.before}
			for range 3 {
				got, err := c.Advance(ctx, "flowwow", r, progress)
				if err != nil {
					t.Fatal(err)
				}
				progress = got.Progress
			}
			card, err := c.find(ctx, r.SKU, "")
			if err != nil || progress.Stage != "done" || card.Name != r.Name || !slices.Equal(card.Images, tc.want) {
				t.Fatalf("update %+v %v, progress %+v", card, err, progress)
			}
		})
	}
}
