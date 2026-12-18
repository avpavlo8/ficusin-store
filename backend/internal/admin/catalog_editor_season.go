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

func (r *PostgresRepository) prepareSeasonPackaging(ctx context.Context, tx pgx.Tx, productID int64) ([]editorSyncPublication, []EditorSyncIssue, error) {
	refs := []editorSyncPublication{}
	var issues []EditorSyncIssue
	if r.editorPublicationMode != "live" && r.editorPublicationMode != "mock" {
		return refs, issues, nil
	}

	var status string
	err := tx.QueryRow(ctx, "SELECT status FROM products WHERE id=$1 FOR UPDATE", productID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || status == "archived" {
		return refs, issues, nil
	}
	if err != nil {
		return nil, nil, err
	}
	type variantPackage struct {
		id    int64
		label string
		pack  ce.Packaging
	}
	rows, err := tx.Query(ctx, `
		SELECT v.id,v.label,COALESCE((SELECT value FROM settings WHERE key='cdek.packaging_season'),'summer'),
			COALESCE(shipping_package_dimension(v.id,'package_length_cm'),0),
			COALESCE(shipping_package_dimension(v.id,'package_width_cm'),0),
			COALESCE(shipping_package_dimension(v.id,'package_height_cm'),0),
			COALESCE(variant_numeric_attribute(v.id,'package_weight_grams'),0)
		FROM product_variants v WHERE v.product_id=$1 AND v.archived_at IS NULL ORDER BY v.id FOR UPDATE`, productID)
	if err != nil {
		return nil, nil, err
	}
	variants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (variantPackage, error) {
		var v variantPackage
		err := row.Scan(&v.id, &v.label, &v.pack.Season, &v.pack.Length, &v.pack.Width, &v.pack.Height, &v.pack.Weight)
		return v, err
	})
	if err != nil {
		return nil, nil, err
	}
	lookup := editorLinkedChannels
	if r.editorPublicationMode == "mock" {
		lookup = editorRemoteLinks
	}
	for _, v := range variants {
		links, err := lookup(ctx, tx, v.id, r.editorPublicationMode)
		if err != nil {
			return nil, nil, err
		}
		for _, channel := range []string{"wb", "ozon", "flowwow"} {
			link := links[channel]
			if link == "" {
				continue
			}
			issue := EditorSyncIssue{Channel: channel, VariantID: v.id, Variant: v.label}
			switch {
			case link == "!ambiguous":
				issue.Message = "Габариты упаковки не обновлены: найдено несколько связей"
			case v.pack.Length <= 0 || v.pack.Width <= 0 || v.pack.Height <= 0 || v.pack.Weight <= 0:
				issue.Message = "Габариты упаковки не обновлены: заполните длину, ширину, высоту и вес выбранной упаковки"
			}
			if issue.Message != "" {
				issues = append(issues, issue)
				continue
			}
			ref, err := r.queueSeasonPackaging(ctx, tx, productID, v.id, channel, link, v.pack)
			if err != nil {
				return nil, nil, err
			}
			refs = append(refs, ref)
		}
	}
	return refs, issues, nil
}

func (r *PostgresRepository) queueSeasonPackaging(ctx context.Context, tx pgx.Tx, productID, variantID int64, channel, existingID string, pack ce.Packaging) (editorSyncPublication, error) {
	mode := r.editorPublicationMode
	req := ce.Request{VariantID: variantID, ProductID: productID, Action: "update", ExistingID: existingID, Packaging: pack, PackagingOnly: true}
	raw, err := json.Marshal(req)
	if err != nil {
		return editorSyncPublication{}, err
	}
	var previous struct {
		mode, status string
		pending      []byte
	}
	err = tx.QueryRow(ctx, `SELECT execution_mode,status,pending_payload FROM catalog_editor_publications
		WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, variantID, channel).Scan(&previous.mode, &previous.status, &previous.pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return editorSyncPublication{}, err
	}
	keepCurrent := previous.mode == mode && (previous.status == "queued" || previous.status == "processing" || previous.status == "prepared" || previous.status == "needs_attention")
	if keepCurrent && previous.pending != nil {
		// Preserve any newer card save that is already waiting behind a vendor write.
		var pending map[string]json.RawMessage
		if err = json.Unmarshal(previous.pending, &pending); err != nil {
			return editorSyncPublication{}, err
		}
		pending["packaging"], _ = json.Marshal(pack)
		raw, err = json.Marshal(pending)
		if err != nil {
			return editorSyncPublication{}, err
		}
	}
	ref := editorSyncPublication{VariantID: variantID, Channel: channel, Fingerprint: editorPublicationFingerprint(channel, raw)}
	if keepCurrent {
		_, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=$3,pending_fingerprint=$4,updated_at=NOW()
			WHERE variant_id=$1 AND channel=$2 AND fingerprint<>$4`, variantID, channel, raw, ref.Fingerprint)
		return ref, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,payload,status,message)
		VALUES($1,$2,$3,$4,$5,'prepared','Подготовлено обновление габаритов упаковки')
		ON CONFLICT (variant_id,channel) DO UPDATE
			SET execution_mode=EXCLUDED.execution_mode,fingerprint=EXCLUDED.fingerprint,payload=EXCLUDED.payload,
				status='prepared',message=EXCLUDED.message,progress='{}',pending_payload=NULL,pending_fingerprint=NULL,
				attempts=0,next_attempt_at=NOW(),lease_until=NULL,updated_at=NOW()`, variantID, channel, mode, ref.Fingerprint, raw)
	return ref, err
}

type editorSyncPublication struct {
	VariantID   int64  `json:"variantId"`
	Channel     string `json:"channel"`
	Fingerprint string `json:"fingerprint"`
}

type EditorSyncIssue struct {
	Channel   string `json:"channel,omitempty"`
	VariantID int64  `json:"variantId,omitempty"`
	Variant   string `json:"variant,omitempty"`
	Message   string `json:"message"`
}

// A settings change and its per-product intents are committed together by the
// existing season trigger. Editor saves already prepare their own publications.
func (r *PostgresRepository) RunSeasonPackaging(ctx context.Context, logger *slog.Logger) {
	if r.editorPublicationMode != "mock" && r.editorPublicationMode != "live" {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for i := 0; i < 32; i++ {
			task, cancel := context.WithTimeout(ctx, 10*time.Second)
			found, err := r.prepareNextSeasonPackaging(task)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("prepare seasonal packaging", "error", err)
				}
				break
			}
			if !found {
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
func (r *PostgresRepository) prepareNextSeasonPackaging(ctx context.Context) (bool, error) {
	tx, e := r.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	// The season trigger serves both deployment modes. Imported live catalog
	// identifiers have no counterpart in the in-memory seller emulators.
	var skipped int64
	if r.editorPublicationMode == "mock" {
		tag, err := tx.Exec(ctx, `WITH candidates AS MATERIALIZED (
			SELECT j.id,j.product_id FROM catalog_editor_sync_jobs j
			WHERE j.packaging_only AND NOT j.prepared AND j.queued_at IS NOT NULL AND j.next_attempt_at<=now()
			ORDER BY j.next_attempt_at,j.id LIMIT 512 FOR UPDATE OF j SKIP LOCKED),
			irrelevant AS (SELECT j.id FROM candidates j
			WHERE NOT EXISTS (SELECT 1 FROM product_variants v JOIN catalog_editor_remote_links l ON l.variant_id=v.id
				WHERE v.product_id=j.product_id AND v.archived_at IS NULL AND l.execution_mode='mock'
				AND l.channel IN ('ozon','wb','flowwow')))
			UPDATE catalog_editor_sync_jobs j SET prepared=true FROM irrelevant WHERE j.id=irrelevant.id`)
		if err != nil {
			return false, err
		}
		skipped = tag.RowsAffected()
		if skipped == 512 {
			return true, tx.Commit(ctx)
		}
	}
	var id, product int64
	var attempts int
	e = tx.QueryRow(ctx, `SELECT id,product_id,attempts FROM catalog_editor_sync_jobs WHERE packaging_only AND NOT prepared AND queued_at IS NOT NULL AND next_attempt_at<=now() ORDER BY next_attempt_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &product, &attempts)
	if errors.Is(e, pgx.ErrNoRows) {
		return skipped > 0, tx.Commit(ctx)
	}
	if e != nil {
		return false, e
	}
	work, e := tx.Begin(ctx)
	if e != nil {
		return false, e
	}
	refs, issues, err := r.prepareSeasonPackaging(ctx, work, product)
	if err != nil {
		if e = work.Rollback(ctx); e != nil {
			return false, e
		}
		issues = []EditorSyncIssue{{Message: "Не удалось подготовить обмен сезонных габаритов: " + err.Error()}}
		if _, e = tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET attempts=$2,prepared=($2::integer>=3),errors=$3,next_attempt_at=now()+interval '10 seconds' WHERE id=$1`, id, attempts+1, issues); e != nil {
			return false, e
		}
	} else {
		if e = work.Commit(ctx); e != nil {
			return false, e
		}
		if issues == nil {
			issues = []EditorSyncIssue{}
		}
		if _, e = tx.Exec(ctx, "UPDATE catalog_editor_sync_jobs SET prepared=true,publications=$2,errors=$3 WHERE id=$1", id, refs, issues); e != nil {
			return false, e
		}
	}
	return true, tx.Commit(ctx)
}
