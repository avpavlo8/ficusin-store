package admin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

type seasonCheck func(context.Context, string, string, ce.Packaging) (bool, error)

// Use the same slot across replicas and continue rotating across deploys.
// Only the read can be duplicated. Enqueue uses a conditional upsert.
func (r *PostgresRepository) RunSeasonReconciliation(ctx context.Context, log *slog.Logger, check seasonCheck) {
	if r.editorPublicationMode != "live" {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case tick := <-ticker.C:
			task, cancel := context.WithTimeout(ctx, 50*time.Second)
			err := r.reconcileSeasonSlot(task, tick.Unix()/60, check)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Warn("season packaging reconciliation", "error", err)
			}
		}
	}
}

func (r *PostgresRepository) reconcileSeasonSlot(ctx context.Context, slot int64, check seasonCheck) error {
	var id int64
	err := r.pool.QueryRow(ctx, `WITH linked AS MATERIALIZED (
 SELECT v.id FROM product_variants v JOIN products p ON p.id=v.product_id
 WHERE v.archived_at IS NULL AND v.is_active=1 AND p.status<>'archived' AND (
 EXISTS(SELECT FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.execution_mode=$1 AND l.channel IN ('ozon','wb'))
 OR EXISTS(SELECT FROM product_external_ids x WHERE x.variant_id=v.id AND x.status='active' AND x.provider IN ('wb','wildberries','ozon'))))
 SELECT id FROM linked ORDER BY id LIMIT 1 OFFSET ($2::bigint % (SELECT greatest(count(*),1) FROM linked))`, r.editorPublicationMode, slot).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var problems []error
	for _, ch := range []string{"wb", "ozon"} {
		if err := r.reconcileSeasonCard(ctx, id, ch, check); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// Read without holding locks during seller API calls. Revalidate under lock
// afterwards and leave pending edits, failures and disputed receipts intact.
func (r *PostgresRepository) reconcileSeasonCard(ctx context.Context, id int64, ch string, check seasonCheck) error {
	var before ce.Request
	for pass := range 2 {
		tx, err := r.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		req := ce.Request{VariantID: id, Action: "update", PackagingOnly: true}
		pack := &req.Packaging
		query := `SELECT v.product_id,s.value,
 COALESCE(shipping_package_dimension(v.id,'package_length_cm'),0),
 COALESCE(shipping_package_dimension(v.id,'package_width_cm'),0),
 COALESCE(shipping_package_dimension(v.id,'package_height_cm'),0),
 COALESCE(variant_numeric_attribute(v.id,'package_weight_grams'),0)
 FROM product_variants v JOIN products p ON p.id=v.product_id
 JOIN settings s ON s.key='cdek.packaging_season'
 WHERE v.id=$1 AND v.archived_at IS NULL AND v.is_active=1 AND p.status<>'archived'
 AND NOT EXISTS(SELECT FROM catalog_editor_publications pub WHERE pub.variant_id=v.id AND pub.channel=$2
 AND (pub.execution_mode<>$3 OR pub.status NOT IN ('synced','created','linked') OR pub.pending_payload IS NOT NULL OR pub.updated_at>now()-interval '1 hour'))
 AND NOT EXISTS(SELECT FROM catalog_editor_plans plan,jsonb_array_elements(plan.config->'variants') item
 WHERE plan.product_id=p.id AND item->>'variantId'=v.id::text AND item->($2::text)->>'publicationPaused'='true')`
		if pass == 1 {
			query += " FOR UPDATE OF p,v"
		}
		err = tx.QueryRow(ctx, query, id, ch, r.editorPublicationMode).Scan(&req.ProductID, &pack.Season, &pack.Length, &pack.Width, &pack.Height, &pack.Weight)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if pack.Length <= 0 || pack.Width <= 0 || pack.Height <= 0 || pack.Weight <= 0 {
			return nil
		}
		links, err := editorLinkedChannels(ctx, tx, id, r.editorPublicationMode)
		if err != nil {
			return err
		}
		req.ExistingID = links[ch]
		if req.ExistingID == "" || req.ExistingID == "!ambiguous" {
			return nil
		}
		if pass == 0 {
			if err = tx.Commit(ctx); err != nil {
				return err
			}
			matches, err := check(ctx, ch, req.ExistingID, *pack)
			if err != nil || matches {
				return err
			}
			before = req
			continue
		}
		if req.ProductID != before.ProductID || req.Packaging != before.Packaging || req.ExistingID != before.ExistingID {
			return nil
		}
		raw, err := json.Marshal(req)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_publications AS pub(variant_id,channel,execution_mode,fingerprint,payload,status,message)
 VALUES($1,$2,$3,$4,$5,'prepared','Сверка выявила отличие габаритов или веса упаковки')
 ON CONFLICT(variant_id,channel) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,payload=EXCLUDED.payload,
 status='prepared',message=EXCLUDED.message,progress='{}',attempts=0,next_attempt_at=now(),lease_until=NULL,updated_at=now()
 WHERE pub.execution_mode=$3 AND pub.status IN ('synced','created','linked') AND pub.pending_payload IS NULL AND pub.updated_at<=now()-interval '1 hour'`, id, ch, r.editorPublicationMode, editorPublicationFingerprint(ch, raw), raw)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	return nil
}
