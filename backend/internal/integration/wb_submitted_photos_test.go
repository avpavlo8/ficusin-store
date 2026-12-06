package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type wbPhotoFiles map[string][]byte

func (f wbPhotoFiles) Configured() bool { return true }
func (f wbPhotoFiles) Put(_ context.Context, key string, b []byte, _ string) error {
	f[f.PublicURL(key)] = slices.Clone(b)
	return nil
}
func (f wbPhotoFiles) PublicURL(key string) string { return "https://photos.example/" + key }
func (f wbPhotoFiles) client() *http.Client {
	return &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		data, ok := f[r.URL.String()]
		if !ok {
			return nil, fmt.Errorf("unexpected image %q", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
}

func TestWBSubmittedPhotosSurviveNumberedSlotReassignment(t *testing.T) {
	const stable = "https://flowwow.example/stable.png"
	const slot1 = "https://basket-01.wbbasket.ru/vol1/part1/card/images/big/1.webp"
	const slot2 = "https://basket-01.wbbasket.ru/vol1/part1/card/images/big/2.webp"
	imageData := func(c color.Color, padded bool) []byte {
		bounds := image.Rect(0, 0, 90, 90)
		if padded {
			bounds.Max.Y = 120
		}
		img := image.NewRGBA(bounds)
		draw.Draw(img, bounds, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		top := (bounds.Dy() - 90) / 2
		draw.Draw(img, image.Rect(0, top, 90, top+90), &image.Uniform{C: c}, image.Point{}, draw.Src)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	a, b := color.RGBA{150, 20, 45, 255}, color.RGBA{32, 78, 160, 255}
	files := wbPhotoFiles{stable: imageData(a, false), slot1: imageData(b, true), slot2: imageData(a, true)}
	pub := NewMockCatalog()
	pub.Mock = false
	pub.photoClient = files.client()
	pub.WBPhotoStorage = files
	transport := pub.Executor.client.Transport.(*catalogMockTransport)
	request := cardFixture("wb")
	request.Action = "updating"
	request.Images = []string{stable, slot1}
	request.Channel.Gallery = &request.Images
	ids := ce.RemoteIDs{ProductID: "42", OfferID: request.SellerArticle("wb")}
	request.ExistingID = ids.ProductID
	key := "wb:" + ids.OfferID
	baseline := []string{slot1, slot2}
	request.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: ids.ProductID, OfferID: ids.OfferID, Photos: baseline}
	transport.cards[key] = mockCard{ID: 42, Offer: ids.OfferID, Images: baseline}
	step := func(progress ce.Progress) ce.Result {
		t.Helper()
		out, err := pub.Advance(t.Context(), "wb", request, progress)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	saved := step(ce.Progress{Stage: "media", IDs: ids, UpdateRequest: &request})
	if saved.Progress.Stage != "media" || !slices.Equal(transport.cards[key].Images, baseline) {
		t.Fatalf("wrote before durable reference: %+v", saved)
	}
	var receipt ce.Progress
	raw, err := json.Marshal(saved.Progress)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	frozen := receipt.WBPhotoCopies[slot1]
	if frozen == "" || !bytes.Equal(files[frozen], files[slot1]) {
		t.Fatal("missing original")
	}
	sent := step(receipt)
	if sent.Progress.Stage != "price" || !slices.Equal(transport.cards[key].Images, []string{stable, frozen}) {
		t.Fatalf("WB did not receive frozen photos: %+v", sent)
	}
	// WB keeps numbered URLs. A listing can arrive before pixels settle.
	card := transport.cards[key]
	card.Images = baseline
	transport.cards[key] = card
	files[slot1] = imageData(a, true)
	if stale := step(sent.Progress); stale.Status != "queued" || !strings.Contains(stale.Message, "№2") {
		t.Fatalf("accepted stale second frame: %+v", stale)
	}
	files[slot2] = imageData(b, true)
	if done := step(sent.Progress); done.Status != "synced" {
		t.Fatalf("reused slot distracted from stable source: %+v", done)
	}
	// Same source URL at the same position in a legacy receipt cannot prove the original.
	m := pub.galleryMatcher("wb")
	issue, err := orderedPhotoIssue(t.Context(), m, []string{slot1}, []string{slot1})
	if err != nil || !strings.Contains(issue, "исходника") {
		t.Fatalf("accepted mutable URL equality: %s %v", issue, err)
	}
	issue, err = orderedPhotoIssue(t.Context(), m, request.Images, baseline)
	if err != nil || !strings.Contains(issue, "№2") {
		t.Fatalf("cross-position URL blocked a matching stable first frame: %s %v", issue, err)
	}
	// Seller changed an unrelated slot after the baseline. Only the exact submitted result qualifies.
	changed := ce.RemoteIDs{ProductID: ids.ProductID, OfferID: ids.OfferID, Gallery: &ce.RemoteGallery{Photos: []string{slot1, "https://basket-02.wbbasket.ru/other.webp"}}}
	files[changed.Gallery.Photos[1]] = files[slot2]
	if conflict, err := galleryReplacementConflict(t.Context(), pub.galleryMatcher("wb"), request, receipt, changed); err != nil || conflict != "" {
		t.Fatal(conflict)
	}
	files[changed.Gallery.Photos[1]] = files[slot1]
	if conflict, err := galleryReplacementConflict(t.Context(), pub.galleryMatcher("wb"), request, receipt, changed); err != nil || conflict == "" {
		t.Fatal("accepted changed gallery")
	}
}

func TestWBLegacyGalleryMissingSourceTakesPrecedence(t *testing.T) {
	pub := NewMockCatalog()
	pub.Mock = false
	request := cardFixture("wb")
	request.Action = "updating"
	request.ExistingID = "42"
	ids := ce.RemoteIDs{ProductID: request.ExistingID, OfferID: request.SellerArticle("wb")}

	count := 11
	wanted, actual := make([]string, count), make([]string, count)
	for i := range count {
		wanted[i] = fmt.Sprintf("https://images.example.test/source-%d.png", i+1)
		actual[i] = fmt.Sprintf("https://basket-01.wbbasket.ru/vol1/part1/card/images/big/%d.webp", i+1)
	}
	// The eleventh source was the old contents of slot five. Its URL now
	// serves a different frame, and the original receipt has no durable copy.
	wanted[10] = actual[4]
	request.Images = wanted
	request.Channel.Gallery = &wanted
	request.Channel.GalleryBase = &ce.GalleryBaseline{ProductID: ids.ProductID, OfferID: ids.OfferID, Photos: actual}
	// The receipt alone proves #11 cannot be verified. No remote lookup or
	// comparison of earlier frames is needed, even for an incomplete gallery.
	pub.Executor.client.Transport = flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected marketplace request %s", r.URL.Path)
		return nil, nil
	})
	for _, stage := range []string{"price", "price-readback", ce.WBLinkedGalleryReadback} {
		t.Run(stage, func(t *testing.T) {
			receipt := ce.Progress{Stage: stage, IDs: ids, UpdateRequest: &request, PhotoCount: &count, PhotoWrite: wanted, WBPhotoMatching: true}
			got, err := pub.Advance(t.Context(), "wb", request, receipt)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "needs_attention" || got.Progress.Stage != ce.GalleryConflictStage || !strings.Contains(got.Message, "№11") || !strings.Contains(strings.ToLower(got.Message), "исходник") {
				t.Fatalf("first read after submission returned %s: %s", got.Status, got.Message)
			}
		})
	}
}
