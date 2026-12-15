package admin

import (
	"encoding/json"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// The historical hydrated payload may point at an earlier edit. Its data
// must never be resubmitted. Only an explicit comparison of the saved plan
// against the same three seller identifiers is permitted here.
func canCheckWBPlan(product, variant int64, status, message, remote, offer string, raw, pending []byte, hash string, p ce.Progress) bool {
	if (status != "needs_attention" && status != "failed") || p.IDs.ProductID != remote || p.IDs.OfferID != offer ||
		remote == "" || offer == "" || p.IDs.Barcode == "" || p.ReapplyPayload {
		return false
	}
	switch p.Stage {
	case ce.WBLinkedGalleryReadback:
		if p.PhotoCount == nil || *p.PhotoCount <= 0 {
			return false
		}
	case "price":
		if message != "Связь WB изменилась. Цена не отправлялась" {
			return false
		}
	case ce.CurrentGalleryCheck:
		if p.WBPlanStamp == "" {
			return false
		}
	default:
		return false
	}
	regular := func(data []byte) (ce.Request, bool) {
		var r ce.Request
		ok := json.Unmarshal(data, &r) == nil && r.ProductID == product && r.VariantID == variant && r.Price == nil && r.WBInitialPrice == nil && !r.PackagingOnly && !r.ProcurementMeasurements
		return r, ok
	}
	if _, ok := regular(raw); !ok {
		return false
	}
	if pending != nil {
		next, ok := regular(pending)
		if !ok || hash == "" || editorPublicationFingerprint("wb", pending) != hash ||
			next.Channel.ReplaceLink || next.Channel.StaleLinkID != "" || next.Channel.PublicationPaused || next.Channel.ConfirmedNewArticle != "" ||
			next.Channel.Gallery != nil || next.Channel.GalleryBase != nil ||
			!(next.Action == "update" && next.ExistingID == remote || next.Action == "link" && next.Channel.ExistingID == remote) ||
			next.Channel.Article != nil && next.SellerArticle("wb") != offer {
			return false
		}
	}
	return true
}
