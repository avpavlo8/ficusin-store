package integration

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/photos"
	"golang.org/x/image/draw"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
)

// Bound the decoded-image memory used by all open unified gallery editors.
var gallerySampleSlots = semaphore.NewWeighted(2)

func IsEditorGalleryPhotoURL(raw string) bool {
	u, err := url.Parse(raw)
	return len(raw) <= 8192 && err == nil && validateSabyEditorImageURL(u) == nil
}

// EditorGalleryGroups reports interchangeable public photo URLs. A failed
// download or ambiguous match leaves the photo available as a separate frame.
func EditorGalleryGroups(ctx context.Context, sources map[string][]string) ([][]string, bool) {
	client := newSabyEditorImageClient()
	defer client.CloseIdleConnections()
	return editorGalleryGroups(ctx, sources, client)
}

type editorGalleryFrame struct {
	url         string
	wildberries bool
	sample      catalogPhotoSample
}

func editorGalleryGroups(ctx context.Context, sources map[string][]string, client *http.Client) ([][]string, bool) {
	frames := []editorGalleryFrame{}
	seen := map[string]int{}
	for _, channel := range []string{"site", "wb", "ozon", "flowwow"} {
		for _, url := range sources[channel] {
			if i, ok := seen[url]; ok {
				frames[i].wildberries = frames[i].wildberries || channel == "wb"
				continue
			}
			seen[url] = len(frames)
			frames = append(frames, editorGalleryFrame{url: url, wildberries: channel == "wb"})
		}
	}
	if len(frames) < 2 {
		return [][]string{}, true
	}
	// The editor can display arbitrarily large historical galleries; never
	// turn a single read into unbounded downloads or decodes.
	complete := len(frames) <= 100
	frames = frames[:min(100, len(frames))]
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	var work errgroup.Group
	work.SetLimit(2)
	for i := range frames {
		work.Go(func() error {
			if err := gallerySampleSlots.Acquire(ctx, 1); err != nil {
				return nil
			}
			defer gallerySampleSlots.Release(1)
			frames[i].sample = editorGallerySample(ctx, client, frames[i].url, frames[i].wildberries)
			return nil
		})
	}
	_ = work.Wait()
	clusters := [][]int{}
	for i, frame := range frames {
		if frame.sample.pixels == nil {
			complete = false
			continue
		}
		matched := -1
		for j, cluster := range clusters {
			// Do not infer transitivity: every member must independently match.
			if !slices.ContainsFunc(cluster, func(k int) bool { return !sameEditorFrame(frame.sample, frames[k].sample) }) {
				if matched >= 0 {
					matched = -1
					break
				}
				matched = j
			}
		}
		if matched < 0 {
			clusters = append(clusters, []int{i})
		} else {
			clusters[matched] = append(clusters[matched], i)
		}
	}
	groups := [][]string{}
	for _, cluster := range clusters {
		if len(cluster) < 2 {
			continue
		}
		group := make([]string, 0, len(cluster))
		for _, i := range cluster {
			group = append(group, frames[i].url)
		}
		groups = append(groups, group)
	}
	return groups, complete
}

func editorGallerySample(ctx context.Context, client *http.Client, source string, wb bool) catalogPhotoSample {
	raw, _, err := downloadSabyEditorImage(ctx, client, source)
	if err != nil {
		return catalogPhotoSample{}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 25_000_000/cfg.Height {
		return catalogPhotoSample{}
	}
	img, err := photos.Decode(raw)
	if err != nil {
		return catalogPhotoSample{}
	}
	b := img.Bounds()
	if wb {
		b = wildberriesPhotoContentBounds(img)
	}
	const side = 128
	sample := catalogPhotoSample{width: b.Dx(), height: b.Dy(), pixels: image.NewRGBA(image.Rect(0, 0, side, side))}
	draw.BiLinear.Scale(sample.pixels, sample.pixels.Bounds(), img, b, draw.Src, nil)
	return sample
}

func sameEditorFrame(a, b catalogPhotoSample) bool {
	// Compare the entire composition; a cropped image or a small infographic
	// overlay must retain its own tile. Reject localized changes as well as a
	// global colour/aspect difference (ordinary CDN resizing/JPEG is allowed).
	crossA, crossB := int64(a.width)*int64(b.height), int64(b.width)*int64(a.height)
	if (max(crossA, crossB)-min(crossA, crossB))*100 > max(crossA, crossB) {
		return false
	}
	total := 0
	for i, x := range a.pixels.Pix {
		y := b.pixels.Pix[i]
		delta := int(max(x, y) - min(x, y))
		if delta > 16 {
			return false
		}
		total += delta
	}
	return total <= len(a.pixels.Pix)
}
