package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

var ErrMediaOrderChanged = errors.New("gallery media set changed")

type MediaOrder struct {
	MediaIDs  []int64 `json:"mediaIds"`
	PrimaryID *int64  `json:"primaryId,omitempty"`
}

func (r *PostgresRepository) SetMediaOrder(ctx context.Context, actor Actor, id int64, variant bool, order MediaOrder) error {
	if !Can(actor.Role, PermissionProductsEdit) {
		return ErrForbidden
	}
	if id <= 0 || len(order.MediaIDs) > 500 || (order.PrimaryID != nil && !slices.Contains(order.MediaIDs, *order.PrimaryID)) {
		return ErrInvalidInput
	}
	seen := make(map[int64]bool, len(order.MediaIDs))
	for _, mediaID := range order.MediaIDs {
		if mediaID <= 0 || seen[mediaID] {
			return ErrInvalidInput
		}
		seen[mediaID] = true
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	product := id
	var variantID *int64
	kind := "product"
	if variant {
		if err = tx.QueryRow(ctx, "SELECT product_id FROM product_variants WHERE id=$1 FOR UPDATE", id).Scan(&product); err != nil {
			return err
		}
		variantID, kind = &id, "variant"
	} else if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", id).Scan(&product); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM product_media WHERE product_id=$1 AND variant_id IS NOT DISTINCT FROM $2::bigint ORDER BY id FOR UPDATE`, product, variantID)
	if err != nil {
		return err
	}
	current, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	if len(current) != len(seen) || slices.ContainsFunc(current, func(id int64) bool { return !seen[id] }) {
		return ErrMediaOrderChanged
	}
	if _, err = tx.Exec(ctx, `UPDATE product_media media
		SET sort_order=ordered.position-1, is_primary=CASE WHEN ordered.id=$2 THEN 1 ELSE 0 END
		FROM unnest($1::bigint[]) WITH ORDINALITY AS ordered(id,position) WHERE media.id=ordered.id`, order.MediaIDs, order.PrimaryID); err != nil {
		return err
	}
	if err = insertAudit(ctx, tx, actor, kind+".media.order", kind, fmt.Sprint(id), nil, order); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
