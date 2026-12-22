package integration

import (
	"bytes"
	"context"
	"encoding/json"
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
	issue          string
	confirmation   string
	confirmedOrder []string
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
		// A seller may have repeated frames under different CDN keys. A
		// complete visual match can verify content, never authorize repairs
		// or become an identity baseline for a future write.
		if matcher.flowwowFrameSetConfirmed(ctx, expected, card.Images) {
			// Compare displayed positions with the actual submitted frames,
			// never with a permutation selected from ambiguous alternatives.
			return c.checkFlowwowStorefront(ctx, matcher, expected, card)
		}
		return flowwowGalleryVerification{issue: err.Error()}
	}
	v := c.checkFlowwowStorefront(ctx, matcher, ordered, card)
	if v.issue == "" && v.confirmation != flowwowFramesConfirmed {
		v.confirmedOrder = ordered
	}
	return v
}

// A content-only update still needs an ordered gallery for products/update.
// When the public cover is unavailable, the manager's saved order can identify
// every live frame without dropping seller photos or trusting the API order.
func (c *FlowwowClient) savedFlowwowPhotoOrder(ctx context.Context, r ce.Request, card *FlowwowProduct) []string {
	base := r.Channel.GalleryBase
	selected := r.Channel.Gallery
	if !r.PreserveChannelGallery || selected == nil || base == nil || base.ProductID != fmt.Sprint(card.ProductID) ||
		base.OfferID != card.OfferID || len(*selected) == 0 || !slices.Equal(*selected, r.Images) {
		return nil
	}
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	ordered, err := matcher.flowwowPhotoPermutation(ctx, *selected, card.Images)
	if err != nil {
		return nil
	}
	return ordered
}

// Compare all outgoing fields, including explicitly cleared category properties.
func flowwowFieldsAlreadyMatch(item map[string]any, r ce.Request, card *FlowwowProduct) bool {
	return len(flowwowFieldDifferences(item, r, card)) == 0
}

func flowwowFieldDifferences(item map[string]any, r ce.Request, card *FlowwowProduct) []string {
	var differences []string
	actual := map[string]any{"offerId": card.OfferID, "productType": card.Type, "subCategoryId": card.SubCategoryID, "price": card.Price,
		"discount": card.Discount, "stock": card.Stock, "minOrderCount": card.MinOrder, "vat": card.VAT, "name": card.Name, "description": card.Description, "isPostDelivery": card.IsPostDelivery}
	sameExemption := flowwowExemption(item) && flowwowExemption(card.Properties)
	for key, value := range item {
		if sameExemption && (key == "complianceDocuments" || key == "complianceDocumentType") {
			continue
		}
		if key == "images" {
			continue
		}
		live, found := actual[key]
		if !found {
			live = card.Properties[key]
		}
		if key == "minOrderCount" && fmt.Sprint(value) == fmt.Sprint(live) {
			continue
		}
		want, err := json.Marshal(value)
		got, liveErr := json.Marshal(live)
		if err != nil || liveErr != nil || !bytes.Equal(want, got) {
			differences = append(differences, key)
		}
	}
	for key, value := range r.Channel.Attributes {
		if sameExemption && (key == "complianceDocuments" || key == "complianceDocumentType") {
			continue
		}
		if key == "complianceDocumentType" && flowwowDocumentMirror(item["complianceDocuments"], card.Properties[key]) {
			continue
		}
		if value == nil && item[key] == nil && card.Properties[key] != nil {
			differences = append(differences, key)
		}
	}
	slices.Sort(differences)
	return slices.Compact(differences)
}

// A square crop is evidence of presence only, never ownership of a frame.
// Flowwow may keep a cropped copy when rehosting the original.
func (m *catalogPhotoMatcher) appendFlowwowPhotos(ctx context.Context, live, additions []string) ([]string, error) {
	if len(live) > ce.FlowwowGalleryLimit {
		return nil, fmt.Errorf("На Flowwow уже %d фото. Обновление ограничено %d фотографиями, все кадры сохранены", len(live), ce.FlowwowGalleryLimit)
	}
	if len(live) == ce.FlowwowGalleryLimit {
		return live, nil
	}
	var missing []string
	for _, src := range additions {
		hits, err := m.matches(ctx, src, live)
		if err != nil {
			return nil, err
		}
		if len(hits) > 0 {
			continue
		}
		if !m.exactURLs {
			wanted, err := m.sample(ctx, src)
			if err != nil {
				return nil, err
			}
			if wanted.square != nil {
				for i, url := range live {
					frame, err := m.sample(ctx, url)
					if err != nil {
						return nil, err
					}
					if wanted.square.equivalent(frame, false) {
						hits = append(hits, i)
						break
					}
				}
			}
		}
		if len(hits) == 0 {
			missing = append(missing, src)
		}
	}
	filled, _, err := m.appendAvailable(ctx, live, missing, ce.FlowwowGalleryLimit)
	return filled, err
}

// Preserve seller frames while propagating changes to identifiable site photos.
func (c *FlowwowClient) defaultUpdateGallery(ctx context.Context, r ce.Request, baseline *ce.SitePhotoBaseline, live []string) ([]string, error) {
	after := flowwowImages(r.Images)
	if r.PreserveChannelGallery || baseline == nil || len(after) == 0 {
		return live, nil
	}
	before := flowwowImages(baseline.Before)
	if slices.Equal(before, after) || len(before) == 0 {
		return live, nil
	}
	matcher := newCatalogPhotoMatcher(c.imageClient)
	matcher.flowwow = true
	// Rehosted Flowwow originals live on the seller CDN. Other source URLs can
	// be compared directly without fetching unrelated merchant-hosted images.
	matcher.exactURLs = !nativeFlowwowGallery(live)
	if len(baseline.Unmanaged) > 0 {
		// After a read-only check, the seller owns the entire gallery. A
		// simple addition is safe. A wholesale replacement needs a new review.
		if !slices.ContainsFunc(baseline.Unmanaged, func(photo string) bool { return slices.Contains(after, photo) }) {
			return live, nil
		}
		_, added := catalogSitePhotoDelta(baseline, after)
		return matcher.appendFlowwowPhotos(ctx, live, added)
	}
	if slices.Equal(before, live) || !matcher.exactURLs && flowwowGalleryIssue(ctx, matcher, before, live) == "" {
		return after, nil
	}
	// In a mixed gallery only change photos with exact, unique evidence of site
	// ownership. Keep a custom cover and the relative order of all other frames.
	for _, source := range before {
		matches, err := matcher.matches(ctx, source, live)
		if err != nil || len(matches) != 1 {
			return live, nil
		}
	}
	changes, err := matcher.delta(ctx, live, &ce.SitePhotoBaseline{Before: before}, after)
	if err != nil {
		return live, nil
	}
	merged := changes.apply(live)
	if len(merged) > ce.FlowwowGalleryLimit {
		return matcher.appendFlowwowPhotos(ctx, live, changes.Added)
	}
	if len(merged) == 0 {
		return live, nil
	}
	return merged, nil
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

// Read-only evidence. A complete one-to-one matching proves that every
// expected frame arrived even when a square crop and its original match the
// same two seller copies. Deliberately return no permutation or photo IDs.
func (m *catalogPhotoMatcher) flowwowFrameSetConfirmed(ctx context.Context, want, live []string) bool {
	if len(want) != len(live) || len(want) < 2 || len(want) > ce.FlowwowGalleryLimit || !nativeFlowwowGallery(live) {
		return false
	}
	options := make([]int, len(want))
	for i, src := range want {
		a, err := m.sample(ctx, src)
		if err != nil {
			return false
		}
		for j, url := range live {
			b, err := m.sample(ctx, url)
			if err != nil {
				return false
			}
			if a.equivalent(b, false) || a.square != nil && a.square.equivalent(b, false) {
				options[i] |= 1 << j
			}
		}
	}
	var complete func(int, int) bool
	complete = func(i, used int) bool {
		if i == len(options) {
			return true
		}
		for available := options[i] &^ used; available != 0; available &= available - 1 {
			if complete(i+1, used|(available&-available)) {
				return true
			}
		}
		return false
	}
	return complete(0, 0)
}
