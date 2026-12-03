package procurement

import (
	"context"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
)

type ReceiptSize struct {
	LineID         int64    `json:"lineId"`
	DocumentID     int64    `json:"documentId"`
	VariantID      int64    `json:"variantId"`
	Pot            float64  `json:"potDiameterCm"`
	Height         float64  `json:"heightCm"`
	PreviousPot    *float64 `json:"previousPotDiameterCm"`
	PreviousHeight *float64 `json:"previousHeightCm"`
}
type ReceiptSizeUpdate struct {
	Items []ReceiptSize `json:"items"`
}

func (s *Service) SaveReceiptSizes(ctx context.Context, actor Actor, orderID int64, input ReceiptSizeUpdate) (OrderDetail, error) {
	if orderID <= 0 || len(input.Items) == 0 {
		return OrderDetail{}, ErrInvalidInput
	}
	seen := map[int64]bool{}
	for _, i := range input.Items {
		if i.LineID <= 0 || i.DocumentID <= 0 || i.VariantID <= 0 || !finiteNonnegative(i.Pot) || !finiteNonnegative(i.Height) || i.Pot == 0 || i.Height == 0 || seen[i.LineID] {
			return OrderDetail{}, ErrInvalidInput
		}
		seen[i.LineID] = true
	}
	return s.store.SaveReceiptSizes(ctx, actor, orderID, input)
}

func (s *PostgresStore) SaveReceiptSizes(ctx context.Context, actor Actor, orderID int64, input ReceiptSizeUpdate) (OrderDetail, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return OrderDetail{}, err
	}
	defer tx.Rollback(ctx)
	channels, err := applyReceiptSizes(ctx, tx, actor, orderID, input)
	if err != nil {
		return OrderDetail{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OrderDetail{}, err
	}
	detail, err := s.OrderDetail(ctx, orderID)
	detail.ReceiptSizeChannels = channels
	return detail, err
}

func applyReceiptSizes(ctx context.Context, tx pgx.Tx, actor Actor, orderID int64, input ReceiptSizeUpdate) ([]string, error) {
	var err error
	var status string
	if err = tx.QueryRow(ctx, `SELECT status FROM procurement_orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if status == "cancelled" {
		return nil, ErrInvalidInput
	}
	if err = lockProcurementCatalogueProducts(ctx, tx, orderID); err != nil {
		return nil, err
	}
	// Keep variant lock ordering stable across simultaneous deliveries.
	sort.Slice(input.Items, func(i, j int) bool { return input.Items[i].VariantID < input.Items[j].VariantID })
	sizes := make([]checkedProcurementMeasurements, 0, len(input.Items))
	for _, i := range input.Items {
		var m checkedProcurementMeasurements
		var fresh bool
		err = tx.QueryRow(ctx, `SELECT v.product_id,v.id,p.name,v.label,
            variant_numeric_attribute(v.id,'pot_diameter_cm')::float8,variant_numeric_attribute(v.id,'height_cm')::float8,
            ((variant_numeric_attribute(v.id,'pot_diameter_cm') IS NOT DISTINCT FROM $5::numeric AND variant_numeric_attribute(v.id,'height_cm') IS NOT DISTINCT FROM $6::numeric)
             OR (variant_numeric_attribute(v.id,'pot_diameter_cm')=$7 AND variant_numeric_attribute(v.id,'height_cm')=$8)) IS TRUE
            FROM procurement_order_lines l JOIN product_variants v ON v.id=l.canonical_variant_id JOIN products p ON p.id=v.product_id
            JOIN procurement_documents d ON d.id=l.procurement_document_id AND d.superseded_at IS NULL
            WHERE l.procurement_order_id=$1 AND l.id=$2 AND v.id=$3 AND d.id=$4 AND l.invoiced_qty>0
                AND l.receiving_mode='catalog' AND l.match_status='confirmed' AND NOT l.invoice_excluded
                AND l.reconciliation_status NOT IN ('missing','superseded') AND v.archived_at IS NULL FOR UPDATE OF l,v`, orderID, i.LineID, i.VariantID, i.DocumentID, i.PreviousPot, i.PreviousHeight, i.Pot, i.Height).Scan(&m.productID, &m.variantID, &m.name, &m.label, &m.oldPot, &m.oldHeight, &fresh)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !fresh) {
			return nil, &UserFacingError{Message: "Карточка, размеры или инвойс изменились. Откройте закупку заново и проверьте значения."}
		}
		if err != nil {
			return nil, err
		}
		m.pot, m.height = i.Pot, i.Height
		if n := len(sizes); n > 0 && sizes[n-1].variantID == m.variantID {
			if sizes[n-1].pot != m.pot || sizes[n-1].height != m.height {
				return nil, &UserFacingError{Message: "Для одной карточки указаны разные размеры. Сверьте строки или выберите разные варианты растения."}
			}
		} else {
			sizes = append(sizes, m)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO procurement_receipt_sizes(order_line_id,document_id,variant_id,pot_diameter_cm,height_cm) VALUES($1,$2,$3,$4,$5)
            ON CONFLICT(order_line_id) DO UPDATE SET document_id=EXCLUDED.document_id,variant_id=EXCLUDED.variant_id,pot_diameter_cm=EXCLUDED.pot_diameter_cm,height_cm=EXCLUDED.height_cm`, i.LineID, i.DocumentID, i.VariantID, i.Pot, i.Height); err != nil {
			return nil, err
		}
	}
	_, channels, err := writeProcurementMeasurements(ctx, tx, actor, orderID, sizes, true)
	return channels, err
}
