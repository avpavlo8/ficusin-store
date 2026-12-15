package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestCurrentShiftedCropReadOnly(t *testing.T) {
	const domain = "https://seller.example.com"
	source := image.NewRGBA(image.Rect(0, 0, 480, 640))
	for y := 0; y < 640; y++ {
		for x := 0; x < 480; x++ {
			leaf := uint8(40)
			if (x-230)*(x-230)+(y-310)*(y-310) < 150*150 || x > 70 && x < 100 && y > 100 {
				leaf = 180
			}
			source.SetRGBA(x, y, color.RGBA{R: uint8(40 + x/3), G: leaf, B: uint8(45 + y/4), A: 255})
		}
	}
	for _, tc := range []struct {
		name string
		wb   bool
		crop image.Rectangle
		want string
	}{
		{"square shifted", false, image.Rect(0, 115, 480, 595), "synced"},
		{"portrait zoom shifted", true, image.Rect(15, 5, 477, 621), "synced"},
		{"portrait seller zoom", true, image.Rect(24, 28, 456, 604), "synced"},
		{"unrelated portrait detail", true, image.Rect(90, 120, 390, 520), "needs_attention"},
		{"excessive crop", false, image.Rect(50, 90, 350, 390), "needs_attention"},
		{"wrong format", true, image.Rect(0, 115, 480, 595), "needs_attention"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := image.NewRGBA(tc.crop)
			for y := tc.crop.Min.Y; y < tc.crop.Max.Y; y++ {
				for x := tc.crop.Min.X; x < tc.crop.Max.X; x++ {
					p := source.RGBAAt(x, y)
					contrast := func(v uint8) uint8 { return uint8((int(v)-110)*11/10 + 115) }
					edited.SetRGBA(x, y, color.RGBA{R: contrast(p.R), G: contrast(p.G), B: contrast(p.B), A: 255})
				}
			}
			client := &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
				buf := new(bytes.Buffer)
				img := source
				if r.URL.Path == "/remote.jpg" {
					img = edited
				}
				if err := jpeg.Encode(buf, img, &jpeg.Options{Quality: 90}); err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(buf), ContentLength: int64(buf.Len())}, nil
			})}
			m := newCatalogPhotoMatcher(client)
			m.flowwow, m.wildberries, m.readPortrait = !tc.wb, tc.wb, tc.wb
			s := ce.Progress{CheckSitePhotos: []string{domain + "/source.jpg"}}
			live := []string{domain + "/remote.jpg"}
			result, err := compareCurrentPhotos(t.Context(), m, s, live, 6)
			if err != nil || result.Status != tc.want {
				t.Fatalf("read-only match: %s %v", result.Message, err)
			}
			if hits, err := m.presence(t.Context(), s.CheckSitePhotos[0], live); err != nil || len(hits) != 0 {
				t.Fatalf("ordinary edit accepted crop: %v %v", hits, err)
			}
		})
	}
}
