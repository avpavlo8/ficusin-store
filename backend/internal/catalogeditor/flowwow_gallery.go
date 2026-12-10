package catalogeditor

import (
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strings"
)

const FlowwowRetrySavedGallery = "flowwow-retry-saved-gallery"
const FlowwowRetryObservedGallery = "flowwow-retry-observed-gallery"
const FlowwowObservedGalleryMismatch = "Галерея Flowwow изменилась. Скопируйте актуальный порядок из кабинета."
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

// The seller UI and API serve differently sized versions of the same original.
func FlowwowPhotoKeys(photos []string) ([]string, bool) {
	if len(photos) < 1 || len(photos) > FlowwowGalleryLimit {
		return nil, false
	}
	keys := make([]string, 0, len(photos))
	for _, address := range photos {
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
			(u.Hostname() != "flowwow-images.com" && !strings.HasSuffix(u.Hostname(), ".flowwow-images.com")) ||
			!strings.HasPrefix(u.Path, "/data/flowers/") || strings.HasSuffix(u.Path, "/") {
			return nil, false
		}
		key := path.Base(path.Dir(u.Path)) + "/" + path.Base(u.Path)
		if slices.Contains(keys, key) {
			return nil, false
		}
		keys = append(keys, key)
	}
	return keys, true
}

func FlowwowOrderObservedPhotos(observed, live []string) ([]string, bool) {
	want, wantOK := FlowwowPhotoKeys(observed)
	found, foundOK := FlowwowPhotoKeys(live)
	if !wantOK || !foundOK || len(want) != len(found) {
		return nil, false
	}
	ordered := make([]string, 0, len(want))
	for _, key := range want {
		index := slices.Index(found, key)
		if index < 0 {
			return nil, false
		}
		ordered = append(ordered, live[index])
	}
	return ordered, true
}
