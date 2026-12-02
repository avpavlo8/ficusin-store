package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

type editorPhotoCleaner interface {
	Delete(context.Context, string) error
}

// Only never-published files may be removed. A marketplace can still be
// fetching a previously published URL after the photo disappears from the site.
func (r *PostgresRepository) CleanEditorUploads(ctx context.Context, logger *slog.Logger, storage editorPhotoCleaner) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		for range 32 {
			task, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := r.cleanEditorUpload(task, storage)
			cancel()
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("clean editor photo", "error", err)
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (r *PostgresRepository) cleanEditorUpload(ctx context.Context, storage editorPhotoCleaner) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, actor int64
	var token string
	var published bool
	err = tx.QueryRow(ctx, `SELECT product_id,actor_id,token,published FROM catalog_editor_uploads WHERE created_at<NOW()-INTERVAL '30 days' ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &actor, &token, &published)
	if err != nil {
		return err
	}
	if !published {
		prefix := fmt.Sprintf("products/%d/%s", id, token)
		for _, suffix := range []string{"-card.jpg", "-large.jpg"} {
			if err = storage.Delete(ctx, prefix+suffix); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM catalog_editor_uploads WHERE product_id=$1 AND actor_id=$2 AND token=$3`, id, actor, token); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
