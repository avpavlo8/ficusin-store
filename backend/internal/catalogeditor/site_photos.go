package catalogeditor

import "slices"

const SabyVerifiedText = "saby-verified-text"

const FlowwowGalleryLimit = 6

// SitePhotoBaseline belongs to an individual publication, not the editor draft.
// A queued revision receives its baseline when the preceding revision finishes.
type SitePhotoBaseline struct {
	FlowwowProductID   string   `json:"flowwowProductId,omitempty"`
	FlowwowSellerOrder []string `json:"flowwowSellerOrder,omitempty"`
	Before             []string `json:"before"`
	Unmanaged          []string `json:"unmanaged,omitempty"`
}

// CarrySitePhotos retains the last confirmed site gallery for the same card.
func CarrySitePhotos(channel, status string, previous, next Request, receipt Progress) *SitePhotoBaseline {
	if next.Action != "update" || previous.ProductID != next.ProductID || previous.VariantID != next.VariantID {
		return nil
	}
	target := receipt.IDs.ProductID
	if channel == "ozon" || channel == "flowwow" {
		target = receipt.IDs.OfferID
	}
	if previous.Action == "update" {
		target = previous.ExistingID
	}
	if target == "" || target != next.ExistingID {
		return nil
	}
	if channel == "saby" && receipt.Stage == SabyVerifiedText {
		return receipt.SitePhotos // The verified native Update did not include ImageData.
	}
	switch status {
	case "linked":
		// Linking an existing card establishes its identity, not ownership
		// of the files already present in its gallery.
		return &SitePhotoBaseline{Before: previous.Images, Unmanaged: previous.Images}
	case "created", "synced", "simulated":
		if status == "synced" && receipt.Stage == "done" && len(receipt.CheckSitePhotos) > 0 && (channel == "flowwow" || channel == "wb") {
			return &SitePhotoBaseline{Before: receipt.CheckSitePhotos, Unmanaged: receipt.CheckSitePhotos}
		}
		baseline := &SitePhotoBaseline{Before: previous.Images}
		// A confirmed cabinet order survives a text-only edit. Keep the
		// marketplace ID alongside it so a recycled article cannot inherit it.
		if channel == "flowwow" && status == "synced" && receipt.IDs.ProductID != "" && receipt.IDs.OfferID == target &&
			receipt.PhotoCount != nil && *receipt.PhotoCount == len(receipt.PhotoWrite) && next.Channel.Gallery == nil && slices.Equal(previous.Images, next.Images) {
			order := receipt.PhotoWrite
			if len(receipt.FlowwowConfirmedOrder) == len(order) {
				order = receipt.FlowwowConfirmedOrder
			}
			if _, valid := FlowwowPhotoKeys(order); valid {
				baseline.FlowwowProductID = receipt.IDs.ProductID
				baseline.FlowwowSellerOrder = slices.Clone(order)
			}
		}
		if receipt.SitePhotos != nil {
			for _, photo := range receipt.SitePhotos.Unmanaged {
				if slices.Contains(previous.Images, photo) {
					baseline.Unmanaged = append(baseline.Unmanaged, photo)
				}
			}
		}
		return baseline
	default:
		return receipt.SitePhotos
	}
}
