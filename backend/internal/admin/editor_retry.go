package admin

import (
	"context"
	"encoding/json"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) RetryEditorPublication(ctx context.Context, actor Actor, productID, variantID int64, channel string) error {
	if !Can(actor.Role, PermissionProductsManage) {
		return ErrForbidden
	}
	if channel != "wb" && channel != "ozon" && channel != "saby" && channel != "flowwow" {
		return ErrInvalidInput
	}
	tx, e := r.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var id int64
	if e = tx.QueryRow(ctx, `SELECT id FROM products WHERE id=$1 FOR UPDATE`, productID).Scan(&id); e != nil {
		return ErrInvalidInput
	}
	if e = tx.QueryRow(ctx, `SELECT id FROM product_variants WHERE id=$1 AND product_id=$2 FOR UPDATE`, variantID, productID).Scan(&id); e != nil {
		return ErrInvalidInput
	}
	if e = ce.GuardContentPriceConflict(ctx, tx, variantID, r.editorPublicationMode); e != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, e)
	}
	var status, message string
	var progress ce.Progress
	var payload []byte
	if e = tx.QueryRow(ctx, `SELECT status,message,progress,payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, variantID, channel).Scan(&status, &message, &progress, &payload); e == pgx.ErrNoRows {
		return ErrInvalidInput
	} else if e != nil {
		return e
	}
	if status != "failed" && status != "needs_attention" {
		return fmt.Errorf("%w: повторная проверка доступна после ошибки", ErrInvalidInput)
	}
	if channel == "ozon" && progress.IDs.OfferID == "" && message == "для ozon допустимо максимум 15 фото" {
		// Older gallery failures discarded the receipt. Use the immutable
		// update's target, verified against the variant's current association.
		var request ce.Request
		if err := json.Unmarshal(payload, &request); err != nil {
			return err
		}
		links, err := editorLinkedChannels(ctx, tx, variantID, r.editorPublicationMode)
		if err != nil {
			return err
		}
		if request.Action != "update" || request.ExistingID == "" || request.ExistingID != links[channel] {
			return fmt.Errorf("%w: проверьте связь с карточкой Ozon перед повторной отправкой", ErrInvalidInput)
		}
	}
	if e = resumeEditorPublication(ctx, tx, variantID, channel, status, progress, payload); e != nil {
		return e
	}
	if e = insertAudit(ctx, tx, actor, "catalog.editor.publication.retry", "product", fmt.Sprint(productID), nil, map[string]any{"variantId": variantID, "channel": channel}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Caller holds the publication row lock. Preserve native receipts and unknown
// write boundaries, including a newer payload waiting behind this operation.
func resumeEditorPublication(ctx context.Context, tx pgx.Tx, variantID int64, channel, status string, progress ce.Progress, payload []byte) error {
	if channel == "saby" && status == "needs_attention" && progress.Stage == "send-save" {
		// This step can write to the saved card. A retry must still own that
		// destination, even when a newer edit is already waiting behind it.
		var linked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM catalog_editor_publications pub
			JOIN catalog_editor_remote_links l USING (variant_id, channel, execution_mode)
			JOIN product_variants v ON v.id=pub.variant_id
			WHERE pub.variant_id=$1 AND pub.channel='saby'
			  AND l.remote_id=$2 AND l.offer_id=$3 AND l.offer_id<>''
			  AND (NULLIF(v.saby_id,'') IS NULL OR v.saby_id=l.remote_id)
		)`, variantID, progress.IDs.ProductID, progress.IDs.OfferID).Scan(&linked); err != nil {
			return err
		}
		if !linked {
			return fmt.Errorf("%w: проверьте связь с карточкой СБИС перед повторной отправкой", ErrInvalidInput)
		}
	}
	if progress.CreateAttempted && progress.IDs.ProductID == "" && progress.TaskID == 0 && (progress.Stage == "" || progress.Stage == "check" || progress.Stage == "create") {
		progress.Stage = "reconcile"
	}
	if channel == "ozon" && status == "failed" && progress.TaskID > 0 && !progress.Ambiguous {
		var request ce.Request
		if err := json.Unmarshal(payload, &request); err != nil {
			return err
		}
		switch {
		case progress.Stage == "ozon-poll":
			// A historical failed poll may mean the status read failed. Confirm
			// the result before submitting the same import to Ozon again.
			progress.Stage = "ozon-check-rejected"
		case progress.Stage == "ozon-rejected" && request.Action == "update" && request.ExistingID != "":
			progress.Stage = ""
			progress.UpdateRequest = nil
			progress.TaskID = 0
		default:
			if retry, ok := ce.OzonCreationRetry(request, request, progress); ok {
				progress = retry
			}
		}
	}
	if (channel == "wb" || channel == "ozon") && progress.Stage == "gallery-update-unknown" {
		progress.Stage = "verify-gallery-on-save"
	}
	progress.Checks = 0
	raw, _ := json.Marshal(progress)
	if _, e := tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='queued',progress=$3,attempts=0,next_attempt_at=NOW(),lease_until=NULL,message='Запрошена повторная проверка',updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variantID, channel, raw); e != nil {
		return e
	}
	return nil
}
