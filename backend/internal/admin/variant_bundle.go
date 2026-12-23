package admin

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"

	"github.com/jackc/pgx/v5"
)

type BundlePart struct {
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
}

type VariantBundle struct {
	Discount float64      `json:"discount"`
	Parts    []BundlePart `json:"parts"`
	Cost     *float64     `json:"cost,omitempty"`
}

func saveVariantBundle(ctx context.Context, tx pgx.Tx, product, variant int64, bundle *VariantBundle) error {
	var lockedID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM product_variants WHERE id=$1 AND product_id=$2 AND archived_at IS NULL FOR UPDATE`, variant, product).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidInput
		}
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM variant_bundle_parts WHERE bundle_id=$1`, variant); err != nil {
		return err
	}
	if bundle == nil {
		_, err := tx.Exec(ctx, `UPDATE product_variants SET bundle_discount=NULL WHERE id=$1`, variant)
		return err
	}
	if len(bundle.Parts) == 0 || bundle.Discount < 0 || bundle.Discount > 100 {
		return fmt.Errorf("%w: проверьте состав и скидку комплекта", ErrInvalidInput)
	}
	var used bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM variant_bundle_parts WHERE component_id=$1)`, variant).Scan(&used); err != nil {
		return err
	}
	if used {
		return fmt.Errorf("%w: товар уже входит в другой комплект", ErrInvalidInput)
	}
	seen := map[string]bool{}
	for _, p := range bundle.Parts {
		if p.Quantity <= 0 || seen[p.SKU] {
			return fmt.Errorf("%w: проверьте количество и повторяющиеся артикулы", ErrInvalidInput)
		}
		seen[p.SKU] = true
		res, err := tx.Exec(ctx, `INSERT INTO variant_bundle_parts(bundle_id,component_id,quantity)
    SELECT $1,id,$3 FROM product_variants WHERE sku=$2 AND id<>$1 AND bundle_discount IS NULL AND archived_at IS NULL AND is_active<>0 FOR UPDATE`, variant, p.SKU, p.Quantity)
		if err != nil {
			return err
		}
		if res.RowsAffected() != 1 {
			return fmt.Errorf("%w: артикул %s недоступен как составляющая комплекта", ErrInvalidInput, p.SKU)
		}
	}
	// A virtual kit may not have a balance of its own yet. Supply the row
	// used by order_sale_inventory without inventing stock or freshness.
	if _, err := tx.Exec(ctx, `INSERT INTO inventory(warehouse_id,variant_id,available_qty,reserved_qty,synced_at)
 SELECT id,$1,0,0,TIMESTAMPTZ '1970-01-01' FROM warehouses WHERE saby_id='saby-ryazan-main' AND is_active=1
 ON CONFLICT(warehouse_id,variant_id) DO NOTHING`, variant); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE product_variants SET bundle_discount=$2,base_price_minor=base_price_minor WHERE id=$1`, variant, bundle.Discount)
	return err
}

type BundleOption struct {
	SKU        string   `json:"sku"`
	Name       string   `json:"name"`
	PriceMinor int64    `json:"priceMinor"`
	Cost       *float64 `json:"cost"`
}

func (r *PostgresRepository) BundleOptions(ctx context.Context) ([]BundleOption, error) {
	rows, err := r.pool.Query(ctx, `SELECT v.sku,p.name || ' · ' || v.label,v.base_price_minor,v.current_unit_cost_rub
 FROM product_variants v JOIN products p ON p.id=v.product_id WHERE v.archived_at IS NULL AND v.is_active<>0
 AND v.bundle_discount IS NULL AND p.status<>'archived' ORDER BY p.name,v.label,v.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[BundleOption])
}

// snapshotSabyBundle resolves all parts in the editor transaction. Missing or
// conflicting links cannot turn a kit into a regular item in the outbound job.
func snapshotSabyBundle(ctx context.Context, tx pgx.Tx, variant int64, mode string) ([]catalogeditor.SabyBundlePart, error) {
	rows, err := tx.Query(ctx, `SELECT v.sku,p.quantity,ARRAY(
 SELECT DISTINCT ref FROM (
  SELECT v.saby_id AS ref
  UNION ALL SELECT l.remote_id FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel='saby' AND l.execution_mode=$2
  UNION ALL SELECT e.external_id FROM product_external_ids e WHERE e.variant_id=v.id AND e.provider='saby' AND e.id_type='id' AND e.status='active'
 ) candidates WHERE ref ~ '^[1-9][0-9]*$'
 ) FROM variant_bundle_parts p JOIN product_variants v ON v.id=p.component_id
 WHERE p.bundle_id=$1 ORDER BY p.component_id`, variant, mode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var parts []catalogeditor.SabyBundlePart
	seen := map[int64]bool{}
	for rows.Next() {
		var sku string
		var refs []string
		var part catalogeditor.SabyBundlePart
		if err := rows.Scan(&sku, &part.Quantity, &refs); err != nil {
			return nil, err
		}
		if len(refs) != 1 {
			return nil, fmt.Errorf("%w: проверьте связь артикула %s с карточкой СБИС", ErrInvalidInput, sku)
		}
		id, err := strconv.ParseInt(refs[0], 10, 64)
		if err != nil || seen[id] {
			return nil, fmt.Errorf("%w: артикул %s имеет неоднозначную связь со СБИС", ErrInvalidInput, sku)
		}
		seen[id] = true
		part.NomenclatureID = id
		parts = append(parts, part)
	}
	return parts, rows.Err()
}
