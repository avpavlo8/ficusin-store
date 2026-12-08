package catalogeditor

import "slices"

// SameGallery compares an explicit selection and the remote snapshot used to authorize it.
func (a Channel) SameGallery(b Channel) bool {
	if a.Gallery == nil || b.Gallery == nil || !slices.Equal(*a.Gallery, *b.Gallery) {
		return false
	}
	x, y := a.GalleryBase, b.GalleryBase
	if x == nil || y == nil {
		return x == y
	}
	return x.ProductID == y.ProductID && x.OfferID == y.OfferID && slices.Equal(x.Photos, y.Photos) && slices.Equal(x.PhotoSources, y.PhotoSources)
}

// PendingPublicationProgress promotes a saved revision only after the old
// operation is finished, or before any uncertain creation could have occurred.
// A rejected Ozon draft retains its creation proof and starts with a read.
func PendingPublicationProgress(channel, status string, previous, next Request, receipt Progress) (Progress, bool) {
	if next.ProductID <= 0 || next.VariantID <= 0 || next.ProductID != previous.ProductID || next.VariantID != previous.VariantID {
		return Progress{}, false
	}
	if (channel == "wb" || channel == "ozon") && !next.PackagingOnly && (next.SellerArticle(channel) == "" || next.Barcode == "") {
		return Progress{}, false
	}
	if channel == "ozon" && OzonReapplyOutcomeUnknown(receipt) {
		return Progress{}, false
	}
	if channel == "saby" && receipt.IDs.ProductID != "" {
		if status != "created" && status != "synced" && status != "linked" && status != "failed" {
			return Progress{}, false
		}
		return SabyPublicationRevision(status, previous, next, receipt)
	}
	if status == "needs_attention" && (channel == "wb" && receipt.Stage == GalleryConflictStage ||
		channel == "ozon" && receipt.Stage == OzonImportSkipped) {
		oldGallery := previous.Channel
		if receipt.UpdateRequest != nil {
			oldGallery = receipt.UpdateRequest.Channel
		}
		base := next.Channel.GalleryBase
		ids := receipt.IDs
		target := ids.ProductID
		if channel == "ozon" {
			target = ids.OfferID
		}
		// A replacement saved during the old read must go through a fresh
		// update against the same card and its manager-approved baseline.
		if receipt.Ambiguous || receipt.ReapplyPayload || next.Action != "update" ||
			next.PackagingOnly || next.ProcurementMeasurements || next.Price != nil || next.WBInitialPrice != nil ||
			next.PreserveChannelGallery || next.Channel.SameGallery(oldGallery) || next.Channel.Gallery == nil || len(*next.Channel.Gallery) == 0 ||
			base == nil || base.Photos == nil || ids.ProductID == "" || ids.OfferID == "" ||
			next.ExistingID != target || base.ProductID != ids.ProductID ||
			next.SellerArticle(channel) != ids.OfferID || base.OfferID != ids.OfferID ||
			!slices.Equal(next.Images, *next.Channel.Gallery) {
			return Progress{}, false
		}
		return Progress{}, true
	}
	if status == "created" || status == "synced" || status == "linked" {
		return Progress{}, true
	}
	if status != "failed" {
		return Progress{}, false
	}
	if channel == "ozon" {
		if retry, ok := OzonCreationRetry(previous, next, receipt); ok {
			return retry, true
		}
	}
	if receipt.Ambiguous {
		return Progress{}, false
	}
	if receipt.IDs.ProductID != "" || !receipt.CreateAttempted {
		return Progress{}, true
	}
	// A WB error-list entry without a matching upload batch is not proof that
	// this attempt was rejected. Preserve the receipt and require reconciliation.
	return Progress{}, false
}
