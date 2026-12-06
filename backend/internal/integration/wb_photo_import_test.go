package integration

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"slices"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/testsupport"
)

type wbImportStore struct{ *testsupport.FileStorage }

func (s wbImportStore) PublicURL(key string) string { return "https://shop.example/" + key }

func TestWBImportRetainsOriginalsAndValidatesUnchangedSlots(t *testing.T) {
	ctx := t.Context()
	webp, err := os.ReadFile("../photos/testdata/color-bars.webp")
	if err != nil {
		t.Fatal(err)
	}
	var frame bytes.Buffer
	if err := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	secondImage := frame.Bytes()
	const first = "https://basket-01.wbbasket.ru/big/1.webp"
	const second = "https://basket-01.wbbasket.ru/big/2.webp"
	store := wbImportStore{testsupport.NewFileStorage()}
	files := wbPhotoFiles{first: webp, second: secondImage}
	pub := &CatalogPublisher{WBPhotoStorage: store, photoClient: files.client()}
	slots := []string{first, second}
	frozen, err := pub.ImportWBPhotos(ctx, slots)
	if err != nil {
		t.Fatal(err)
	}
	if len(frozen) != 2 || frozen[0] == frozen[1] || frozen[0] != store.PublicURL(wbSnapshotKey(webp, "webp")) {
		t.Fatalf("bad snapshot: %v", frozen)
	}
	check, err := pub.ImportWBPhotos(ctx, slots)
	if err != nil || !slices.Equal(check, frozen) {
		t.Fatalf("unstable retry: %v, %v", check, err)
	}
	base := &ce.GalleryBaseline{ProductID: "42", OfferID: "sku", Photos: slots, PhotoSources: frozen}
	desired := []string{frozen[0]}
	request := ce.Request{Action: "updating", Images: desired, Channel: ce.Channel{Gallery: &desired, GalleryBase: base}}
	ids := ce.RemoteIDs{ProductID: "42", OfferID: "sku", Gallery: &ce.RemoteGallery{Photos: slots}}
	conflict := func() string {
		return galleryReplacementConflict(ctx, pub.galleryMatcher("wb"), request, ce.Progress{}, ids)
	}
	if msg := conflict(); msg != "" {
		t.Fatal(msg)
	}
	files[first] = secondImage
	if msg := conflict(); msg == "" {
		t.Fatal("same URLs incorrectly confirmed previous contents")
	}
	updated, err := pub.ImportWBPhotos(ctx, slots)
	if err != nil || updated[0] != frozen[1] {
		t.Fatalf("wrong replacement: %v %v", updated, err)
	}
	original, err := store.Get(ctx, wbSnapshotKey(webp, "webp"))
	if err != nil || !bytes.Equal(original, webp) {
		t.Fatal("lost original webp bytes")
	}
	files[second] = webp[:12]
	if partial, err := pub.ImportWBPhotos(ctx, slots); err == nil || partial != nil {
		t.Fatalf("partial snapshot returned: %v %v", partial, err)
	}
}

func TestWBPhotoImportRejectsPrivateSourcesBeforeTransport(t *testing.T) {
	pub := &CatalogPublisher{WBPhotoStorage: wbImportStore{testsupport.NewFileStorage()}, photoClient: &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) { panic("private source reached transport") })}}
	if copies, err := pub.ImportWBPhotos(t.Context(), []string{"https://127.0.0.1/a.webp"}); err == nil || copies != nil {
		t.Fatalf("unsafe import: %v %v", copies, err)
	}
}
