package admin

import (
	"encoding/json"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Checking the old payload while another edit waits would let the worker
// publish that edit automatically after a successful read. Only check the
// newest saved content, and only if both requests identify the same card.
func canCheckPendingFlowwow(product, variant int64, status, message, remote, offer string, raw, pending []byte, hash string, p ce.Progress) bool {
	if len(pending) == 0 || hash == "" || editorPublicationFingerprint("flowwow", pending) != hash ||
		!currentGalleryCheck(product, variant, "flowwow", status, message, remote, offer, raw, p) ||
		!currentGalleryCheck(product, variant, "flowwow", status, message, remote, offer, pending, p) {
		return false
	}
	var old, next ce.Request
	if json.Unmarshal(raw, &old) != nil || json.Unmarshal(pending, &next) != nil ||
		(old.Action != "update" && old.Action != "link") || next.Action != "update" ||
		next.Channel.PublicationPaused || next.Channel.ReplaceLink || next.Channel.StaleLinkID != "" ||
		next.Channel.ConfirmedNewArticle != "" || next.Channel.ExistingID != "" && next.Channel.ExistingID != remote {
		return false
	}
	b := next.Channel.GalleryBase
	return b == nil || b.ProductID == remote && b.OfferID == offer
}
