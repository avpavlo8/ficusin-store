package catalogeditor

import (
	"encoding/json"
	"slices"
)

const FlowwowRetrySavedGallery = "flowwow-retry-saved-gallery"
const FlowwowUnknownCover = "Не удалось подтвердить текущую обложку Flowwow. Проверьте галерею и выберите обложку в редакторе."

// A linked update without an explicit selection changes the gallery only
// when it carries a delta against a known site baseline.
func FlowwowKeepsExistingGallery(r Request, baseline *SitePhotoBaseline) bool {
	return r.Channel.Gallery == nil && (r.PreserveChannelGallery || baseline == nil ||
		len(baseline.Before) == 0 || slices.Equal(baseline.Before, r.Images))
}

func FrozenFlowwowGallery(r Request, ids RemoteIDs) bool {
	b := r.Channel.GalleryBase
	g := r.Channel.Gallery
	return r.Action == "update" && r.ExistingID != "" && r.ExistingID == ids.OfferID &&
		r.PreserveChannelGallery && g != nil && b != nil && b.ProductID == ids.ProductID &&
		b.OfferID == ids.OfferID && len(*g) > 0 && len(*g) <= FlowwowGalleryLimit &&
		len(b.Photos) == len(*g) && slices.Equal(*g, r.Images)
}

// Only a stored outgoing gallery can authorize reordering the current remote images.
func FlowwowSubmittedGallery(r Request, p Progress) []string {
	expected := r.Images[:min(len(r.Images), FlowwowGalleryLimit)]
	if p.PhotoCount != nil && *p.PhotoCount == len(expected) && slices.Equal(p.PhotoWrite, expected) {
		return expected
	}
	if p.PhotoCount == nil && (r.Action == "create" || r.Action == "resolve") {
		var native struct {
			Offer  string   `json:"offerId"`
			Images []string `json:"images"`
		}
		if json.Unmarshal(p.Native, &native) == nil && native.Offer == p.IDs.OfferID && slices.Equal(native.Images, expected) {
			return expected
		}
	}
	return nil
}
