package catalogeditor

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Only supply a second comparison target while reading a prior save. It is
// never copied into the persisted request or the prepared native Update.
func currentSabyDescription(ctx context.Context, tx pgx.Tx, variant int64, r Request, s Progress) (string, error) {
	ids := s.IDs
	if s.Stage != "verify" || r.VariantID != variant || r.ProductID <= 0 || ids.ProductID == "" || ids.OfferID == "" || ids.UUID == "" ||
		r.Price != nil || r.PackagingOnly || r.ProcurementMeasurements || len(r.SabyBundle) > 0 ||
		r.Action != "update" && r.Action != "create" || r.Channel.Description != nil {
		return "", nil
	}
	var description string
	var pending []byte
	err := tx.QueryRow(ctx, `SELECT COALESCE(v.content_overrides->>'description',p.description,''),j.pending_payload
 FROM product_variants v JOIN products p ON p.id=v.product_id
 JOIN catalog_editor_publications j ON j.variant_id=v.id AND j.channel='saby' AND j.execution_mode='live'
 JOIN catalog_editor_remote_links l ON l.variant_id=j.variant_id AND l.channel=j.channel AND l.execution_mode=j.execution_mode
 WHERE v.id=$1 AND v.product_id=$2 AND v.archived_at IS NULL
 AND (NULLIF(v.saby_id,'') IS NULL OR v.saby_id=$3) AND l.remote_id=$3 AND l.offer_id=$4`, variant, r.ProductID, ids.ProductID, ids.OfferID).Scan(&description, &pending)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !allowsSabyDescription(r, ids, description, pending) {
		return "", nil
	}
	return description, nil
}

func allowsSabyDescription(r Request, ids RemoteIDs, site string, pending []byte) bool {
	site = strings.TrimSpace(site)
	if site == "" || site == strings.TrimSpace(r.Description) {
		return false
	}
	if pending == nil {
		return true
	}
	var next Request
	return DecodePublicationRequest("saby", pending, &next) == nil && next.Action == "update" &&
		next.ProductID == r.ProductID && next.VariantID == r.VariantID && next.ExistingID == ids.ProductID &&
		(next.SabyID == "" || next.SabyID == ids.ProductID) && (next.SabyUUID == "" || strings.EqualFold(next.SabyUUID, ids.UUID)) &&
		(next.Saby.ExistingCode == "" || next.Saby.ExistingCode == ids.OfferID) && next.Channel.Description == nil &&
		next.Price == nil && !next.PackagingOnly && !next.ProcurementMeasurements && len(next.SabyBundle) == 0 &&
		strings.TrimSpace(next.Description) == site
}
