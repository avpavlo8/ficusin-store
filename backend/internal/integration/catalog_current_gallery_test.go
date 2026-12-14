package integration

import (
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"strings"
	"testing"
)

func TestCurrentGalleryReadOnly(t *testing.T) {
	p := NewMockCatalog()
	transport := p.Executor.client.Transport
	mock := transport.(*catalogMockTransport)
	p.Executor.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/content/v2/get/cards/list" {
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return transport.RoundTrip(r)
	})
	r := cardFixture("wb")
	r.Action = "updating"
	r.ExistingID = "42"
	article := r.SellerArticle("wb")
	s := ce.Progress{Stage: ce.CurrentGalleryCheck, CheckSitePhotos: r.Images, RequireWBVideo: true, IDs: ce.RemoteIDs{ProductID: "42", OfferID: article}, UpdateRequest: &r}
	for _, tc := range []struct {
		name   string
		photos []string
		video  string
		want   string
	}{
		{"different order", []string{"https://example.test/cover", r.Images[1], r.Images[0]}, "player", "synced"},
		{"missing photo", r.Images[:1], "player", "needs_attention"},
		{"missing video", r.Images, "", "needs_attention"},
		{"empty", nil, "player", "needs_attention"},
	} {
		mock.cards["wb:"+article] = mockCard{ID: 42, Offer: article, Images: tc.photos, Document: map[string]any{"video": tc.video}}
		got, err := p.Advance(t.Context(), "wb", r, s)
		if err != nil || got.Status != tc.want {
			t.Fatalf("%s: %v %s", tc.name, err, got.Message)
		}
	}
}
func TestCurrentFlowwowGalleryFullDoesNotReplaceOrMaskText(t *testing.T) {
	c := NewMockFlowwowClient()
	r := flowwowFixtureRequest()
	s := ce.Progress{}
	for i := 0; i < 3; i++ {
		res, err := c.Advance(t.Context(), "flowwow", r, s)
		if err != nil {
			t.Fatal(err)
		}
		s = res.Progress
	}
	mock := c.client.Transport.(*flowwowMockTransport)
	card := mock.cards[r.SKU]
	card.Images = []string{"a", "b", "c", "d", "e", "f", "g"}
	for i := range card.Images {
		card.Images[i] = "https://images.example.test/" + card.Images[i] + ".jpg"
	}
	mock.cards[r.SKU] = card
	s.Stage = ce.CurrentGalleryCheck
	s.CheckSitePhotos = r.Images
	c.client.Transport = flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "update") || strings.Contains(req.URL.Path, "create") {
			t.Fatal(req.URL.Path)
		}
		return mock.RoundTrip(req)
	})
	r.Action = "update"
	r.ExistingID = r.SKU
	r.ApplySiteName = true
	out, err := c.Advance(t.Context(), "flowwow", r, s)
	if err != nil || out.Status != "synced" || !strings.Contains(out.Message, "7 фото") {
		t.Fatalf("%s %v", out.Message, err)
	}
	card.Stock = 0
	delete(card.Properties, "stock")
	mock.cards[r.SKU] = card
	out, err = c.Advance(t.Context(), "flowwow", r, s)
	if err != nil || out.Status != "synced" {
		t.Fatalf("read-only validation: %v %s", err, out.Message)
	}
	r.Channel.Attributes["height"] = map[string]any{"val": 77, "measure": 3}
	out, err = c.Advance(t.Context(), "flowwow", r, s)
	if err != nil || out.Status != "needs_attention" || !strings.Contains(out.Message, "height") {
		t.Fatalf("height drift: %v %s", err, out.Message)
	}
	r.Channel.Attributes = flowwowFixtureRequest().Channel.Attributes
	r.Name = "Новое название"
	out, err = c.Advance(t.Context(), "flowwow", r, s)
	if err != nil || out.Status != "needs_attention" {
		t.Fatalf("text drift: %s %v", out.Message, err)
	}
}
