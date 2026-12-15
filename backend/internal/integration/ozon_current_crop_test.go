package integration

import (
	"bytes"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"testing"
)

func TestOzonCropOnlyForModeratedSitePhoto(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 480, 640))
	for y := 0; y < 640; y++ {
		for x := 0; x < 480; x++ {
			leaf := uint8(40)
			if (x-230)*(x-230)+(y-310)*(y-310) < 150*150 || x > 70 && x < 100 && y > 100 {
				leaf = 180
			}
			src.SetRGBA(x, y, color.RGBA{R: uint8(40 + x/3), G: leaf, B: uint8(45 + y/4), A: 255})
		}
	}
	const base = "https://seller.example.com/"
	for _, tc := range []struct {
		rect image.Rectangle
		ok   bool
	}{
		{image.Rect(0, 115, 480, 595), true},
		{image.Rect(15, 5, 477, 621), true},
		{image.Rect(50, 90, 350, 390), false},
	} {
		m := newCatalogPhotoMatcher(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			img := image.Image(src)
			if r.URL.Path == "/remote.jpg" {
				img = src.SubImage(tc.rect)
			}
			buf := new(bytes.Buffer)
			if err := jpeg.Encode(buf, img, &jpeg.Options{Quality: 90}); err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(buf), ContentLength: int64(buf.Len())}, nil
		})})
		s := ce.Progress{CheckSitePhotos: []string{base + "source.jpg"}}
		g := &ce.RemoteGallery{PrimaryPhoto: base + "remote.jpg", Photos: []string{base + "remote.jpg"}}
		issue, err := ozonCurrentSelectionIssue(t.Context(), m, s, g, g)
		if err != nil || (issue == "") != tc.ok {
			t.Fatalf("crop %v: %s %v", tc.rect, issue, err)
		}
		if hits, err := m.presence(t.Context(), s.CheckSitePhotos[0], g.Photos); err != nil || len(hits) != 0 {
			t.Fatal("crop allowed on regular submission")
		}
		s.GalleryBefore = &s.CheckSitePhotos
		issue, err = ozonCurrentSelectionIssue(t.Context(), m, s, g, g)
		if err != nil || issue == "" {
			t.Fatal("changed seller cover accepted")
		}
	}
}
