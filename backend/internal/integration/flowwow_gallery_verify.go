package integration

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Seller API confirms which frames arrived. The public product page is the
// source for their display order; the API can list the public cover last.
type flowwowGalleryVerification struct {
	issue        string
	confirmation string
}

const flowwowFramesConfirmed = "Название, описание и все фотографии подтверждены в Flowwow. Порядок на витрине не проверен."

func (c *FlowwowClient) verifyFlowwowGallery(ctx context.Context, expected []string, card *FlowwowProduct) flowwowGalleryVerification {
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	if len(expected) == 0 || len(expected) != len(card.Images) || !nativeFlowwowGallery(card.Images) {
		return flowwowGalleryVerification{issue: flowwowGalleryIssue(ctx, matcher, expected, card.Images)}
	}
	ordered, err := matcher.flowwowPhotoPermutation(ctx, expected, card.Images)
	if err != nil {
		return flowwowGalleryVerification{issue: err.Error()}
	}
	return c.checkFlowwowStorefront(ctx, matcher, ordered, card)
}

// Preserve seller frames while propagating changes to identifiable site photos.
func (c *FlowwowClient) defaultUpdateGallery(ctx context.Context, r ce.Request, baseline *ce.SitePhotoBaseline, live []string) []string {
	after := flowwowImages(r.Images)
	if r.PreserveChannelGallery || baseline == nil || len(baseline.Unmanaged) > 0 || len(after) == 0 {
		return live
	}
	before := flowwowImages(baseline.Before)
	if slices.Equal(before, after) || len(before) == 0 {
		return live
	}
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	// Rehosted Flowwow originals live on the seller CDN. Other source URLs can
	// be compared directly without fetching unrelated merchant-hosted images.
	matcher.exactURLs = !nativeFlowwowGallery(live)
	if slices.Equal(before, live) || !matcher.exactURLs && flowwowGalleryIssue(ctx, matcher, before, live) == "" {
		return after
	}
	// In a mixed gallery only change photos with exact, unique evidence of site
	// ownership. Keep a custom cover and the relative order of all other frames.
	for _, source := range before {
		matches, err := matcher.matches(ctx, source, live)
		if err != nil || len(matches) != 1 {
			return live
		}
	}
	changes, err := matcher.delta(ctx, live, &ce.SitePhotoBaseline{Before: before}, after)
	if err != nil {
		return live
	}
	merged := changes.apply(live)
	if len(merged) == 0 || len(merged) > ce.FlowwowGalleryLimit {
		return live
	}
	return merged
}

// Seller API can return the cover last. A public page may expose just the
// cover; keep the API order of the remaining frames in that case.
func (c *FlowwowClient) editorGallery(ctx context.Context, card *FlowwowProduct) (*[]string, bool) {
	if card.Images == nil {
		return nil, false
	}
	photos := slices.Clone(card.Images)
	if !nativeFlowwowGallery(photos) || len(photos) <= 1 {
		return &photos, true
	}
	displayed := c.storefrontGallery(ctx, card)
	if len(displayed) == 0 || len(displayed) > len(photos) {
		return &photos, false
	}
	// The social preview may be a differently sized CDN rendition of the
	// same original. Accept a unique directory/filename pair only.
	key := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || storefrontImage(raw) == "" {
			return ""
		}
		return path.Base(path.Dir(u.Path)) + "/" + path.Base(u.Path)
	}
	for i, src := range displayed {
		sourceKey := key(src)
		match := -1
		for j, remote := range photos {
			if sourceKey == "" || key(remote) != sourceKey {
				continue
			}
			if match >= 0 || j < i {
				return &card.Images, false
			}
			match = j
		}
		if match < 0 {
			return &card.Images, false
		}
		frame := photos[match]
		copy(photos[i+1:match+1], photos[i:match])
		photos[i] = frame
	}
	return &photos, true
}

func nativeFlowwowGallery(images []string) bool {
	for _, address := range images {
		if !isFlowwowPhotoURL(address) {
			return false
		}
	}
	return len(images) > 0
}

func isFlowwowPhotoURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && (u.Hostname() == "flowwow-images.com" || strings.HasSuffix(u.Hostname(), ".flowwow-images.com"))
}

func (c *FlowwowClient) checkFlowwowStorefront(ctx context.Context, matcher *catalogPhotoMatcher, ordered []string, card *FlowwowProduct) flowwowGalleryVerification {
	displayed := c.storefrontGallery(ctx, card)
	if len(displayed) == 0 {
		return flowwowGalleryVerification{confirmation: flowwowFramesConfirmed}
	}
	for i, frame := range displayed[:min(len(displayed), len(ordered))] {
		if frame == ordered[i] {
			continue
		}
		wanted, err := matcher.sample(ctx, ordered[i])
		if err != nil {
			return flowwowGalleryVerification{confirmation: flowwowFramesConfirmed}
		}
		actual, err := matcher.sample(ctx, frame)
		if err != nil {
			return flowwowGalleryVerification{confirmation: flowwowFramesConfirmed}
		}
		if !wanted.equivalent(actual, false) && (wanted.square == nil || !wanted.square.equivalent(actual, false)) {
			return flowwowGalleryVerification{issue: fmt.Sprintf("На витрине Flowwow отличается фото №%d", i+1)}
		}
	}
	if len(displayed) > len(ordered) {
		return flowwowGalleryVerification{issue: fmt.Sprintf("На витрине Flowwow %d фото, ожидалось %d", len(displayed), len(ordered))}
	}
	if len(displayed) < len(ordered) {
		return flowwowGalleryVerification{confirmation: "Название, описание и все фотографии подтверждены в Flowwow. Обложка на витрине совпадает."}
	}
	return flowwowGalleryVerification{confirmation: "Название, описание, обложка и порядок фотографий подтверждены на витрине Flowwow."}
}
