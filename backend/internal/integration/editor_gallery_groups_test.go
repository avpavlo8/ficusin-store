package integration

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestEditorGalleryGroupsKeepsArtworkAndUncertainPhotos(t *testing.T) {
	encode := func(size int, artwork bool, quality int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				c := color.RGBA{byte(40 + 140*x/size), byte(35 + 110*y/size), byte(90 + 60*x/size), 255}
				if artwork && x > size/2 && x < size/2+size/16 && y > size/2 && y < size/2+size/32 {
					c = color.RGBA{255, 255, 255, 255}
				}
				img.SetRGBA(x, y, c)
			}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	files := map[string][]byte{"/original": encode(640, false, 96), "/resized": encode(320, false, 83), "/graphic": encode(320, true, 90)}
	client := &http.Client{Transport: flowwowRoundTrip(func(r *http.Request) (*http.Response, error) {
		data, ok := files[r.URL.Path]
		if !ok {
			return nil, fmt.Errorf("unavailable")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	shop := "https://shop.example/original"
	cdn := "https://cdn.example/resized"
	graphic := "https://cdn.example/graphic"
	sources := map[string][]string{"site": {shop}, "ozon": {shop, graphic}, "wb": {cdn}, "flowwow": {"https://cdn.example/missing"}}
	groups, complete := editorGalleryGroups(t.Context(), sources, client)
	if complete || !reflect.DeepEqual(groups, [][]string{{shop, cdn}}) {
		t.Fatalf("groups %v complete %t", groups, complete)
	}
	delete(sources, "flowwow")
	groups, complete = editorGalleryGroups(t.Context(), sources, client)
	if !complete || !reflect.DeepEqual(groups, [][]string{{shop, cdn}}) {
		t.Fatalf("groups %v complete %t", groups, complete)
	}
}
