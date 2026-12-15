package catalogeditor

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Only a saved editor selection for an already linked nmID is evidence.
// "create" in the editor is not a create command when that identity exists.
func MatchesWBPlan(w Channel, ids RemoteIDs) bool {
	return ids.ProductID != "" && ids.OfferID != "" && ids.Barcode != "" &&
		w.ExistingID == ids.ProductID && w.Article != nil && strings.TrimSpace(*w.Article) == ids.OfferID &&
		(w.Mode == "link" || w.Mode == "create") && !w.PublicationPaused && !w.ReplaceLink &&
		w.StaleLinkID == "" && w.ConfirmedNewArticle == "" && w.GalleryBase == nil && w.Gallery == nil
}

// Hash the current editor inputs and the two publication versions before
// reading WB. The same proof is required again after the network round trip.
func WBPlanSnapshot(ctx context.Context, tx pgx.Tx, product, variant int64, mode string, ids RemoteIDs) (string, *Request, error) {
	var market []byte
	var stamp string
	r := Request{Action: "update", ProductID: product, VariantID: variant, ExistingID: ids.ProductID, Barcode: ids.Barcode}
	err := tx.QueryRow(ctx, `SELECT item->'marketplace',COALESCE(v.content_overrides->>'name',p.name),
 COALESCE(v.content_overrides->>'description',p.description,''),
 encode(sha256(convert_to(jsonb_build_array(item,v.content_overrides,v.base_price_minor,p.name,p.description,
 j.payload,j.pending_payload,j.fingerprint,j.pending_fingerprint,l.remote_id,l.offer_id,l.barcode,
 (SELECT jsonb_agg(to_jsonb(m) ORDER BY m.id) FROM product_media m WHERE m.product_id=p.id AND (m.variant_id=v.id OR m.variant_id IS NULL)),
 (SELECT jsonb_agg(to_jsonb(a) ORDER BY a.attribute_id) FROM variant_attribute_values a WHERE a.variant_id=v.id))::text,'UTF8')),'hex')
 FROM catalog_editor_publications j JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
 JOIN product_variants v ON v.id=j.variant_id JOIN products p ON p.id=v.product_id
 JOIN catalog_editor_plans plan ON plan.product_id=p.id
 CROSS JOIN LATERAL jsonb_array_elements(plan.config->'variants') item
 WHERE j.variant_id=$1 AND j.channel='wb' AND j.execution_mode=$2 AND v.product_id=$3 AND v.archived_at IS NULL
 AND item->>'variantId'=v.id::text AND (item->'photoOrder' IS NULL OR item->'photoOrder'='null'::jsonb)
 AND (SELECT count(*) FROM jsonb_array_elements(plan.config->'variants') x WHERE x->>'variantId'=v.id::text)=1
 AND l.remote_id=$4 AND l.offer_id=$5 AND l.barcode=$6 FOR UPDATE OF j FOR SHARE OF l,plan`,
		variant, mode, product, ids.ProductID, ids.OfferID, ids.Barcode).Scan(&market, &r.Name, &r.Description, &stamp)
	if err == pgx.ErrNoRows {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if json.Unmarshal(market, &r.Marketplace) != nil || !MatchesWBPlan(r.Marketplace.WB, ids) {
		return "", nil, nil
	}
	r.Channel = r.Marketplace.WB
	return stamp, &r, nil
}

func finishWBPlanCheck(ctx context.Context, tx pgx.Tx, variant, product int64, mode string, attempts int, s Progress, result Result) error {
	stamp, _, err := WBPlanSnapshot(ctx, tx, product, variant, mode, s.IDs)
	if err != nil {
		return err
	}
	// The receipt is content-only. Do not refresh links, publish stale payloads
	// or release a pending edit that arrived while this proof was being read.
	if s.CurrentWBPlan == nil || stamp == "" || stamp != s.WBPlanStamp {
		result.Status, result.Message = "needs_attention", "План WB, фотографии или привязка изменились. Повторите сверку."
	}
	if result.Status != "synced" {
		result.Status = "needs_attention"
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status=$4,message=$5,lease_until=NULL,updated_at=now(),
 progress=CASE WHEN $4='synced' THEN $7::jsonb ELSE progress END,
 payload=CASE WHEN $4='synced' THEN COALESCE(pending_payload,payload) ELSE payload END,
 fingerprint=CASE WHEN $4='synced' THEN COALESCE(pending_fingerprint,fingerprint) ELSE fingerprint END,
 pending_payload=CASE WHEN $4='synced' THEN NULL ELSE pending_payload END,
 pending_fingerprint=CASE WHEN $4='synced' THEN NULL ELSE pending_fingerprint END
 WHERE variant_id=$1 AND channel='wb' AND execution_mode=$2 AND attempts=$3 AND status='processing'
 AND progress->>'wbPlanStamp'=$6 AND progress->>'stage'=$8`, variant, mode, attempts+1, result.Status, result.Message, s.WBPlanStamp, Progress{Stage: "done", IDs: s.IDs, CheckSitePhotos: s.CheckSitePhotos}, CurrentGalleryCheck)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
