package admin

import (
	"context"
	"fmt"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

// A retry on the archived binding acknowledges the hold locally. Keep both
// receipts and pending edits, and never steal a live worker's lease.
func pauseArchivedSaby(ctx context.Context, tx pgx.Tx, actor Actor, product, variant int64) error {
	if !ce.SabyArchivePaused("saby", variant) {
		return ErrInvalidInput
	}
	tag, err := tx.Exec(ctx, `UPDATE catalog_editor_publications
 SET status='cancelled',message=$2,lease_until=NULL,updated_at=now()
 WHERE variant_id=$1 AND channel='saby' AND execution_mode='live'
 AND status IN ('failed','needs_attention','cancelled','queued','prepared')
 AND progress#>>'{ids,productId}'=$3 AND progress#>>'{ids,offerId}'=$4
 AND lower(progress#>>'{ids,uuid}')=$5`, variant, ce.SabyArchiveMessage, ce.SabyArchiveID, ce.SabyArchiveNumber, ce.SabyArchiveUUID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: %s Проверьте связь с архивной карточкой.", ErrInvalidInput, ce.SabyArchiveMessage)
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications
 SET status='superseded',message=$2,lease_until=NULL,claim_token='',updated_at=now()
 WHERE variant_id=$1 AND channel='saby' AND target_id=$3 AND execution_mode IN ('live','disabled')
 AND status IN ('failed','needs_attention','draft','queued')
 AND COALESCE(NULLIF(payload->>'sabyId',''),$4)=$4`, variant, ce.SabyArchiveMessage, ce.SabyArchiveNumber, ce.SabyArchiveID)
	if err != nil {
		return err
	}
	return insertAudit(ctx, tx, actor, "catalog.editor.saby.archive_pause", "product", fmt.Sprint(product), nil, map[string]any{"variantId": variant, "sabyId": ce.SabyArchiveID, "code": ce.SabyArchiveNumber})
}
