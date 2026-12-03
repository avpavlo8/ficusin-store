package procurement

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Called with the order locked. Once an operator or worker has dispatched a
// document, all later requests for its scope reopen it, including readback
// failures. Older documents without a scope may already contain both stages.
func preparedReceipt(ctx context.Context, tx pgx.Tx, orderID int64, scope string) (int64, error) {
	var batchID int64
	var batchStatus, itemScope string
	err := tx.QueryRow(ctx, `SELECT b.id,b.status,COALESCE(i.payload->>'receiptScope','')
		FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id
		WHERE b.procurement_order_id=$1 AND i.channel='saby_receipt'
		AND (i.payload->>'receiptScope'=$2 OR NOT (i.payload ? 'receiptScope'))
		AND (b.status<>'cancelled' OR i.attempts>0 OR i.external_operation_id<>'')
		ORDER BY (b.status<>'cancelled' AND b.status<>'draft') DESC,
			(i.attempts>0 OR i.external_operation_id<>'') DESC,b.id DESC LIMIT 1`, orderID, scope).Scan(&batchID, &batchStatus, &itemScope)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if batchStatus == "cancelled" {
		return 0, &UserFacingError{Message: "Поступление уже отправлялось в СБИС. Откройте сохранённый документ в журнале закупки и проверьте его проведение."}
	}
	if batchStatus != "draft" {
		return batchID, nil
	}
	if itemScope == scope {
		current, err := receiptRecheckStillCurrent(ctx, tx, batchID)
		if current || err != nil {
			return batchID, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE procurement_action_batches SET status='cancelled',updated_at=now() WHERE id=$1`, batchID)
	return 0, err
}

// All receiving parents that enter stock need a verified document. Legacy
// unscoped documents covered the entire order. Client orders do not enter stock.
const completedReceiptStagesSQL = `EXISTS (
	WITH verified AS (
		SELECT COALESCE(i.payload->>'receiptScope','') scope
		FROM procurement_action_batches b JOIN procurement_action_items i ON i.batch_id=b.id
		WHERE b.procurement_order_id=orders.id AND b.kind IN ('receipt','mix_receipt') AND b.status='completed'
			AND i.channel='saby_receipt' AND i.status='completed' AND i.receipt_verified_at IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM procurement_action_items remaining WHERE remaining.batch_id=b.id
				AND remaining.channel='saby_receipt' AND (remaining.status<>'completed' OR remaining.receipt_verified_at IS NULL))
	)
	SELECT 1 FROM verified WHERE NOT EXISTS (
		SELECT 1 FROM procurement_order_lines p WHERE p.procurement_order_id=orders.id
			AND p.receiving_parent_line_id IS NULL AND NOT p.invoice_excluded AND p.reconciliation_status<>'superseded'
			AND COALESCE(p.invoiced_qty,p.ordered_qty)>0 AND p.match_status<>'ignored' AND p.receiving_mode<>'customer_handoff'
			AND (p.receiving_mode='awaiting_catalog'
				OR (p.receiving_mode='assortment' AND COALESCE((SELECT SUM(c.invoiced_qty) FROM procurement_order_lines c
					WHERE c.receiving_parent_line_id=p.id AND c.reconciliation_status<>'superseded'),0)<>COALESCE(p.invoiced_qty,p.ordered_qty))
				OR NOT EXISTS (SELECT 1 FROM verified v WHERE v.scope='' OR v.scope=
					CASE WHEN p.receiving_mode='assortment' THEN 'mixes' ELSE 'regular' END))
	)
)`
