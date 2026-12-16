package admin

import (
	"context"
	"encoding/json"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"strings"
)

// The seller gallery was retained or repaired manually. This action only
// authorizes a fresh read of a previously identified card, never a creation.
func currentGalleryCheck(product, variant int64, ch, status, message, remote, offer string, raw []byte, p ce.Progress) bool {
	if remote == "" || offer == "" || remote != p.IDs.ProductID || offer != p.IDs.OfferID || p.ReapplyPayload ||
		(status != "failed" && status != "needs_attention") {
		return false
	}
	var r ce.Request
	if json.Unmarshal(raw, &r) != nil || r.ProductID != product || r.VariantID != variant || r.PackagingOnly || r.ProcurementMeasurements || r.Price != nil || r.WBInitialPrice != nil {
		return false
	}
	switch ch {
	case "wb":
		h := p.UpdateRequest
		if h == nil || h.Action != "updating" || h.ExistingID != remote || h.SellerArticle("wb") != offer || h.Price != nil || h.WBInitialPrice != nil || h.PackagingOnly || h.ProcurementMeasurements {
			return false
		}
		// An uncertain photo write may only be reconciled by reading the
		// exact linked card again. Never resume the price or upload stage.
		if p.Ambiguous && !canReadWBPhotoReceipt(r, p) {
			return false
		}
		switch p.Stage {
		case ce.CurrentGalleryCheck, ce.WBLinkedGalleryReadback:
			return true
		case "price", "price-readback":
			return stoppedWBPhotoRead(status, message, p) || message == "Связь WB изменилась. Цена не отправлялась"
		case "media":
			return message == ce.WBVideoProtected || strings.HasPrefix(message, "Найдено несколько совпадений фотографий") || message == "для wb допустимо максимум 30 фото"
		}
	case "flowwow":
		if r.Channel.Article != nil && strings.TrimSpace(*r.Channel.Article) != offer {
			return false
		}
		switch r.Action {
		case "update":
			if r.ExistingID != offer {
				return false
			}
		case "link":
			if r.Channel.ExistingID != remote {
				return false
			}
		case "create", "resolve":
			if p.Stage != "verify" && p.Stage != ce.CurrentGalleryCheck {
				return false
			}
		default:
			return false
		}
		return p.Stage == ce.CurrentGalleryCheck || p.Stage == "verify" || p.Stage == ce.GalleryConflictStage ||
			p.Stage == "update" && (flowwowSellerCorrection(message) || strings.Contains(message, `характеристика "composition"`))
	}
	return false
}

func (r *PostgresRepository) VerifyCurrentGallery(ctx context.Context, a Actor, product, variant int64, ch string) error {
	if !Can(a.Role, PermissionProductsManage) {
		return ErrForbidden
	}
	if (ch != "flowwow" && ch != "wb") || r.editorPublicationMode == "disabled" {
		return ErrInvalidInput
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var status, message, remote, offer string
	var raw, flowwowPending []byte
	var flowwowHash string
	var p ce.Progress
	err = tx.QueryRow(ctx, `SELECT j.status,j.message,l.remote_id,l.offer_id,j.payload,j.progress,j.pending_payload,COALESCE(j.pending_fingerprint,'')
 FROM catalog_editor_publications j JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
 JOIN product_variants v ON v.id=j.variant_id WHERE j.variant_id=$1 AND j.channel=$2 AND j.execution_mode=$3
 AND v.product_id=$4 AND v.archived_at IS NULL AND j.status IN ('failed','needs_attention')
 FOR UPDATE OF j,v FOR SHARE OF l`, variant, ch, r.editorPublicationMode, product).Scan(&status, &message, &remote, &offer, &raw, &p, &flowwowPending, &flowwowHash)
	if err != nil {
		return err
	}
	planRead := false
	if ch == "wb" && canCheckWBPlan(product, variant, status, message, remote, offer, raw, flowwowPending, flowwowHash, p) {
		stamp, current, err := ce.WBPlanSnapshot(ctx, tx, product, variant, r.editorPublicationMode, p.IDs)
		if err != nil {
			return err
		}
		if current != nil && stamp != "" {
			p.WBPlanStamp = stamp
			p.CheckWBUpdate = nil
			planRead = true
		}
	}
	if !planRead && p.WBPlanStamp != "" {
		return ErrInvalidInput
	}
	var latest *ce.Request
	if !planRead && ch == "wb" && (flowwowPending != nil || !currentGalleryCheck(product, variant, ch, status, message, remote, offer, raw, p)) {
		var ok bool
		latest, ok = wbCurrentUpdate(product, variant, status, message, remote, offer, raw, flowwowPending, flowwowHash, p)
		if !ok {
			return ErrInvalidInput
		}
	} else if !planRead && !currentGalleryCheck(product, variant, ch, status, message, remote, offer, raw, p) {
		return ErrInvalidInput
	}
	if !planRead && flowwowPending != nil {
		if latest == nil && !canCheckPendingFlowwow(product, variant, status, message, remote, offer, raw, flowwowPending, flowwowHash, p) {
			return ErrInvalidInput
		}
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications
 SET payload=pending_payload,fingerprint=pending_fingerprint,pending_payload=NULL,pending_fingerprint=NULL
 WHERE variant_id=$1 AND channel=$3 AND execution_mode=$2`, variant, r.editorPublicationMode, ch); err != nil {
			return err
		}
		raw = flowwowPending
		if ch == "flowwow" {
			p = ce.Progress{IDs: p.IDs}
		}
	}
	images, cover, err := editorSitePhotosWithCover(ctx, tx, product, variant, r.editorSiteURL, 0)
	if err != nil {
		return err
	}
	if excludesSiteCover(ch) || ch == "flowwow" {
		images = withoutSiteCover(images, cover)
	}
	if len(images) == 0 {
		// A linked Flowwow card may have only marketplace photos. The worker
		// must still find a real seller gallery and verify the saved content.
		var request ce.Request
		if ch != "flowwow" || json.Unmarshal(raw, &request) != nil || (request.Action != "update" && request.Action != "link") {
			return ErrInvalidInput
		}
	} else if err := validateEditorPhotoURLs(images); err != nil {
		return err
	}
	if ch == "wb" && (p.CheckWBPrice != nil || message == "Связь WB изменилась. Цена не отправлялась") && p.IDs.Barcode != "" {
		p.CheckWBPrice, err = wbReadbackPrice(ctx, tx, variant, r.editorPublicationMode, p.IDs)
		if err != nil {
			return err
		}
	}
	if latest != nil {
		p.CheckWBUpdate = latest
	}
	if ch == "flowwow" {
		p.LockedReads = 0
	}
	p.CheckSitePhotos = images
	p.Stage = ce.CurrentGalleryCheck
	p.RequireWBVideo = p.RequireWBVideo || message == ce.WBVideoProtected
	if err = resumeEditorPublication(ctx, tx, variant, ch, status, p, raw); err != nil {
		return err
	}
	if err = insertAudit(ctx, tx, a, "catalog.editor.gallery.read_current", "product", fmt.Sprint(product), nil, map[string]any{"variantId": variant, "channel": ch, "remoteId": remote}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func canReadWBPhotoReceipt(r ce.Request, p ce.Progress) bool {
	return (p.Stage == ce.WBLinkedGalleryReadback || p.Stage == ce.CurrentGalleryCheck) &&
		p.PhotoCount != nil && *p.PhotoCount > 0 && strings.TrimSpace(p.IDs.Barcode) != "" && r.Barcode == p.IDs.Barcode &&
		p.UpdateRequest != nil && p.UpdateRequest.Barcode == r.Barcode
}
