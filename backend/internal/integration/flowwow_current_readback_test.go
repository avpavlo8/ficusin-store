package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestFlowwowCurrentReadWithSellerPhotosOnly(t *testing.T) {
	client := NewMockFlowwowClient()
	mock := client.client.Transport.(*flowwowMockTransport)
	client.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/apiseller/products", "/apiseller/categories/subCategoryProperties":
			return mock.RoundTrip(r)
		}
		t.Fatalf("read-only check attempted %s", r.URL.Path)
		return nil, nil
	})
	client.imageClient = &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		pic := image.NewRGBA(image.Rect(0, 0, 48, 48))
		if r.URL.Path == "/different.jpg" {
			for y := 0; y < 48; y++ {
				for x := 0; x < 48; x++ {
					pic.Set(x, y, color.White)
				}
			}
		}
		buf := new(bytes.Buffer)
		if err := png.Encode(buf, pic); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(buf.Len()), Body: io.NopCloser(buf)}, nil
	})}
	r := flowwowFixtureRequest()
	r.Action, r.ExistingID, r.ApplySiteName, r.ApplySiteDescription = "update", r.SKU, true, true
	r.Channel.Category.ID = "14"
	r.SiteAttributes = map[string]any{"pot_diameter_cm": 17}
	p := ce.Progress{Stage: ce.CurrentGalleryCheck, IDs: ce.RemoteIDs{OfferID: r.SKU, ProductID: "77577308"}}
	seller := []string{"https://images.example.test/seller.jpg"}
	card := FlowwowProduct{ProductID: 77577308, OfferID: r.SKU, Type: 1, SubCategoryID: 14, Name: r.Name, Description: r.Description, Price: "123.00", Discount: "0", Images: seller,
		Properties: map[string]any{"height": r.Channel.Attributes["height"], "width": map[string]any{"val": 17, "measure": 3}}}
	check := func(request ce.Request, progress ce.Progress, status string) ce.Result {
		t.Helper()
		mock.cards[r.SKU] = card
		got, err := client.Advance(t.Context(), "flowwow", request, progress)
		if err != nil || got.Status != status || got.Progress.WaitingStock != (status == "queued") {
			t.Fatalf("expected %s: %+v %v", status, got, err)
		}
		if status == "queued" && (got.Progress.Stage != ce.CurrentGalleryCheck || got.RetryAfter != 5*time.Minute) {
			t.Fatalf("unsafe resumption: %+v", got)
		}
		return got
	}
	got := check(r, p, "synced")
	if !strings.Contains(got.Message, "нет фото") || got.Progress.PhotoCount != nil || !slices.Equal(ce.CarrySitePhotos("flowwow", "synced", r, r, got.Progress).Unmanaged, r.Images) {
		t.Fatalf("claimed photo ownership: %+v", got)
	}
	card.Images = nil
	check(r, p, "needs_attention")
	card.Images = []string{""}
	check(r, p, "needs_attention")
	card.Images = seller
	card.Name += "!"
	check(r, p, "needs_attention")
	card.Name = r.Name
	card.Properties["width"] = map[string]any{"val": 10, "measure": 3}
	wait := check(r, p, "queued")
	fresh := r
	fresh.FreshFlowwowStock = 2
	check(fresh, wait.Progress, "needs_attention")
	card.Properties["width"] = map[string]any{"val": 17, "measure": 3}
	check(fresh, wait.Progress, "synced")
	p.CheckSitePhotos = []string{"https://images.example.test/different.jpg"}
	wait = check(r, p, "queued")
	check(fresh, wait.Progress, "needs_attention")
	card.Stock = 1
	check(r, p, "needs_attention")
	card.Images = append(slices.Clone(seller), p.CheckSitePhotos...)
	check(fresh, wait.Progress, "synced")
}
