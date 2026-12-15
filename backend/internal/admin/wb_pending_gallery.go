package admin

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"slices"
)

// The site EAN and the WB barcode are separate namespaces. Bind the read
// to the receipt's seller barcode, then require a fresh exact WB match.
// A pending explicit gallery needs its own matching target and a separate
// presence check for all selected frames. No order is written by this action.
func wbCurrentUpdate(product, variant int64, status, message, remote, offer string, raw, pending []byte, hash string, p ce.Progress) (*ce.Request, bool) {
	if remote == "" || offer == "" || p.IDs.ProductID != remote || p.IDs.OfferID != offer || p.IDs.Barcode == "" || p.ReapplyPayload ||
		status != "needs_attention" && status != "failed" {
		return nil, false
	}
	h := p.UpdateRequest
	if h == nil || h.Action != "updating" || h.ExistingID != remote && h.ExistingID != offer || h.Price != nil || h.WBInitialPrice != nil || h.PackagingOnly || h.ProcurementMeasurements ||
		h.Barcode != "" && h.Barcode != p.IDs.Barcode {
		return nil, false
	}
	switch p.Stage {
	case ce.CurrentGalleryCheck, ce.WBLinkedGalleryReadback:
	case "price":
		if message != "Связь WB изменилась. Цена не отправлялась" || p.Ambiguous && h.Barcode != p.IDs.Barcode {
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
	// An existing WB link may have been entered by seller article instead
	// of nmID. Resolve only the recorded pair, never a new destination.
	if r.Action == "link" && c.UpdateLinkedContent && (c.ExistingID == remote || c.ExistingID == offer) &&
		r.SellerArticle("wb") == offer && h.Barcode == p.IDs.Barcode {
		r.Action, r.ExistingID = "update", remote
	}
	if r.Action == "update" && r.ExistingID == offer && h.ExistingID == offer && h.Barcode == p.IDs.Barcode && r.SellerArticle("wb") == offer {
		r.ExistingID = remote
	}
	// An old shared marketplace article can be an Ozon identifier. An
	// explicit WB article remains authoritative and cannot be overwritten.
	if c.Article == nil && r.Marketplace.WB.Article == nil && h.SellerArticle("wb") == offer && h.Barcode == p.IDs.Barcode && r.ExistingID == remote {
		r.Channel.Article = &offer
	}
	retryingRead := p.Stage == ce.CurrentGalleryCheck && p.CheckWBUpdate != nil &&
		p.CheckWBUpdate.ExistingID == remote && p.CheckWBUpdate.SellerArticle("wb") == offer &&
		p.CheckWBUpdate.ProductID == product && p.CheckWBUpdate.VariantID == variant
	if h.SellerArticle("wb") != offer && (p.Stage != "price" && !retryingRead || h.ExistingID != remote || h.Barcode != p.IDs.Barcode || r.SellerArticle("wb") != offer) {
		return nil, false
	}
	if r.ProductID != product || r.VariantID != variant || r.Action != "update" || r.ExistingID != remote || r.SellerArticle("wb") != offer ||
		r.Price != nil || r.WBInitialPrice != nil || r.PackagingOnly || r.ProcurementMeasurements || c.PublicationPaused || c.ReplaceLink || c.StaleLinkID != "" || c.ConfirmedNewArticle != "" {
		return nil, false
	}
	if b := c.GalleryBase; b != nil && (b.ProductID != remote || b.OfferID != offer) {
		return nil, false
	}
	if pending == nil && (p.Stage == ce.WBLinkedGalleryReadback || retryingRead && p.CheckWBUpdate.Channel.Gallery == nil) && p.PhotoCount != nil && *p.PhotoCount > 0 && h.Barcode == p.IDs.Barcode {
		// The receipt describes an old upload. A manager explicitly chose the
		// current site photographs, not a replay of that old frame count.
		r.Channel.Gallery, r.Channel.GalleryBase = nil, nil
		return &r, true
	}
	if c.Gallery != nil && (c.GalleryBase == nil || len(*c.Gallery) == 0 || len(*c.Gallery) > 30 || validateEditorPhotoURLs(*c.Gallery) != nil || !slices.Equal(*c.Gallery, r.Images)) {
		return nil, false
	}
	return &r, true
}
