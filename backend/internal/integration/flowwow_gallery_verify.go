package integration

import (
	"context"
	"fmt"
	"net/url"
	"strings"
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
