package admin

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The product, editable configuration and immutable publisher requests share a
// transaction. RunPublisher can only claim a request once the site save commits.
func (r *PostgresRepository) enqueueEditorSaveSync(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, plan *EditorPlan) ([]string, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return nil, ErrForbidden
	}
	if plan == nil {
		result, err := r.syncExistingEditorPlanTx(ctx, tx, actor, productID, true)
		return result.Warnings, err
	}
	if !Can(actor.Role, PermissionProductsManage) {
		return nil, ErrForbidden
	}
	return nil, r.saveEditorPlanTx(ctx, tx, actor, productID, *plan, true, true)
}
