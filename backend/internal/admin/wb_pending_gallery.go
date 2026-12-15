package admin

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// The site EAN and the WB barcode are separate namespaces. Bind the read
// to the receipt's seller barcode, then require a fresh exact WB match.
// Never promote a pending creation, price, identity change or explicit order.
func wbCurrentUpdate(product, variant int64, status, message, remote, offer string, raw, pending []byte, hash string, p ce.Progress) (*ce.Request, bool) {
	if remote == "" || offer == "" || p.IDs.ProductID != remote || p.IDs.OfferID != offer || p.IDs.Barcode == "" || p.ReapplyPayload ||
		status != "needs_attention" && status != "failed" {
		return nil, false
	}
	h := p.UpdateRequest
	if h == nil || h.Action != "updating" || h.ExistingID != remote || h.SellerArticle("wb") != offer || h.Price != nil || h.WBInitialPrice != nil || h.PackagingOnly || h.ProcurementMeasurements ||
		h.Barcode != "" && h.Barcode != p.IDs.Barcode {
		return nil, false
	}
	switch p.Stage {
	case ce.CurrentGalleryCheck, ce.WBLinkedGalleryReadback:
	case "price":
		if p.Ambiguous || message != "Связь WB изменилась. Цена не отправлялась" {
			return nil, false
		}
	default:
		return nil, false
	}
	var r ce.Request
	if json.Unmarshal(raw, &r) != nil || r.ProductID != product || r.VariantID != variant || r.Price != nil || r.WBInitialPrice != nil || r.PackagingOnly || r.ProcurementMeasurements {
		return nil, false
	}
	if pending != nil {
		if hash == "" || editorPublicationFingerprint("wb", pending) != hash {
			return nil, false
		}
		r = ce.Request{}
		if json.Unmarshal(pending, &r) != nil {
			return nil, false
		}
	}
	c := r.Channel
	if r.ProductID != product || r.VariantID != variant || r.Action != "update" || r.ExistingID != remote || r.SellerArticle("wb") != offer ||
		r.Price != nil || r.WBInitialPrice != nil || r.PackagingOnly || r.ProcurementMeasurements || c.PublicationPaused || c.ReplaceLink || c.StaleLinkID != "" || c.ConfirmedNewArticle != "" || c.Gallery != nil || c.GalleryBase != nil {
		return nil, false
	}
	return &r, true
}
