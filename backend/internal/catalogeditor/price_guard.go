package catalogeditor

import (
	"context"
	"errors"

	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

// SellerFieldsDiffer checks confirmed reference prices even when the net amount matches.
func (s SellerPrice) SellerFieldsDiffer(channel string, amount, compare int64) bool {
	switch channel {
	case "wb":
		base, discount := procurement.WildberriesPriceFields(amount, compare)
		return s.WBDiscount != nil && (s.WBBaseMinor != base*100 || *s.WBDiscount != discount)
	case "ozon":
		if compare <= amount {
			compare = 0
		}
		return s.OzonOldMinor != nil && *s.OzonOldMinor != compare
	}
	return false
}

type PriceQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

var ErrPricePublicationBusy = errors.New("сначала дождитесь завершения подтверждённого изменения цены")

// PriceSnapshotCurrent validates before approval and immediately before the
// first write. After a write has started, workers reconcile its saved receipt
// even if the local price or link has since changed.
func PriceSnapshotCurrent(ctx context.Context, q PriceQuery, r Request, channel, mode, origin string) (string, error) {
	if SabyArchivePaused(channel, r.VariantID) {
		return SabyArchiveMessage, nil
	}
	if r.Price == nil || r.Price.TargetID == "" || r.Price.PriceMinor <= 0 {
		return "Нет точной цены или идентификатора канала", nil
	}
	if r.Price.Automatic {
		var enabled bool
		if err := q.QueryRow(ctx, "SELECT marketplace_price_auto_enabled($1,$2)", r.VariantID, channel).Scan(&enabled); err != nil {
			return "", err
		}
		if !enabled {
			return "Автоматическое обновление цены отключено", nil
		}
	}
	if channel == "wb" {
		var compare int64
		if r.Price.CompareAtMinor != nil {
			compare = *r.Price.CompareAtMinor
		}
		base, discount := procurement.WildberriesPriceFields(r.Price.PriceMinor, compare)
		if base <= 0 || discount < 0 || discount > 99 {
			return "Цена или скидка Wildberries не поддерживается площадкой", nil
		}
	}
	var current int64
	var sabyID, code, scope string
	var exists bool
	err := q.QueryRow(ctx, `SELECT base_price_minor,COALESCE(v.saby_id,''),COALESCE(n.code,''),marketplace_scope,v.archived_at IS NULL FROM product_variants v LEFT JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL WHERE v.id=$1 AND v.product_id=$2`, r.VariantID, r.ProductID).Scan(&current, &sabyID, &code, &scope, &exists)
	if err == pgx.ErrNoRows {
		return "Вариант удалён или перенесён", nil
	}
	if err != nil {
		return "", err
	}
	if !exists || current != r.PriceMinor {
		return "Цена сайта или состояние варианта изменились", nil
	}
	switch channel {
	case "wb", "ozon":
		if scope == "site_only" {
			return "Канал отключён для варианта", nil
		}
		var mapped bool
		err = q.QueryRow(ctx, `SELECT COALESCE(
			(SELECT $2=CASE WHEN $3='wb' THEN l.remote_id ELSE l.offer_id END FROM catalog_editor_remote_links l
			 WHERE l.variant_id=$1 AND l.channel=$3 AND l.execution_mode=$4),
			(SELECT ARRAY[$2::text]=CASE WHEN $3='wb' THEN CASE WHEN cardinality(d.wb_nm_ids)>0 THEN d.wb_nm_ids ELSE d.wb_articles END ELSE d.ozon_articles END
			 FROM canonical_product_directory d WHERE d.variant_id=$1),false)`, r.VariantID, r.Price.TargetID, channel, mode).Scan(&mapped)
		if err != nil {
			return "", err
		}
		if !mapped {
			return "Связь площадки изменилась", nil
		}
		if r.Price.Automatic {
			var shared bool
			err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM canonical_product_directory d
 LEFT JOIN catalog_editor_remote_links l ON l.variant_id=d.variant_id AND l.channel=$2 AND l.execution_mode=$3
 WHERE d.variant_id<>$1 AND d.active AND (CASE WHEN l.variant_id IS NOT NULL THEN
 $4=CASE WHEN $2='wb' THEN l.remote_id ELSE l.offer_id END
 WHEN $3='mock' THEN false
 WHEN $2='wb' THEN $4=ANY(CASE WHEN cardinality(d.wb_nm_ids)>0 THEN d.wb_nm_ids ELSE d.wb_articles END)
 ELSE $4=ANY(d.ozon_articles) END))`, r.VariantID, channel, mode, r.Price.TargetID).Scan(&shared)
			if err != nil {
				return "", err
			}
			if shared {
				return "Карточка площадки связана с несколькими размерами", nil
			}
		}
		if origin == "formula" {
			wanted, compare, available, e := PriceFormula(ctx, q, r.VariantID, channel, current)
			if e != nil {
				return "", e
			}
			if !available {
				return "Формула больше не даёт цену канала", nil
			}
			if wanted != r.Price.PriceMinor || r.Price.CompareAtMinor == nil || *r.Price.CompareAtMinor != compare {
				return "Формула, скидка или себестоимость изменилась", nil
			}
		}
	case "flowwow":
		var mapped bool
		err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_remote_links
			WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2 AND remote_id=$3 AND offer_id=$4)`,
			r.VariantID, mode, r.Price.TargetID, r.ExistingID).Scan(&mapped)
		if err != nil {
			return "", err
		}
		if !mapped {
			return "Связь карточки Flowwow изменилась", nil
		}
		if origin == "formula" {
			amount, err := FlowwowRetailPrice(ctx, q, r.Price.FlowwowShop, r.Price.FlowwowCategory, current)
			if err != nil {
				return "", err
			}
			if amount != r.Price.PriceMinor {
				return "Тариф Flowwow изменился", nil
			}
		}
	case "saby":
		if sabyID == "" || code != r.Price.TargetID || r.SabyID != "" && r.SabyID != sabyID {
			return "Связь СБИС изменилась", nil
		}
	case "avito":
		return avitoPriceCurrent(ctx, q, r.VariantID, r.Price.TargetID, r.Price.PriceMinor)
	default:
		return "Неизвестный канал", nil
	}
	return "", nil
}

func avitoPriceCurrent(ctx context.Context, q PriceQuery, variant int64, target string, minor int64) (string, error) {
	var linked, fresh bool
	var minimum *int64
	err := q.QueryRow(ctx, `WITH listed AS(SELECT v.id,v.product_id,v.saby_id,v.base_price_minor FROM avito_listing_products lp JOIN product_variants v ON v.product_id=lp.product_id WHERE lp.item_id=$1 AND v.is_active<>0 AND v.archived_at IS NULL),fresh AS(SELECT listed.id,listed.base_price_minor,GREATEST(i.available_qty-i.reserved_qty,0) qty FROM listed JOIN products p ON p.id=listed.product_id AND 'stock'=ANY(p.saby_fields) JOIN saby_nomenclature n ON n.saby_id=listed.saby_id AND n.missing_since IS NULL JOIN order_sale_inventory i ON i.variant_id=listed.id AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours' JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1) SELECT EXISTS(SELECT 1 FROM listed WHERE id=$2) AND EXISTS(SELECT 1 FROM avito_listings WHERE item_id=$1 AND LOWER(status) NOT IN('removed','blocked','rejected')),EXISTS(SELECT 1 FROM procurement_integration_sync_state WHERE channel='saby' AND resource='catalog' AND status<>'error' AND last_success_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours') AND EXISTS(SELECT 1 FROM fresh WHERE qty>0) AND (SELECT COUNT(*) FROM listed)=(SELECT COUNT(DISTINCT id) FROM fresh),(SELECT MIN(base_price_minor) FROM fresh WHERE qty>0)`, target, variant).Scan(&linked, &fresh, &minimum)
	if err != nil {
		return "", err
	}
	if !linked {
		return "Объявление больше не связано с товаром", nil
	}
	if !fresh {
		return "Нужен свежий остаток СБИС для всех размеров", nil
	}
	if minimum == nil || *minimum != minor {
		return "Минимальная доступная цена сайта изменилась", nil
	}
	return "", nil
}

// verify-main-price is a read-only handoff after all frozen card content has
// been verified. It must not block an explicitly approved repair price command;
// every other unresolved/unknown content stage continues to own the write lane.
func PriceContentBusy(ctx context.Context, q PriceQuery, variant int64, channel, mode string) (bool, error) {
	var busy bool
	err := q.QueryRow(ctx, `SELECT catalog_price_content_busy($1,$2,$3)`, variant, channel, mode).Scan(&busy)
	return busy, err
}

func GuardContentPriceConflict(ctx context.Context, q PriceQuery, variant int64, mode string) error {
	var busy bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=$1 AND execution_mode=$2 AND status IN('queued','processing','needs_attention') AND COALESCE(payload#>>'{price,afterContent}','false')<>'true')`, variant, mode).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrPricePublicationBusy
	}
	return nil
}

// PriceFormula is shared by editor saves and final pre-write guards so an
// automatic price cannot silently become a manually approved stale value.
func PriceFormula(ctx context.Context, q PriceQuery, variant int64, channel string, site int64) (int64, int64, bool, error) {
	return procurement.EditorRetailMarketplacePrice(ctx, q, variant, channel, site)
}

var ErrFlowwowFirstPriceUnavailable = errors.New("для выбранной подкатегории не настроена цена Flowwow")

// FlowwowFirstPrice freezes the first seller price in a new publication. The
// editor and the publication worker use the same seller pricing policy.
func FlowwowFirstPrice(ctx context.Context, q PriceQuery, shop string, category, retail int64) (int64, error) {
	amount, err := FlowwowRetailPrice(ctx, q, shop, category, retail)
	if err != nil {
		return 0, err
	}
	if amount == 0 {
		return 0, ErrFlowwowFirstPriceUnavailable
	}
	return amount, nil
}

// FlowwowRetailPrice applies the configured seller markup or commission formula,
// rounding up once to a whole ruble. Both input and result are in kopecks.
func FlowwowRetailPrice(ctx context.Context, q PriceQuery, shop string, category, retail int64) (int64, error) {
	var amount int64
	err := q.QueryRow(ctx, `
		SELECT (100 * ceil(CASE WHEN retail_markup_percent IS NOT NULL
			THEN $3::numeric * (100 + retail_markup_percent) / 10000
			ELSE ($3::numeric/100)*100000000/(100000000-(fixed_bps+variable_bps)*(10000+vat_bps))
		END))::bigint
		FROM (
			SELECT retail_markup_percent, fixed_bps, variable_bps, vat_bps, 1 AS priority
			  FROM flowwow_item_tariffs WHERE shop_id=$1 AND category_id=$2
			UNION ALL
			SELECT t.retail_markup_percent, NULL, NULL, NULL, 2
			  FROM flowwow_retail_markup_categories c
			  JOIN flowwow_item_tariffs t ON t.shop_id=c.shop_id AND t.category_id=c.markup_category_id
			 WHERE c.shop_id=$1 AND c.category_id=$2 AND t.retail_markup_percent IS NOT NULL
		) AS pricing ORDER BY priority LIMIT 1`, shop, category, retail).Scan(&amount)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	return amount, err
}

// PriceCommandBusy keeps all normal content interlocks. A stopped dimensions-only
// readback cannot change a WB seller price. Allow only an owner-approved offer
// raising that price on the same verified nmID. The card remains needs_attention.
// The worker still validates the current formula and reads WB before writing.
func PriceCommandBusy(ctx context.Context, q PriceQuery, r Request, channel, mode, origin string) (bool, error) {
	busy, err := PriceContentBusy(ctx, q, r.VariantID, channel, mode)
	if err != nil || !busy || !independentWBIncrease(r.Price, channel, origin) {
		return busy, err
	}
	var stopped bool
	err = q.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM catalog_editor_publications pub
 JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
 JOIN plant_price_offers o USING(variant_id,channel)
 WHERE pub.variant_id=$1 AND pub.channel='wb' AND pub.execution_mode=$2
 AND pub.status='needs_attention' AND pub.pending_payload IS NULL
 AND pub.payload @> '{"action":"update","packagingOnly":true}'
 AND NOT (pub.payload ?| array['price','wbInitialPrice','procurementMeasurements'])
 AND pub.progress->>'stage'='packaging-readback'
 AND (pub.progress->>'checks')::int >= 10
 AND l.remote_id=$3 AND l.remote_id=pub.payload->>'existingId'
 AND l.remote_id=pub.progress#>>'{ids,productId}'
 AND l.offer_id<>'' AND l.offer_id=pub.progress#>>'{ids,offerId}'
 AND o.target=l.remote_id AND o.offer_minor=$4 AND o.retail_minor=$5
 AND o.actor_id>0 AND o.stock_units IS NULL AND o.created_at>pub.updated_at
 )`, r.VariantID, mode, r.Price.TargetID, r.Price.PriceMinor, r.PriceMinor).Scan(&stopped)
	return !stopped, err
}

func independentWBIncrease(p *PriceRequest, channel, origin string) bool {
	return channel == "wb" && origin == "formula" && p != nil && p.Automatic && !p.SellerProtection &&
		p.WBPreviousLinkID == "" && p.TargetID != "" && p.PreviousMinor != nil && *p.PreviousMinor > 0 &&
		p.PriceMinor > *p.PreviousMinor && p.CompareAtMinor != nil && *p.CompareAtMinor == 0
}
