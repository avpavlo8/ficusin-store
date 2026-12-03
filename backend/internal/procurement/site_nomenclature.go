package procurement

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (store *PostgresStore) SearchSiteNomenclature(ctx context.Context, query string) ([]NomenclatureCandidate, error) {
	rows, err := store.pool.Query(ctx, `SELECT d.variant_id, COALESCE(n.saby_id,''),
 d.display_sku, '', CONCAT_WS(' · ',d.name,NULLIF(d.label,'')),
 COALESCE(n.balance,0),v.base_price_minor::DOUBLE PRECISION/100
 FROM canonical_product_directory d JOIN product_variants v ON v.id=d.variant_id
 LEFT JOIN saby_nomenclature n ON n.saby_id=d.saby_id AND n.missing_since IS NULL
 WHERE d.active AND d.product_status<>'archived' AND
  (CONCAT_WS(' ',d.name,d.label) ILIKE '%'||$1||'%' OR d.display_sku ILIKE '%'||$1||'%')
 ORDER BY (LOWER(d.display_sku)=LOWER($1)) DESC, (d.product_status='published') DESC, d.name,d.variant_id LIMIT 30`, query)
	if err != nil {
		return nil, fmt.Errorf("search procurement site catalogue: %w", err)
	}
	defer rows.Close()
	items := make([]NomenclatureCandidate, 0, 30)
	for rows.Next() {
		var item NomenclatureCandidate
		if err := rows.Scan(&item.VariantID, &item.SabyID, &item.Code, &item.Article, &item.Name, &item.Balance, &item.Price); err != nil {
			return nil, fmt.Errorf("scan procurement site catalogue: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func linkProcurementSiteLine(ctx context.Context, tx pgx.Tx, actor Actor, lineID, variantID int64) error {
	aliasID, err := invoiceSiteAlias(ctx, tx, lineID)
	if err != nil {
		return err
	}
	_, err = resolveAliasTx(ctx, tx, actor, aliasID, AliasResolution{MatchStatus: "confirmed", VariantID: variantID, OrderLineID: lineID})
	return err
}

// i is the source invoice row and p the destination plan row.
const movableInvoiceDataSQL = `NOT EXISTS (SELECT 1 FROM procurement_action_items a JOIN procurement_action_batches b ON b.id=a.batch_id
     WHERE a.procurement_order_line_id IN (i.id,p.id) AND b.status NOT IN ('cancelled','draft'))
   AND i.channel_costs='{}' AND i.channel_prices='{}' AND i.retail_override_rub IS NULL
   AND NOT EXISTS (SELECT 1 FROM procurement_invoice_size_corrections WHERE order_line_id=i.id)
   AND NOT EXISTS (SELECT 1 FROM procurement_delivery_estimates WHERE order_line_id=i.id)
   AND NOT EXISTS (SELECT 1 FROM procurement_receipt_sizes WHERE order_line_id=i.id)`

// A buyer selecting an exact site SKU can identify a missing plan even when
// the PDF uses trolley numbers and the plan uses shelf types.
func pairSelectedSiteVariant(ctx context.Context, tx pgx.Tx, actorID, orderID, invoiceID int64) error {
	var planID int64
	err := tx.QueryRow(ctx, `SELECT min(p.id) FROM procurement_order_lines i
 JOIN procurement_order_lines p ON p.procurement_order_id=i.procurement_order_id
   AND p.canonical_variant_id=i.canonical_variant_id AND p.match_status='confirmed'
   AND p.reconciliation_status='missing' AND NOT p.invoice_excluded AND p.receiving_mode='catalog'
   AND p.ordered_qty=i.invoiced_qty AND p.expected_unit_price=i.unit_price
 WHERE i.procurement_order_id=$1 AND i.id=$2 AND i.reconciliation_status='added'
   AND i.receiving_mode='catalog' AND NOT i.invoice_excluded
   AND i.procurement_document_id IS NOT NULL AND i.source_line IS NOT NULL
   AND `+movableInvoiceDataSQL+`
   AND NOT EXISTS (SELECT 1 FROM procurement_order_lines other
     WHERE other.procurement_order_id=i.procurement_order_id AND other.id<>i.id
       AND other.reconciliation_status='added' AND NOT other.invoice_excluded
       AND other.receiving_mode='catalog' AND other.canonical_variant_id=i.canonical_variant_id
       AND other.invoiced_qty=i.invoiced_qty AND other.unit_price=i.unit_price)
 HAVING count(*)=1`, orderID, invoiceID).Scan(&planID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find missing plan for selected site variant: %w", err)
	}
	// The selected card has the current accounting link; older plan rows can
	// predate that link. The manual pairing operation learns both supplier names.
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET saby_id=(SELECT saby_id
 FROM procurement_order_lines WHERE id=$2) WHERE id=$1`, planID, invoiceID); err != nil {
		return err
	}
	return pairInvoiceLineWithPlan(ctx, tx, actorID, orderID, planID, invoiceID)
}

func invoiceSiteAlias(ctx context.Context, tx pgx.Tx, lineID int64) (int64, error) {
	var aliasID, supplierID int64
	var line ParsedLine
	var seenAt *time.Time
	err := tx.QueryRow(ctx, `SELECT COALESCE(l.supplier_alias_id,0),o.supplier_id,
  COALESCE(NULLIF(l.invoice_raw_name,''),l.raw_name),
  COALESCE(NULLIF(l.invoice_supplier_article,''),l.supplier_article,''),
  l.pot_diameter_cm::float8,l.height_cm::float8,o.document_date
FROM procurement_order_lines l JOIN procurement_orders o ON o.id=l.procurement_order_id
WHERE l.id=$1 AND NOT l.invoice_excluded AND l.reconciliation_status NOT IN ('missing','superseded')
  AND l.invoiced_qty>0 AND l.receiving_mode IN ('catalog','awaiting_catalog')
  AND l.receiving_parent_line_id IS NULL AND o.status IN ('review','invoice_received','ready_to_receive') FOR UPDATE OF o`, lineID).Scan(
		&aliasID, &supplierID, &line.RawName, &line.SupplierArticle, &line.PotDiameterCM, &line.HeightCM, &seenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("read procurement line for site card: %w", err)
	}
	if aliasID == 0 {
		aliasID, _, _, err = upsertAlias(ctx, tx, supplierID, line, seenAt)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET supplier_alias_id=$2 WHERE id=$1`, lineID, aliasID); err != nil {
			return 0, fmt.Errorf("attach supplier alias to procurement line: %w", err)
		}
	}
	return aliasID, nil
}

// BindNewInvoiceCard reserves the supplier alias before scheduling the Saby card.
// A second employee creating from the same invoice or alias cannot overwrite the first choice.
func BindNewInvoiceCard(ctx context.Context, tx pgx.Tx, actor Actor, lineID, variantID int64, prepareSaby func(existingCode string) error) error {
	aliasID, err := invoiceSiteAlias(ctx, tx, lineID)
	if err != nil {
		return err
	}
	var linked bool
	var sabyID, code string
	err = tx.QueryRow(ctx, `SELECT l.canonical_variant_id IS NOT NULL OR a.canonical_variant_id IS NOT NULL,
		COALESCE(l.saby_id,a.matched_saby_id,''), COALESCE(n.code,'')
		FROM procurement_supplier_aliases a JOIN procurement_order_lines l ON l.supplier_alias_id=a.id
		LEFT JOIN saby_nomenclature n ON n.saby_id=COALESCE(l.saby_id,a.matched_saby_id) AND n.missing_since IS NULL
		WHERE a.id=$1 AND l.id=$2 FOR UPDATE OF a,l`, aliasID, lineID).Scan(&linked, &sabyID, &code)
	if err != nil {
		return err
	}
	if linked {
		return &UserFacingError{Message: "Карточка сайта уже выбрана. Обновите закупку."}
	}
	if sabyID != "" && code == "" {
		return &UserFacingError{Message: "Не найден действующий код связанного товара СБИС. Проверьте связь."}
	}
	if err := prepareSaby(code); err != nil {
		return err
	}
	_, err = resolveAliasTx(ctx, tx, actor, aliasID, AliasResolution{MatchStatus: "confirmed", VariantID: variantID, OrderLineID: lineID})
	return err
}
