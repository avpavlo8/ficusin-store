package admin

import (
	"context"
	"github.com/jackc/pgx/v5"
	"slices"
)

// A saved editor draft can contain old archived rows. Their values must not
// affect the current card, its photos or marketplace configuration.
func workingEditorCommit(ctx context.Context, tx pgx.Tx, productID int64, cmd EditorCommit) (EditorCommit, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM product_variants WHERE product_id=$1 AND archived_at IS NOT NULL", productID)
	if err != nil {
		return cmd, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return cmd, err
	}
	archived := make(map[int64]bool, len(ids))
	for _, id := range ids {
		archived[id] = true
	}
	cmd.Product.Variants = slices.DeleteFunc(slices.Clone(cmd.Product.Variants), func(v VariantEdit) bool { return archived[v.ID] })
	cmd.Remove = slices.DeleteFunc(slices.Clone(cmd.Remove), func(id int64) bool { return archived[id] })
	cmd.Galleries = slices.DeleteFunc(slices.Clone(cmd.Galleries), func(g EditorGallery) bool { return archived[g.VariantID] })
	if cmd.Config != nil {
		plan := *cmd.Config
		plan.Variants = slices.DeleteFunc(slices.Clone(plan.Variants), func(v EditorVariantPlan) bool { return archived[v.VariantID] })
		cmd.Config = &plan
	}
	return cmd, nil
}
