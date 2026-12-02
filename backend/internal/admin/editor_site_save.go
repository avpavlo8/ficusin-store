package admin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
)

type EditorSiteSaveInput struct {
	SaveID     string  `json:"saveId"`
	BaseSaveID *string `json:"baseSaveId,omitempty"`
	Action     string  `json:"action"`
}

var (
	ErrEditorSiteSaveChanged = errors.New("product was saved by another editor")
	ErrEditorSiteSaveBusy    = errors.New("product is being saved by another editor")
)

const latestEditorSiteSave = `SELECT save_id,COALESCE(site_saved_at,queued_at) AS saved_at
	FROM catalog_editor_sync_jobs
	WHERE product_id=$1 AND NOT packaging_only AND (site_saved_at IS NOT NULL OR queued_at IS NOT NULL)
	ORDER BY saved_at DESC,id DESC LIMIT 1`

func (r *PostgresRepository) EditorSiteSave(ctx context.Context, actor Actor, productID int64, input EditorSiteSaveInput) error {
	if !Can(actor.Role, PermissionProductsEdit) {
		return ErrForbidden
	}
	var saveID pgtype.UUID
	if err := saveID.Scan(input.SaveID); err != nil || !saveID.Valid || saveID.Bytes == [16]byte{} {
		return ErrInvalidInput
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var lockedID int64
	if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 AND status<>'archived' FOR UPDATE", productID).Scan(&lockedID); err != nil {
		return err
	}
	switch input.Action {
	case "begin":
		if input.BaseSaveID == nil {
			return ErrInvalidInput
		}
		var current string
		if err = tx.QueryRow(ctx, "SELECT COALESCE((SELECT save_id::text FROM ("+latestEditorSiteSave+") saved),'')", productID).Scan(&current); err != nil {
			return err
		}
		if current != *input.BaseSaveID {
			return ErrEditorSiteSaveChanged
		}
		var busy bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_sync_jobs
			WHERE product_id=$1 AND site_save_started_at>NOW()-INTERVAL '10 minutes' AND save_id<>$2)`, productID, saveID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrEditorSiteSaveBusy
		}
		tag, err := tx.Exec(ctx, `INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role,
			site_save_started_at,site_save_base_id,gallery_before,gallery_captured_at)
			SELECT $1,$2,$3,$4,NOW(),$5,snapshot.gallery_before,snapshot.gallery_captured_at
			FROM (VALUES (1)) seed LEFT JOIN (
				SELECT gallery_before,gallery_captured_at FROM catalog_editor_sync_jobs
				WHERE product_id=$1 AND queued_at IS NULL AND NOT prepared AND gallery_before IS NOT NULL
				AND (site_save_base_id=$5 OR (site_saved_at IS NOT NULL AND save_id::text=$5))
				ORDER BY gallery_captured_at,id LIMIT 1
			) snapshot ON TRUE
			ON CONFLICT(save_id) DO UPDATE SET site_save_started_at=NOW()
			WHERE catalog_editor_sync_jobs.product_id=$1 AND catalog_editor_sync_jobs.actor_id=$3
			AND catalog_editor_sync_jobs.site_saved_at IS NULL AND catalog_editor_sync_jobs.queued_at IS NULL`,
			productID, saveID, actor.CustomerID, actor.Role, *input.BaseSaveID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrEditorSaveIDReused
		}
	case "finish":
		tag, err := tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET site_saved_at=COALESCE(site_saved_at,clock_timestamp())
			WHERE product_id=$1 AND save_id=$2 AND actor_id=$3 AND site_save_started_at>NOW()-INTERVAL '10 minutes'`, productID, saveID, actor.CustomerID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrEditorSiteSaveChanged
		}
	case "release":
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET site_save_started_at=NULL
			WHERE product_id=$1 AND save_id=$2 AND actor_id=$3`, productID, saveID, actor.CustomerID); err != nil {
			return err
		}
	default:
		return ErrInvalidInput
	}
	return tx.Commit(ctx)
}
