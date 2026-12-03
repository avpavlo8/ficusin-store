package procurement

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Includes cancelled jobs with an external attempt. Their result can be unknown.
const dispatchedReceiptItemSQL = `((b.status<>'cancelled' AND i.status<>'draft')
 OR i.attempts>0 OR i.external_operation_id<>'' OR i.status='completed')`

const dispatchedSplitReceiptSQL = `EXISTS(SELECT 1 FROM procurement_action_batches b
 JOIN procurement_action_items i ON i.batch_id=b.id WHERE b.procurement_order_id=$1
 AND i.channel='saby_receipt' AND i.payload->>'receiptScope' IN ('regular','mixes') AND ` + dispatchedReceiptItemSQL + `)`

func guardSplitReceiptChanges(ctx context.Context, tx pgx.Tx, orderID int64) error {
	var dispatched bool
	if err := tx.QueryRow(ctx, `SELECT `+dispatchedSplitReceiptSQL, orderID).Scan(&dispatched); err != nil {
		return err
	}
	if dispatched {
		return &UserFacingError{Message: "По этой закупке уже подготовлено к отправке поступление СБИС. Состав и себестоимость проведённых позиций зафиксированы."}
	}
	return nil
}

// The invoice row owns purchase totals and logistics. Its receipt-only children
// own catalog identity, prices and stock movements; they never train an alias.
func updateReceivingLine(ctx context.Context, tx pgx.Tx, actor Actor, lineID, orderID int64, input OrderLineUpdate) error {
	var mode string
	var quantity int
	var excluded bool
	if err := tx.QueryRow(ctx, `SELECT receiving_mode,COALESCE(invoiced_qty,0),invoice_excluded FROM procurement_order_lines WHERE id=$1`, lineID).Scan(&mode, &quantity, &excluded); err != nil {
		return err
	}
	if excluded || quantity <= 0 {
		return &UserFacingError{Message: "Сначала сопоставьте строку с инвойсом и проверьте количество."}
	}
	previousMode := mode
	if input.ReceivingMode != nil {
		mode = *input.ReceivingMode
	}
	// A mix distribution changes receipt children only. Its invoice amounts,
	// costs and the independently prepared regular receipt are still current.
	mixOnly := previousMode == "assortment" && mode == "assortment"
	regularOnly := previousMode != "assortment" && mode != "assortment"
	var busy, mixDispatched bool
	if err := tx.QueryRow(ctx, `SELECT
 COALESCE(BOOL_OR(CASE WHEN i.channel='saby_receipt' THEN
   (NOT $3 OR COALESCE(i.payload->>'receiptScope','')<>'regular')
   AND (NOT $4 OR COALESCE(i.payload->>'receiptScope','')<>'mixes')
   AND `+dispatchedReceiptItemSQL+`
 ELSE b.status<>'cancelled' AND i.status NOT IN ('draft','skipped','not_configured') AND
  (i.procurement_order_line_id=$2 OR i.procurement_order_line_id IN
       (SELECT id FROM procurement_order_lines WHERE receiving_parent_line_id=$2)) END),FALSE),
 COALESCE(BOOL_OR(i.channel='saby_receipt' AND i.payload->>'receiptScope'='mixes' AND `+dispatchedReceiptItemSQL+`),FALSE)
 FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id WHERE b.procurement_order_id=$1`,
		orderID, lineID, mixOnly, regularOnly).Scan(&busy, &mixDispatched); err != nil {
		return err
	}
	preserveCalculation := mixOnly || mixDispatched
	if busy {
		return &UserFacingError{Message: "По этой строке уже подготовлено к отправке поступление или отправлены цены. Проверьте документ в журнале закупки."}
	}
	if !oneOf(mode, "catalog", "assortment", "customer_handoff", "awaiting_catalog") {
		return ErrInvalidInput
	}
	if input.ReceivingAllocations != nil && mode != "assortment" {
		return ErrInvalidInput
	}
	// Replacing a draft distribution is atomic: on any invalid candidate, all old
	// children and their draft actions are restored by the outer transaction.
	if _, err := tx.Exec(ctx, `UPDATE procurement_action_batches b SET status='cancelled',updated_at=CURRENT_TIMESTAMP
 WHERE b.procurement_order_id=$1 AND b.status='draft' AND NOT EXISTS (
 SELECT 1 FROM procurement_action_items i WHERE i.batch_id=b.id AND i.channel='saby_receipt' AND
 (($2 AND i.payload->>'receiptScope'='regular') OR ($3 AND i.payload->>'receiptScope'='mixes')))`, orderID, mixOnly, regularOnly && preserveCalculation); err != nil {
		return err
	}
	var distributionParent int64
	if preserveCalculation {
		distributionParent = lineID
	}
	if err := releaseInvoiceAllocations(ctx, tx, orderID, distributionParent, "receiving_distribution_changed"); err != nil {
		return err
	}
	// Preserve cancelled proposals in history even when their receipt child goes.
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET reconciliation_status='superseded',updated_at=CURRENT_TIMESTAMP WHERE receiving_parent_line_id=$1 AND reconciliation_status<>'superseded'`, lineID); err != nil {
		return err
	}
	if mode == "awaiting_catalog" {
		var aliasID int64
		var previous string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(supplier_alias_id,0),COALESCE(saby_id,'') FROM procurement_order_lines WHERE id=$1`, lineID).Scan(&aliasID, &previous); err != nil {
			return err
		}
		if aliasID > 0 {
			if _, err := tx.Exec(ctx, `UPDATE procurement_supplier_aliases a SET matched_saby_id=NULL,canonical_variant_id=NULL,match_status='new_product',confidence=0,updated_at=CURRENT_TIMESTAMP
 FROM procurement_order_lines p JOIN procurement_orders o ON o.id=p.procurement_order_id
 WHERE p.id=$2 AND a.supplier_id=o.supplier_id AND (a.id=$1 OR
 (a.raw_name=p.raw_name AND a.supplier_article=p.supplier_article
  AND a.pot_diameter_cm IS NOT DISTINCT FROM p.pot_diameter_cm AND a.height_cm IS NOT DISTINCT FROM p.height_cm
  AND a.matched_saby_id=NULLIF($3,'')))`, aliasID, lineID, previous); err != nil {
				return err
			}
			if err := audit(ctx, tx, actor, "procurement.alias.detach", "procurement_supplier_alias", aliasID, map[string]any{"previousSabyId": previous, "reason": "awaiting_catalog", "orderLineId": lineID}); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET saby_id=NULL,canonical_variant_id=NULL,baseline_site_price_minor=NULL WHERE id=$1`, lineID); err != nil {
			return err
		}
	}
	if !mixOnly {
		if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET receiving_mode=$2,
  match_status=CASE WHEN $2<>'catalog' THEN 'deferred' WHEN canonical_variant_id IS NOT NULL OR saby_id IS NOT NULL THEN 'confirmed' ELSE 'unmatched' END,
  comparison_accepted=CASE WHEN $2<>'catalog' AND reconciliation_status='added' THEN TRUE ELSE comparison_accepted END,
  customer_handed_over=FALSE,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, lineID, mode); err != nil {
			return err
		}
	}
	if input.ReceivingAllocations != nil {
		parts := *input.ReceivingAllocations
		sum := 0
		seen := map[string]bool{}
		for _, part := range parts {
			if part.SabyID == "" || part.Quantity <= 0 || part.Quantity > quantity || seen[part.SabyID] {
				return ErrInvalidInput
			}
			sum += part.Quantity
			seen[part.SabyID] = true
		}
		if len(parts) > 0 && sum != quantity {
			return &UserFacingError{Message: fmt.Sprintf("Распределено %d из %d шт. Сумма должна точно совпадать с инвойсом.", sum, quantity)}
		}
		for _, part := range parts {
			// Keep a stable row for an existing card; cancelled action previews continue
			// to refer to their original immutable payload and remain in history.
			tag, err := tx.Exec(ctx, `INSERT INTO procurement_order_lines(procurement_order_id,receiving_parent_line_id,
    saby_id,canonical_variant_id,raw_name,ordered_qty,invoiced_qty,unit_price,expected_unit_price,line_total,
    load_unit,pot_diameter_cm,height_cm,match_status,reconciliation_status,comparison_accepted)
    SELECT p.procurement_order_id,p.id,n.saby_id,
      (SELECT variant_id FROM canonical_product_directory WHERE active AND saby_id=n.saby_id ORDER BY variant_id LIMIT 1),
      n.name,0,$3::INTEGER,p.unit_price,p.expected_unit_price,p.unit_price*$3::INTEGER,p.load_unit,p.pot_diameter_cm,p.height_cm,
      'confirmed','matched',TRUE
    FROM procurement_order_lines p JOIN saby_nomenclature n ON n.saby_id=$2 AND n.missing_since IS NULL
    WHERE p.id=$1
    ON CONFLICT(receiving_parent_line_id,saby_id) WHERE receiving_parent_line_id IS NOT NULL
    DO UPDATE SET invoiced_qty=EXCLUDED.invoiced_qty,unit_price=EXCLUDED.unit_price,
      expected_unit_price=EXCLUDED.expected_unit_price,line_total=EXCLUDED.line_total,
      load_unit=EXCLUDED.load_unit,pot_diameter_cm=EXCLUDED.pot_diameter_cm,height_cm=EXCLUDED.height_cm,
      reconciliation_status='matched',updated_at=CURRENT_TIMESTAMP`, lineID, part.SabyID, part.Quantity)
			if err != nil {
				return fmt.Errorf("save receiving allocation: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return &UserFacingError{Message: "Одна из выбранных карточек больше не доступна в СБИС. Обновите поиск."}
			}
		}
	}
	if preserveCalculation {
		if err := syncReceivingChildCosts(ctx, tx, orderID, lineID); err != nil {
			return err
		}
		var settings PricingSettings
		if err := tx.QueryRow(ctx, `SELECT COALESCE(calculation_settings,'{}'::jsonb) FROM procurement_orders WHERE id=$1`, orderID).Scan(&settings); err != nil {
			return err
		}
		if err := saveUnifiedOrderQuotes(ctx, tx, settings, orderID); err != nil {
			return err
		}
		return rebalanceReceivingAllocations(ctx, tx, orderID, lineID)
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_order_lines SET purchase_unit_rub=NULL,additional_purchase_unit_rub=NULL,
 trolley_delivery_unit_rub=NULL,ryazan_delivery_unit_rub=NULL,unit_cost_rub=NULL,proposed_retail_rub=NULL,
 proposed_marketplace_rub=NULL,proposed_marketplace_strike_rub=NULL,channel_quotes='{}'::JSONB WHERE id=$1`, lineID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement_orders SET status='review',calculated_at=NULL,calculation_settings=NULL,calculation_version=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, orderID); err != nil {
		return err
	}
	if err := rebalanceInvoiceAllocations(ctx, tx, orderID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE procurement_documents d SET parse_status=CASE WHEN arithmetic_status<>'ok' OR EXISTS(
  SELECT 1 FROM procurement_order_lines l WHERE l.procurement_document_id=d.id AND NOT l.invoice_excluded
   AND l.reconciliation_status<>'superseded' AND l.match_status IN('unmatched','suggested','new_product')) THEN 'review' ELSE 'parsed' END,
  updated_at=CURRENT_TIMESTAMP WHERE procurement_order_id=$1 AND superseded_at IS NULL`, orderID)
	return err
}

func syncReceivingChildCosts(ctx context.Context, tx pgx.Tx, orderID, parentID int64) error {
	_, err := tx.Exec(ctx, `UPDATE procurement_order_lines c SET purchase_unit_rub=p.purchase_unit_rub,
  trolley_delivery_unit_rub=p.trolley_delivery_unit_rub,ryazan_delivery_unit_rub=p.ryazan_delivery_unit_rub,
  additional_purchase_unit_rub=p.additional_purchase_unit_rub,unit_cost_rub=p.unit_cost_rub,pot_diameter_cm=p.pot_diameter_cm,height_cm=p.height_cm,load_unit=p.load_unit,proposed_retail_rub=p.proposed_retail_rub,
  channel_quotes=p.channel_quotes,channel_costs=p.channel_costs,channel_prices=p.channel_prices,retail_override_rub=p.retail_override_rub,proposed_marketplace_rub=p.proposed_marketplace_rub,proposed_marketplace_strike_rub=p.proposed_marketplace_strike_rub,
  baseline_site_price_minor=(SELECT base_price_minor FROM product_variants WHERE id=c.canonical_variant_id),updated_at=CURRENT_TIMESTAMP
  FROM procurement_order_lines p WHERE c.receiving_parent_line_id=p.id AND p.procurement_order_id=$1
  AND ($2::bigint=0 OR p.id=$2) AND p.receiving_mode='assortment' AND c.reconciliation_status<>'superseded'`, orderID, parentID)
	return err
}

func checkReceivingComplete(ctx context.Context, tx pgx.Tx, orderID int64, scope string) error {
	var awaiting, pendingMix bool
	if err := tx.QueryRow(ctx, `SELECT
  COALESCE(BOOL_OR(p.receiving_mode='awaiting_catalog'), false),
  COALESCE(BOOL_OR(p.receiving_mode='assortment' AND COALESCE((SELECT SUM(c.invoiced_qty) FROM procurement_order_lines c
      WHERE c.receiving_parent_line_id=p.id AND c.reconciliation_status<>'superseded'),0)<>COALESCE(p.invoiced_qty,p.ordered_qty)), false)
  FROM procurement_order_lines p WHERE p.procurement_order_id=$1
  AND p.receiving_parent_line_id IS NULL AND NOT p.invoice_excluded AND p.reconciliation_status<>'superseded'`, orderID).Scan(&awaiting, &pendingMix); err != nil {
		return err
	}
	if scope != "mixes" && awaiting {
		return &UserFacingError{Message: "Выберите карточки для оставшихся позиций закупки."}
	}
	if scope != "regular" && pendingMix {
		return &UserFacingError{Message: "Распределите все растения из миксов по карточкам."}
	}
	return nil
}

func receiptCardGaps(ctx context.Context, db pricingReader, orderID int64) (regular, mixes int, err error) {
	err = db.QueryRow(ctx, `SELECT COUNT(*) FILTER(WHERE l.receiving_parent_line_id IS NULL),
    COUNT(*) FILTER(WHERE l.receiving_parent_line_id IS NOT NULL)
 FROM procurement_order_lines l
 LEFT JOIN canonical_product_directory d ON d.variant_id=l.canonical_variant_id
 LEFT JOIN saby_nomenclature n ON n.saby_id=COALESCE(NULLIF(d.saby_id,''),l.saby_id) AND n.missing_since IS NULL
 WHERE l.procurement_order_id=$1 AND l.match_status='confirmed' AND NOT l.invoice_excluded
 AND l.receiving_mode='catalog' AND l.reconciliation_status<>'superseded'
 AND COALESCE(l.invoiced_qty,l.ordered_qty)>0 AND n.saby_id IS NULL`, orderID).Scan(&regular, &mixes)
	return
}

func canCompleteReceipt(ctx context.Context, db pricingReader, orderID int64) (bool, error) {
	var ready bool
	err := db.QueryRow(ctx, `SELECT (`+completedReceiptStagesSQL+`)
 OR (EXISTS(SELECT 1 FROM procurement_order_lines l WHERE l.procurement_order_id=orders.id
      AND l.receiving_mode='customer_handoff' AND l.match_status<>'ignored' AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded')
   AND NOT EXISTS(SELECT 1 FROM procurement_order_lines l WHERE l.procurement_order_id=orders.id
      AND l.receiving_parent_line_id IS NULL AND l.receiving_mode<>'customer_handoff' AND l.match_status<>'ignored'
      AND NOT l.invoice_excluded AND l.reconciliation_status<>'superseded'))
 FROM procurement_orders orders WHERE orders.id=$1`, orderID).Scan(&ready)
	return ready, err
}

// A manually selected card identifies the original plan key as well as its
// invoice alias. Assortment and handoff decisions never enter this path.
func confirmOriginalPlanAliases(ctx context.Context, tx pgx.Tx, actorID, aliasID int64, sabyID string, canonical, selectedLineID, previousVariant int64, editable []int64) error {
	rows, err := tx.Query(ctx, `SELECT DISTINCT a.id FROM procurement_order_lines p
  JOIN procurement_orders o ON o.id=p.procurement_order_id
  JOIN procurement_supplier_aliases a ON a.supplier_id=o.supplier_id
  AND ((a.raw_name=p.raw_name AND a.supplier_article=p.supplier_article
  AND a.pot_diameter_cm IS NOT DISTINCT FROM p.pot_diameter_cm AND a.height_cm IS NOT DISTINCT FROM p.height_cm)
   OR EXISTS(SELECT 1 FROM jsonb_array_elements(p.invoice_components) part WHERE (part->>'aliasId')::bigint=a.id))
  WHERE p.supplier_alias_id=$1 AND p.ordered_qty>0 AND p.receiving_mode='catalog'
  AND p.reconciliation_status IN('matched','changed') AND o.id=ANY($5)
  AND a.id<>$1 AND (a.match_status IN('unmatched','suggested','new_product')
   OR (p.id=$2 AND a.canonical_variant_id=$3 AND $3<>$4 AND a.match_status='confirmed'
    AND EXISTS(SELECT 1 FROM jsonb_array_elements(p.invoice_components) part WHERE (part->>'aliasId')::bigint=a.id)))
 ORDER BY a.id`, aliasID, selectedLineID, previousVariant, canonical, editable)
	if err != nil {
		return err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := remapProcurementAlias(ctx, tx, actorID, id, sabyID, canonical); err != nil {
			return err
		}
	}
	return nil
}
