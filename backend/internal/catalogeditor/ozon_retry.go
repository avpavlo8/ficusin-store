package catalogeditor

import "strings"

const OzonImportPollLimit = 90

const OzonModerationReadback = "ozon-moderation-readback"

const OzonImportSkipped = "ozon-import-skipped"

// OzonCreationRetry carries creation provenance across an explicitly changed
// payload. It does not establish remote ownership: the provider must still
// read the exact article, nonempty barcode and any previously known remote ID.
func OzonCreationRetry(previous, next Request, receipt Progress) (Progress, bool) {
	if OzonReapplyOutcomeUnknown(receipt) || !receipt.CreateAttempted || previous.ProductID <= 0 || previous.VariantID <= 0 ||
		previous.ProductID != next.ProductID || previous.VariantID != next.VariantID ||
		previous.Action != "create" || next.Action != "create" ||
		previous.Channel.Mode != "create" || next.Channel.Mode != "create" ||
		previous.Barcode == "" || previous.Barcode != next.Barcode ||
		previous.SellerArticle("ozon") == "" || previous.SellerArticle("ozon") != next.SellerArticle("ozon") {
		return Progress{}, false
	}
	receipt.Stage = "reconcile"
	receipt.ReapplyPayload = true
	receipt.UpdateRequest = nil // A corrected request must not reuse old content.
	receipt.Checks = 0
	return receipt, true
}

// An old card's identity proves ownership, not whether a corrected import
// finished. Retain the unknown write boundary until its result is resolved.
func OzonReapplyOutcomeUnknown(receipt Progress) bool {
	return receipt.Stage == "ozon-reapply-unknown" || receipt.ReapplyPayload && receipt.Ambiguous && receipt.Stage == "update"
}

// A rejected import cannot be treated as approved merely because the older
// revision is still available for sale. A retry may only inspect this target.
func CanCheckOzonModeration(r Request, s Progress) bool {
	h := s.UpdateRequest
	return h != nil && !s.ReapplyPayload && !s.Ambiguous && s.TaskID > 0 &&
		s.IDs.ProductID != "" && s.IDs.OfferID != "" && r.Action == "update" && r.ExistingID == s.IDs.OfferID &&
		h.Action == "updating" && h.ExistingID == s.IDs.OfferID && h.SellerArticle("ozon") == s.IDs.OfferID &&
		r.VariantID == h.VariantID && r.ProductID == h.ProductID && r.Price == nil && h.Price == nil &&
		!r.ProcurementMeasurements && !r.PackagingOnly && !h.ProcurementMeasurements && !h.PackagingOnly
}

// A subsequent ordinary save of the same shared description does not
// invalidate an earlier readback. The newer job stays intact in the queue.
func allowsOzonSharedDescription(r Request, site string, pending []byte) bool {
	var next Request
	if DecodePublicationRequest("ozon", pending, &next) != nil || next.Action != "update" || r.ProductID != next.ProductID ||
		r.VariantID != next.VariantID || next.ExistingID != r.ExistingID || next.SellerArticle("ozon") != r.ExistingID ||
		next.Channel.Description != nil || next.Marketplace.Ozon.Description != nil || next.Price != nil || next.PackagingOnly ||
		next.ProcurementMeasurements || next.Channel.Gallery != nil || next.Channel.ReplaceLink || next.Channel.StaleLinkID != "" {
		return false
	}
	_, content := next.CatalogContent()
	return content != "" && content == strings.TrimSpace(site) && content == strings.TrimSpace(next.Description)
}
