package catalogeditor

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
)

const OzonPlanRead = "ozon-current-plan-read"

// OzonComparison is transient and cannot be used as an import payload.
type OzonComparison struct{ Name, Article, Description string }

func CanReadOzonPlan(r Request, s Progress) bool {
	h := s.UpdateRequest
	return r.Action == "update" && r.ProductID > 0 && r.VariantID > 0 && r.ExistingID == s.IDs.OfferID &&
		s.IDs.ProductID != "" && s.IDs.OfferID != "" && s.IDs.SKU != "" && s.IDs.Barcode != "" &&
		!s.ReapplyPayload && !s.Ambiguous && r.Price == nil && !r.PackagingOnly && !r.ProcurementMeasurements &&
		h != nil && h.ProductID == r.ProductID && h.VariantID == r.VariantID && h.Action == "updating" && h.ExistingID == s.IDs.OfferID &&
		h.SellerArticle("ozon") == s.IDs.OfferID && h.Barcode == s.IDs.Barcode && h.Price == nil && !h.PackagingOnly && !h.ProcurementMeasurements &&
		(s.TaskID > 0 || h.Channel.Gallery == nil && s.PhotoCount == nil && len(s.PhotoWrite) == 0)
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
	if !CanReadOzonPlan(r, s) || variant != r.VariantID {
		return nil, nil
	}
	var raw []byte
	var site string
	err := tx.QueryRow(ctx, `SELECT item->'marketplace',COALESCE(v.content_overrides->>'description',p.description,'')
 FROM catalog_editor_publications j JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
 JOIN product_variants v ON v.id=j.variant_id JOIN products p ON p.id=v.product_id
 JOIN catalog_editor_plans plan ON plan.product_id=p.id
 CROSS JOIN LATERAL jsonb_array_elements(plan.config->'variants') item
 WHERE j.variant_id=$1 AND j.channel='ozon' AND j.execution_mode=$2 AND v.product_id=$3 AND v.archived_at IS NULL
 AND (item->>'variantId')::bigint=$1 AND j.pending_payload IS NULL AND j.progress->>'stage'=$4
 AND l.remote_id=$5 AND l.offer_id=$6 AND l.sku=$7 AND l.barcode=$8 FOR UPDATE OF j`,
		variant, mode, r.ProductID, OzonPlanRead, s.IDs.ProductID, s.IDs.OfferID, s.IDs.SKU, s.IDs.Barcode).Scan(&raw, &site)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var market Marketplace
	if json.Unmarshal(raw, &market) != nil {
		return nil, nil
	}
	return ozonPlanComparison(market, site, s), nil
}

// Do not refresh links, promote a pending write or change the saved request.
// The publication lease and selected values must still match at completion.
func finishOzonPlanRead(ctx context.Context, tx pgx.Tx, variant int64, mode string, attempts int, r Request, s Progress, result Result) error {
	current, err := readOzonComparison(ctx, tx, variant, mode, r, s)
	if err != nil {
		return err
	}
	if current == nil || s.CurrentOzonPlan == nil || *current != *s.CurrentOzonPlan {
		result.Status, result.Message = "needs_attention", "План Ozon или привязка изменились. Проверьте текущие настройки карточки."
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status=$4,message=$5,lease_until=NULL,updated_at=now()
 WHERE variant_id=$1 AND channel='ozon' AND execution_mode=$2 AND attempts=$3 AND status='processing' AND progress->>'stage'=$6`,
		variant, mode, attempts+1, result.Status, result.Message, OzonPlanRead); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
