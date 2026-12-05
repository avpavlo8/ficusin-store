package catalogeditor

import (
	"encoding/json"
	"slices"
)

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
