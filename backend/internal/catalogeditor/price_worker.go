package catalogeditor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PricePublicationStep shares adapters and mode gates with card publication,
// but owns immutable, approved commands. It never creates/upserts card links.
func PricePublicationStep(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string) error {
	err := pricePublicationStep(ctx, pool, publisher, mode)
	if err == errNoPublication {
		return nil
	}
	return err
}

func pricePublicationStep(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string) error {
	if publisher == nil || mode != "live" && mode != "mock" {
		return errNoPublication
	}
	var id, product, variant int64
	err := pool.QueryRow(ctx, `SELECT job.id,v.product_id,job.variant_id FROM catalog_editor_price_publications job JOIN product_variants v ON v.id=job.variant_id WHERE EXISTS(SELECT 1 FROM products p WHERE p.id=v.product_id AND p.status<>'archived') AND v.archived_at IS NULL AND execution_mode=$1 AND approved_at IS NOT NULL AND ((status='queued' AND next_attempt_at<=NOW()) OR(status='processing' AND lease_until<NOW())) ORDER BY next_attempt_at,job.id LIMIT 1`, mode).Scan(&id, &product, &variant)
	if err == pgx.ErrNoRows {
		return errNoPublication
	}
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var locked int64
	if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", product).Scan(&locked); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, "SELECT id FROM product_variants WHERE id=$1 FOR UPDATE", variant).Scan(&locked); err != nil {
		return err
	}
	var channel, status, target, origin, token, fingerprint, currentHash string
	var raw, state []byte
	var attempts int
	err = tx.QueryRow(ctx, `SELECT channel,status,target_id,price_origin,payload,progress,attempts,fingerprint,encode(sha256(convert_to(payload::text,'UTF8')),'hex') FROM catalog_editor_price_publications WHERE id=$1 AND execution_mode=$2 AND approved_at IS NOT NULL AND ((status='queued' AND next_attempt_at<=NOW()) OR(status='processing' AND lease_until<NOW())) FOR UPDATE SKIP LOCKED`, id, mode).Scan(&channel, &status, &target, &origin, &raw, &state, &attempts, &fingerprint, &currentHash)
	if err == pgx.ErrNoRows {
		return errNoPublication
	}
	if err != nil {
		return err
	}
	var req Request
	var progress Progress
	if err = json.Unmarshal(raw, &req); err != nil {
		return err
	}
	if err = json.Unmarshal(state, &progress); err != nil {
		return err
	}
	if fingerprint != currentHash || req.VariantID != variant || req.Action != "price" || req.Price == nil || req.Price.TargetID != target {
		return fmt.Errorf("invalid frozen price command %d", id)
	}
	if status == "processing" && (progress.Stage == "price-send" || progress.Stage == "price-native-send") {
		progress.Stage = "price-verify"
		progress.Ambiguous = true
	}
	beforeWrite := progress.Stage == "" || progress.Stage == "price-send" || progress.Stage == "price-native-send"

	if beforeWrite {
		busy, err := PriceCommandBusy(ctx, tx, req, channel, mode, origin)
		if err != nil {
			return err
		}
		// During a WB replacement the old link is expected until the content
		// worker has bound the confirmed nmID. No price may be sent before then.
		if !busy || req.Price.WBPreviousLinkID == "" {
			reason, err := PriceSnapshotCurrent(ctx, tx, req, channel, mode, origin)
			if err != nil {
				return err
			}
			if reason != "" {
				if _, err = tx.Exec(ctx, "UPDATE catalog_editor_price_publications SET status='superseded',message=$2,lease_until=NULL,claim_token='',updated_at=NOW() WHERE id=$1", id, reason); err != nil {
					return err
				}
				return tx.Commit(ctx)
			}
		}
		if busy {
			if _, err = tx.Exec(ctx, "UPDATE catalog_editor_price_publications SET next_attempt_at=NOW()+INTERVAL '10 seconds' WHERE id=$1", id); err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
	}
	state, err = json.Marshal(progress)
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `UPDATE catalog_editor_price_publications SET status='processing',progress=$2,lease_until=NOW()+INTERVAL '3 minutes',claim_token=gen_random_uuid()::text,attempts=attempts+1,updated_at=NOW() WHERE id=$1 RETURNING claim_token`, id, state).Scan(&token)
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	result, callErr := publisher.Advance(callCtx, channel, req, progress)
	if callErr != nil {
		if result.Progress.Stage != "" {
			progress = result.Progress
		}
		result.Progress = progress
		result.Message = callErr.Error()
		if progress.Stage == "price-send" || progress.Stage == "price-native-send" {
			result.Progress.Stage = "price-verify"
			result.Progress.Ambiguous = true
			result.Status = "queued"
		} else if progress.Stage == "price-verify" || progress.Ambiguous {
			result.Status = "queued"
		} else {
			result.Status = "failed"
		}
	}
	if result.Status == "" {
		return fmt.Errorf("price adapter returned no status")
	}
	if attempts >= 250 && result.Status == "queued" {
		result.Status = "needs_attention"
		result.Message = "Цена долго не подтверждается; повторная отправка не выполнялась"
	}
	state, err = json.Marshal(result.Progress)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `WITH finished AS (UPDATE catalog_editor_price_publications SET status=$3,message=$4,progress=$5,lease_until=NULL,claim_token='',next_attempt_at=NOW()+$6*INTERVAL '1 second',updated_at=NOW() WHERE id=$1 AND claim_token=$2 AND status='processing' RETURNING *)
 UPDATE catalog_editor_publications card SET status='queued',next_attempt_at=now(),attempts=0,updated_at=now()
 FROM finished p WHERE p.channel='saby' AND p.status='synced' AND card.channel=p.channel AND card.variant_id=p.variant_id
 AND card.execution_mode=p.execution_mode AND card.status='needs_attention' AND card.progress->>'stage'='kit-price-readback'
 AND card.progress#>>'{ids,offerId}'=p.target_id AND card.progress#>>'{ids,productId}'=p.payload->>'sabyId'`, id, token, result.Status, result.Message, state, max(5*time.Second, result.RetryAfter).Seconds())
	return err
}

func runDuePriceSteps(ctx context.Context, pool *pgxpool.Pool, p Publisher, mode string, logger *slog.Logger, limit int) {
	for range limit {
		if ctx.Err() != nil {
			return
		}
		if err := pricePublicationStep(ctx, pool, p, mode); err != nil {
			if err != errNoPublication && ctx.Err() == nil {
				logger.Error("catalog editor price publication", "error", err)
			}
			return
		}
	}
}
