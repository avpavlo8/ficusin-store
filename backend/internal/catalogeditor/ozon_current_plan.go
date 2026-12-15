package catalogeditor

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

const OzonPlanRead = "ozon-current-plan-read"

// OzonComparison is transient and cannot be used as an import payload.
type OzonComparison struct {
	Name, Article, Description string
	Target                     RemoteIDs
	Expected                   Request
	Pending                    *Request
	revision                   string
}

func (p *OzonComparison) Valid() bool {
	if p == nil {
		return false
	}
	ids := p.Target
	r := p.Expected
	return ids.ProductID != "" && ids.OfferID != "" && ids.SKU != "" && ids.Barcode != "" &&
		r.ProductID > 0 && r.VariantID > 0 && r.Action == "update" && r.ExistingID == ids.OfferID && r.SellerArticle("ozon") == ids.OfferID &&
		r.Price == nil && !r.PackagingOnly && !r.ProcurementMeasurements
}

// A queued replacement can only be retired after checking every field in a
// normal update for this same destination. Never consume a price or a relink.
func (p *OzonComparison) acceptsPending(next Request) bool {
	return p.Valid() && next.ProductID == p.Expected.ProductID && next.VariantID == p.Expected.VariantID &&
		next.Action == "update" && next.ExistingID == p.Target.OfferID && next.SellerArticle("ozon") == p.Target.OfferID &&
		next.Price == nil && !next.PackagingOnly && !next.ProcurementMeasurements && next.WBInitialPrice == nil &&
		!next.Channel.ReplaceLink && !next.Channel.PublicationPaused && next.Channel.StaleLinkID == "" &&
		(next.Channel.ExistingID == "" || next.Channel.ExistingID == "id:"+p.Target.ProductID || next.Channel.ExistingID == p.Target.OfferID) &&
		(next.Channel.Gallery == nil || len(*next.Channel.Gallery) > 0 && !next.PreserveChannelGallery && slices.Equal(*next.Channel.Gallery, next.Images)) &&
		(next.Channel.GalleryBase == nil || next.Channel.GalleryBase.ProductID == p.Target.ProductID && next.Channel.GalleryBase.OfferID == p.Target.OfferID)
}

func ozonPlanComparison(m Marketplace, site string, s Progress) *OzonComparison {
	c := m.Ozon
	if c.PublicationPaused || c.StaleLinkID != "" || c.Article != nil && strings.TrimSpace(*c.Article) != s.IDs.OfferID ||
		c.ExistingID != "" && c.ExistingID != "id:"+s.IDs.ProductID && c.ExistingID != s.IDs.OfferID {
		return nil
	}
	if s.TaskID > 0 {
		description := site
		if c.Description != nil {
			description = *c.Description
		} else if m.ContentFromMarketplace && strings.TrimSpace(m.Description) != "" {
			description = m.Description
		}
		if strings.TrimSpace(description) == "" {
			return nil
		}
		return &OzonComparison{Description: description}
	}
	article := Values(c.Attributes["9024"])
	if c.Name == nil || strings.TrimSpace(*c.Name) == "" || len(article) != 1 || article[0].DictionaryID != 0 || article[0].Value != s.IDs.OfferID {
		return nil
	}
	return &OzonComparison{Name: strings.TrimSpace(*c.Name), Article: article[0].Value}
}

func readOzonComparison(ctx context.Context, tx pgx.Tx, variant int64, mode string, r Request, s Progress) (*OzonComparison, error) {
	if s.Ambiguous || s.ReapplyPayload || r.Price != nil || r.PackagingOnly || r.ProcurementMeasurements {
		return nil, nil
	}
	var raw, pending []byte
	var ids RemoteIDs
	var q Request
	var fingerprint string
	err := tx.QueryRow(ctx, `SELECT item->'marketplace',v.product_id,l.remote_id,l.offer_id,l.sku,l.barcode,
 COALESCE(v.content_overrides->>'name',p.name,''),COALESCE(v.content_overrides->>'description',p.description,''),
 COALESCE((SELECT jsonb_object_agg(d.code,a.value) FROM variant_attribute_values a JOIN attribute_definitions d ON d.id=a.attribute_id WHERE a.variant_id=v.id),'{}'::jsonb),
 COALESCE(shipping_package_dimension(v.id,'package_length_cm'),0),COALESCE(shipping_package_dimension(v.id,'package_width_cm'),0),
 COALESCE(shipping_package_dimension(v.id,'package_height_cm'),0),COALESCE(variant_numeric_attribute(v.id,'package_weight_grams'),0),
 j.pending_payload,COALESCE(j.pending_fingerprint,'')
 FROM catalog_editor_publications j JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
 JOIN product_variants v ON v.id=j.variant_id JOIN products p ON p.id=v.product_id
 JOIN catalog_editor_plans plan ON plan.product_id=p.id
 CROSS JOIN LATERAL jsonb_array_elements(plan.config->'variants') item
 WHERE j.variant_id=$1 AND j.channel='ozon' AND j.execution_mode=$2 AND v.archived_at IS NULL
 AND (item->>'variantId')::bigint=$1 AND j.progress->>'stage'=$3 FOR UPDATE OF j FOR SHARE OF l,plan`,
		variant, mode, OzonPlanRead).Scan(&raw, &q.ProductID, &ids.ProductID, &ids.OfferID, &ids.SKU, &ids.Barcode,
		&q.Name, &q.Description, &q.SiteAttributes, &q.Packaging.Length, &q.Packaging.Width, &q.Packaging.Height, &q.Packaging.Weight, &pending, &fingerprint)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &q.Marketplace) != nil || r.ProductID != 0 && r.ProductID != q.ProductID || r.VariantID != 0 && r.VariantID != variant {
		return nil, nil
	}
	s.IDs = ids
	plan := ozonPlanComparison(q.Marketplace, q.Description, s)
	if plan == nil {
		return nil, nil
	}
	q.Action, q.ExistingID, q.VariantID, q.Barcode = "update", ids.OfferID, variant, ids.Barcode
	q.Channel = q.Marketplace.Ozon
	if q.Channel.Article == nil {
		values := Values(q.Channel.Attributes["9024"])
		if len(values) != 1 || values[0].Value != ids.OfferID {
			return nil, nil
		}
		q.Channel.Article = &ids.OfferID
	}
	if q.Channel.Gallery != nil {
		q.Images = *q.Channel.Gallery
	}
	plan.Target, plan.Expected, plan.revision = ids, q, fingerprint
	if !plan.Valid() {
		return nil, nil
	}
	if pending != nil {
		var next Request
		if fingerprint == "" || json.Unmarshal(pending, &next) != nil || !plan.acceptsPending(next) {
			return nil, nil
		}
		plan.Pending = &next
	}
	return plan, nil
}

// Do not refresh links or promote pending writes. A pending content revision
// may become the confirmed snapshot only when both comparisons succeeded and
// the exact same plan, lease, binding and pending revision are still current.
func finishOzonPlanRead(ctx context.Context, tx pgx.Tx, variant int64, mode string, attempts int, r Request, s Progress, result Result) error {
	current, err := readOzonComparison(ctx, tx, variant, mode, r, s)
	if err != nil {
		return err
	}
	if current == nil || s.CurrentOzonPlan == nil || !reflect.DeepEqual(current, s.CurrentOzonPlan) {
		result.Status, result.Message = "needs_attention", "План Ozon или привязка изменились. Проверьте текущие настройки карточки."
	}
	consume := result.Status == "synced" && current != nil && current.Pending != nil
	ids := s.IDs
	if result.Status == "synced" {
		ids = current.Target
		if observed := result.Progress.IDs; observed.ProductID == ids.ProductID && observed.OfferID == ids.OfferID && observed.SKU == ids.SKU && observed.Barcode == ids.Barcode {
			ids = observed
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status=$4,message=$5,lease_until=NULL,updated_at=now(),
    progress=CASE WHEN $4='synced' THEN jsonb_set(progress,'{ids}',$8::jsonb) ELSE progress END,
    payload=CASE WHEN $7 THEN pending_payload ELSE payload END,fingerprint=CASE WHEN $7 THEN pending_fingerprint ELSE fingerprint END,
    pending_payload=CASE WHEN $7 THEN NULL ELSE pending_payload END,pending_fingerprint=CASE WHEN $7 THEN NULL ELSE pending_fingerprint END
 WHERE variant_id=$1 AND channel='ozon' AND execution_mode=$2 AND attempts=$3 AND status='processing' AND progress->>'stage'=$6`,
		variant, mode, attempts+1, result.Status, result.Message, OzonPlanRead, consume, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
