package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type EditorSyncJobInput struct {
	FinishSiteSave     bool               `json:"finishSiteSave,omitempty"`
	SaveID             string             `json:"saveId"`
	Config             *EditorPlan        `json:"config,omitempty"`
	GalleryChanged     bool               `json:"galleryChanged,omitempty"`
	CaptureGallery     bool               `json:"captureGallery,omitempty"`
	MeasurementChanges map[int64][]string `json:"measurementChanges,omitempty"`
}

type EditorSyncIssue struct {
	Channel   string `json:"channel,omitempty"`
	VariantID int64  `json:"variantId,omitempty"`
	Variant   string `json:"variant,omitempty"`
	Message   string `json:"message"`
}

type EditorSyncSummary struct {
	ProductID        int64             `json:"productId"`
	SaveID           string            `json:"saveId"`
	Updating         bool              `json:"updating"`
	UpdatingChannels []string          `json:"updatingChannels"`
	Errors           []EditorSyncIssue `json:"errors"`
}

type editorSyncPublication struct {
	VariantID   int64  `json:"variantId"`
	Channel     string `json:"channel"`
	Fingerprint string `json:"fingerprint"`
}

var ErrEditorSaveIDReused = errors.New("editor save id reused")

func (r *PostgresRepository) QueueEditorSync(ctx context.Context, actor Actor, productID int64, input EditorSyncJobInput) error {
	if !Can(actor.Role, PermissionProductsEdit) || input.Config != nil && !Can(actor.Role, PermissionProductsManage) {
		return ErrForbidden
	}
	var saveID pgtype.UUID
	if err := saveID.Scan(input.SaveID); err != nil || !saveID.Valid || saveID.Bytes == [16]byte{} {
		return ErrInvalidInput
	}
	if len(input.MeasurementChanges) > 100 {
		return ErrInvalidInput
	}
	for variantID, codes := range input.MeasurementChanges {
		if variantID <= 0 || len(codes) > 2 {
			return ErrInvalidInput
		}
		for _, code := range codes {
			if code != "height_cm" && code != "pot_diameter_cm" {
				return ErrInvalidInput
			}
		}
	}
	if input.CaptureGallery {
		if input.FinishSiteSave || input.Config != nil || input.GalleryChanged || len(input.MeasurementChanges) != 0 {
			return ErrInvalidInput
		}
		return r.captureEditorSyncGallery(ctx, actor, productID, saveID)
	}
	var config []byte
	if input.Config != nil {
		if err := ValidateEditorPlan(*input.Config, false); err != nil {
			return ErrInvalidInput
		}
		if input.Config.FlowwowOnly && (input.GalleryChanged || len(input.MeasurementChanges) != 0 ||
			!slices.ContainsFunc(input.Config.Variants, func(item EditorVariantPlan) bool { return item.Flowwow.Enabled })) {
			return ErrInvalidInput
		}
		config, _ = json.Marshal(input.Config)
	}
	measurements := input.MeasurementChanges
	if measurements == nil {
		measurements = map[int64][]string{}
	}
	var db interface {
		Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
		QueryRow(context.Context, string, ...any) pgx.Row
	} = r.pool
	var tx pgx.Tx
	if input.FinishSiteSave {
		var err error
		tx, err = r.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		var lockedID int64
		if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 AND status<>'archived' FOR UPDATE", productID).Scan(&lockedID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET site_saved_at=COALESCE(site_saved_at,clock_timestamp()),site_save_started_at=NULL
			WHERE product_id=$1 AND save_id=$2 AND actor_id=$3 AND
			((site_saved_at IS NOT NULL AND queued_at IS NOT NULL) OR site_save_started_at>NOW()-INTERVAL '10 minutes')`, productID, saveID, actor.CustomerID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrEditorSiteSaveChanged
		}
		db = tx
	}
	command, err := db.Exec(ctx, `
		INSERT INTO catalog_editor_sync_jobs(product_id, save_id, actor_id, actor_role, config, gallery_changed, queued_at, measurement_changes)
		SELECT id, $2, $3, $4, $5, $6, clock_timestamp(), $7 FROM products WHERE id=$1 AND status <> 'archived'
		ON CONFLICT(save_id) DO UPDATE
			SET config=EXCLUDED.config, gallery_changed=EXCLUDED.gallery_changed, queued_at=clock_timestamp(),
				measurement_changes=EXCLUDED.measurement_changes
			WHERE catalog_editor_sync_jobs.queued_at IS NULL AND catalog_editor_sync_jobs.product_id=EXCLUDED.product_id
				AND catalog_editor_sync_jobs.actor_id=EXCLUDED.actor_id`, productID, saveID, actor.CustomerID, actor.Role, config, input.GalleryChanged, measurements)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		var same bool
		err = db.QueryRow(ctx, `SELECT product_id=$1 AND actor_id=$3 AND config IS NOT DISTINCT FROM $4::jsonb AND gallery_changed=$5 AND measurement_changes=$6::jsonb
		FROM catalog_editor_sync_jobs WHERE save_id=$2`, productID, saveID, actor.CustomerID, config, input.GalleryChanged, measurements).Scan(&same)
		if err == nil && !same {
			return ErrEditorSaveIDReused
		}
		if err != nil {
			return err
		}
	}
	if tx != nil {
		return tx.Commit(ctx)
	}
	return nil
}

func (r *PostgresRepository) captureEditorSyncGallery(ctx context.Context, actor Actor, productID int64, saveID pgtype.UUID) error {
	return captureSyncGallery(ctx, r.pool, actor, productID, saveID)
}

type editorWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func captureSyncGallery(ctx context.Context, db editorWriter, actor Actor, productID int64, saveID pgtype.UUID) error {
	command, err := db.Exec(ctx, `
		INSERT INTO catalog_editor_sync_jobs(product_id, save_id, actor_id, actor_role, gallery_before, gallery_captured_at)
		SELECT p.id,$2,$3,$4,COALESCE((
			SELECT jsonb_object_agg(COALESCE(variant_id,0), images) FROM (
				SELECT media.variant_id,jsonb_agg(COALESCE(mirror.large_url,media.object_key)
					ORDER BY media.is_primary DESC,media.sort_order,media.id) images
				FROM product_media media LEFT JOIN media_mirror mirror ON mirror.source_url=media.object_key
				WHERE media.product_id=p.id GROUP BY media.variant_id
			) galleries
		),'{}'::jsonb),clock_timestamp()
		FROM products p WHERE p.id=$1 AND p.status <> 'archived'
		ON CONFLICT(save_id) DO UPDATE SET gallery_before=EXCLUDED.gallery_before,gallery_captured_at=EXCLUDED.gallery_captured_at
		WHERE catalog_editor_sync_jobs.product_id=$1 AND catalog_editor_sync_jobs.actor_id=$3
			AND catalog_editor_sync_jobs.gallery_before IS NULL AND catalog_editor_sync_jobs.queued_at IS NULL`,
		productID, saveID, actor.CustomerID, actor.Role)
	if err != nil || command.RowsAffected() > 0 {
		return err
	}
	var same bool
	err = db.QueryRow(ctx, `SELECT product_id=$1 AND actor_id=$3 AND gallery_before IS NOT NULL
		FROM catalog_editor_sync_jobs WHERE save_id=$2`, productID, saveID, actor.CustomerID).Scan(&same)
	if err == nil && !same {
		return ErrEditorSaveIDReused
	}
	return err
}

// Keep the catalogue poll small. Read the latest save and only the publications
// attributed to that save, including a revision behind an in-flight write.
func (r *PostgresRepository) EditorSyncSummaries(ctx context.Context) ([]EditorSyncSummary, error) {
	rows, err := r.pool.Query(ctx, `
		WITH latest AS (
			SELECT DISTINCT ON(product_id) * FROM catalog_editor_sync_jobs WHERE queued_at IS NOT NULL ORDER BY product_id,queued_at DESC,id DESC
		)
		SELECT j.product_id,j.save_id::text,NOT j.prepared OR cardinality(active.channels)>0,active.channels,
			j.errors || COALESCE(work.errors,'[]'::jsonb) || COALESCE(prices.errors,'[]'::jsonb)
		FROM latest j
		CROSS JOIN LATERAL (
			SELECT array_agg(DISTINCT ref.channel) FILTER (WHERE pub.status IN ('prepared','queued','processing') AND
				(ref.fingerprint=pub.fingerprint OR ref.fingerprint=pub.pending_fingerprint)) AS updating_channels,
				jsonb_agg(jsonb_build_object('channel',ref.channel,'variantId',ref."variantId",'variant',v.label,'message',
					CASE WHEN pub.variant_id IS NULL OR ref.fingerprint IS DISTINCT FROM pub.fingerprint
						AND ref.fingerprint IS DISTINCT FROM pub.pending_fingerprint THEN 'Обмен изменился; сохраните карточку ещё раз'
						WHEN pub.status IN ('synced','linked','created','simulated') THEN pub.progress->>'missingMeasurements'
						ELSE COALESCE(NULLIF(pub.message,''),'Площадка не подтвердила изменения') END)
					ORDER BY ref.channel,ref."variantId") FILTER (WHERE pub.variant_id IS NULL OR
						(ref.fingerprint IS DISTINCT FROM pub.fingerprint AND ref.fingerprint IS DISTINCT FROM pub.pending_fingerprint) OR
						pub.status IN ('failed','needs_attention','blocked','cancelled') OR
						pub.status IN ('synced','linked','created','simulated') AND COALESCE(pub.progress->>'missingMeasurements','') <> '') AS errors
			FROM jsonb_to_recordset(j.publications) ref("variantId" bigint,channel text,fingerprint text)
			JOIN product_variants v ON v.id=ref."variantId" AND v.product_id=j.product_id AND v.archived_at IS NULL
			LEFT JOIN catalog_editor_publications pub ON pub.variant_id=v.id AND pub.channel=ref.channel AND pub.execution_mode=$1
		) work
		CROSS JOIN LATERAL (
			SELECT array_agg(DISTINCT price.channel) FILTER (WHERE price.status IN ('queued','processing')) AS updating_channels,
				jsonb_agg(jsonb_build_object('channel',price.channel,'variantId',v.id,'variant',v.label,
					'message','Цена. '||COALESCE(NULLIF(price.message,''),'Площадка не подтвердила новую цену'))
					ORDER BY price.channel,v.id) FILTER (WHERE price.status IN ('failed','needs_attention')) AS errors
			FROM (
				SELECT DISTINCT ON (variant_id,channel) variant_id,channel,status,message
				FROM catalog_editor_price_publications
				WHERE product_id=j.product_id AND execution_mode=$1 AND approved_at>=j.queued_at
					AND payload#>>'{price,afterContent}'='true'
				ORDER BY variant_id,channel,approved_at DESC,id DESC
			) price
			JOIN product_variants v ON v.id=price.variant_id AND v.archived_at IS NULL
		) prices
		CROSS JOIN LATERAL (
			SELECT ARRAY(SELECT DISTINCT channel FROM unnest(
				COALESCE(work.updating_channels,ARRAY[]::text[]) || COALESCE(prices.updating_channels,ARRAY[]::text[])
			) AS channels(channel) ORDER BY channel) AS channels
		) active
		WHERE NOT j.prepared OR cardinality(active.channels)>0 OR j.errors <> '[]'::jsonb OR work.errors IS NOT NULL OR prices.errors IS NOT NULL
		ORDER BY j.product_id`, r.editorPublicationMode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EditorSyncSummary{}
	for rows.Next() {
		var summary EditorSyncSummary
		if err = rows.Scan(&summary.ProductID, &summary.SaveID, &summary.Updating, &summary.UpdatingChannels, &summary.Errors); err != nil {
			return nil, err
		}
		out = append(out, summary)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) RunEditorSyncJobs(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := r.editorSyncJobStep(ctx); err != nil && ctx.Err() == nil {
			logger.Error("prepare saved catalog changes", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *PostgresRepository) editorSyncJobStep(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='3s'"); err != nil {
		return err
	}
	var id, productID int64
	var actor Actor
	var plan *EditorPlan
	var galleryChanged, packagingOnly bool
	var galleryBefore map[int64][]string
	var measurementChanges map[int64][]string
	var attempts int
	err = tx.QueryRow(ctx, `
		SELECT id,product_id,actor_id,actor_role,config,gallery_changed,
			(SELECT earlier.gallery_before FROM catalog_editor_sync_jobs earlier
			 WHERE earlier.product_id=j.product_id AND earlier.queued_at IS NOT NULL
				AND (earlier.queued_at,earlier.id)<=(j.queued_at,j.id)
				AND NOT earlier.prepared AND earlier.gallery_before IS NOT NULL
			 ORDER BY earlier.queued_at,earlier.id LIMIT 1),
			measurement_changes,attempts,packaging_only
		FROM catalog_editor_sync_jobs j
		WHERE NOT prepared AND queued_at IS NOT NULL AND next_attempt_at<=NOW()
			AND NOT EXISTS (SELECT 1 FROM catalog_editor_sync_jobs next WHERE next.product_id=j.product_id
                AND (next.queued_at,next.id)>(j.queued_at,j.id) AND (j.packaging_only OR NOT next.packaging_only))
            AND (NOT j.packaging_only OR NOT EXISTS (
                SELECT 1 FROM catalog_editor_sync_jobs earlier
                WHERE earlier.product_id=j.product_id AND NOT earlier.prepared AND NOT earlier.packaging_only
                    AND earlier.queued_at IS NOT NULL AND (earlier.queued_at,earlier.id)<(j.queued_at,j.id)))
		ORDER BY next_attempt_at,id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &productID, &actor.CustomerID, &actor.Role, &plan, &galleryChanged, &galleryBefore, &measurementChanges, &attempts, &packagingOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// The candidate was selected before the product lock. A commit can win
	// that race and add a newer revision while this worker waits. Re-check
	// before building any publications from the now-current site content.
	if plan != nil && slices.ContainsFunc(plan.Variants, func(variant EditorVariantPlan) bool { return variant.Flowwow.Enabled }) {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('flowwow-attach:'||$1,0))`, r.editorPublicationMode); err != nil {
			return err
		}
	}
	var locked int64
	if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", productID).Scan(&locked); err != nil {
		return err
	}
	var superseded bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_sync_jobs newest
    JOIN catalog_editor_sync_jobs candidate ON candidate.id=$1
    WHERE newest.product_id=candidate.product_id AND (newest.queued_at,newest.id)>(candidate.queued_at,candidate.id)
    AND (candidate.packaging_only OR NOT newest.packaging_only))`, id).Scan(&superseded); err != nil {
		return err
	}
	if superseded {
		return nil
	}
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	var publications []editorSyncPublication
	var issues []EditorSyncIssue
	var prepareErr error
	if packagingOnly {
		publications, issues, prepareErr = r.prepareSeasonPackaging(ctx, savepoint, productID)
	} else {
		publications, issues, prepareErr = r.prepareEditorSync(ctx, savepoint, actor, productID, plan, galleryChanged || galleryBefore != nil, galleryBefore, measurementChanges)
	}
	if prepareErr != nil {
		if err = savepoint.Rollback(ctx); err != nil {
			return errors.Join(prepareErr, err)
		}
		attempts++
		done := attempts >= 3
		if done {
			issues = []EditorSyncIssue{{Message: "Не удалось подготовить обмен. Сохраните карточку ещё раз"}}
		}
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET attempts=$2,prepared=$3,
			next_attempt_at=NOW()+INTERVAL '10 seconds',errors=$4 WHERE id=$1`, id, attempts, done, issuesOrEmpty(issues)); err != nil {
			return errors.Join(prepareErr, err)
		}
		return errors.Join(prepareErr, tx.Commit(ctx))
	}
	if err = savepoint.Commit(ctx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs SET prepared=TRUE,publications=$2,errors=$3 WHERE id=$1`, id, publications, issuesOrEmpty(issues)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE catalog_editor_sync_jobs previous SET prepared=TRUE
		FROM catalog_editor_sync_jobs current WHERE current.id=$1 AND previous.product_id=current.product_id
			AND NOT previous.prepared AND (NOT current.packaging_only OR previous.packaging_only)
            AND (previous.queued_at,previous.id)<(current.queued_at,current.id)`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func issuesOrEmpty(issues []EditorSyncIssue) []EditorSyncIssue {
	if issues == nil {
		return []EditorSyncIssue{}
	}
	return issues
}

func (r *PostgresRepository) prepareEditorSync(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, requested *EditorPlan, galleryChanged bool, galleryBefore map[int64][]string, measurementChanges map[int64][]string) ([]editorSyncPublication, []EditorSyncIssue, error) {
	publications := []editorSyncPublication{}
	var issues []EditorSyncIssue
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM products WHERE id=$1 FOR UPDATE`, productID).Scan(&status)
	if err != nil || status == "archived" {
		return publications, issues, err
	}
	var saved EditorPlan
	if err = tx.QueryRow(ctx, `SELECT config FROM catalog_editor_plans WHERE product_id=$1`, productID).Scan(&saved); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	old := make(map[int64]EditorVariantPlan)
	for _, variant := range saved.Variants {
		old[variant.VariantID] = variant
	}
	wanted := make(map[int64]EditorVariantPlan)
	if requested != nil {
		for _, variant := range requested.Variants {
			wanted[variant.VariantID] = variant
		}
	}
	type variantInfo struct {
		id    int64
		label string
		saby  string
	}
	rows, err := tx.Query(ctx, `SELECT id,label,COALESCE(saby_id,'') FROM product_variants
		WHERE product_id=$1 AND archived_at IS NULL ORDER BY id FOR UPDATE`, productID)
	if err != nil {
		return nil, nil, err
	}
	var variants []variantInfo
	for rows.Next() {
		var item variantInfo
		if err = rows.Scan(&item.id, &item.label, &item.saby); err != nil {
			rows.Close()
			return nil, nil, err
		}
		variants = append(variants, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}

	nextPlan := EditorPlan{Variants: make([]EditorVariantPlan, 0, len(variants))}
	for _, item := range variants {
		previous := old[item.id]
		variant, editable := wanted[item.id]
		if !editable {
			variant = previous
		}
		variant.VariantID = item.id
		nextPlan.Variants = append(nextPlan.Variants, variant)
		links, err := editorLinkedChannels(ctx, tx, item.id, r.editorPublicationMode)
		if err != nil {
			return nil, nil, err
		}
		links["saby"] = item.saby
		for _, channel := range []string{"saby", "ozon", "wb", "flowwow"} {
			if requested != nil && requested.FlowwowOnly && !galleryChanged && (channel != "flowwow" || !variant.Flowwow.Enabled) {
				continue
			}
			linked := links[channel]
			if linked == "" && !(editable && editorChannelSelected(variant, channel)) {
				continue
			}
			issue := EditorSyncIssue{Channel: channel, VariantID: item.id, Variant: item.label}
			if r.editorPublicationMode != "live" && r.editorPublicationMode != "mock" {
				issue.Message = "Обмен с площадкой отключён"
				issues = append(issues, issue)
				continue
			}
			if !editable {
				variant.Marketplace.WB.ReplaceLink = false
				variant.Marketplace.Ozon.ReplaceLink = false
			}
			target := &editorSyncTarget{
				channel:            channel,
				galleryChanged:     galleryChanged,
				galleryBefore:      editorGalleryBefore(galleryBefore, item.id),
				measurementChanges: measurementChanges[item.id],
			}
			ref, err := r.prepareEditorSyncChannel(ctx, tx, actor, productID, variant, target)
			if errors.Is(err, ErrInvalidInput) {
				issue.Message = strings.TrimPrefix(err.Error(), ErrInvalidInput.Error()+": ")
				if issue.Message == ErrInvalidInput.Error() {
					issue.Message = "Проверьте настройки карточки на площадке"
				}
				issues = append(issues, issue)
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("prepare %s variant %d: %w", channel, item.id, err)
			}
			if ref.Fingerprint != "" {
				publications = append(publications, ref)
			}
		}
	}
	if requested != nil {
		if err := r.saveEditorPlanTx(ctx, tx, actor, productID, nextPlan, false, nil); err != nil {
			return nil, nil, err
		}
	}
	return publications, issues, nil
}

func editorGalleryBefore(galleries map[int64][]string, variantID int64) *ce.SitePhotoBaseline {
	if galleries == nil {
		return nil
	}
	before := []string{}
	for _, scope := range []int64{0, variantID} {
		for _, url := range galleries[scope] {
			if (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) && !editorVideoURL(url) && !slices.Contains(before, url) {
				before = append(before, url)
			}
		}
	}
	return &ce.SitePhotoBaseline{Before: before}
}

func editorChannelSelected(v EditorVariantPlan, channel string) bool {
	switch channel {
	case "saby":
		return v.Saby.Mode == "link" || v.Saby.Category.ID != "" || v.Saby.Folder.ID != ""
	case "ozon":
		return v.Marketplace.Ozon.Enabled || v.Marketplace.Ozon.Mode == "link"
	case "wb":
		return v.Marketplace.WB.Enabled || v.Marketplace.WB.Mode == "link"
	case "flowwow":
		return v.Flowwow.Enabled
	default:
		return false
	}
}

func (r *PostgresRepository) prepareEditorSyncChannel(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, variant EditorVariantPlan, target *editorSyncTarget) (editorSyncPublication, error) {
	ref := editorSyncPublication{VariantID: variant.VariantID, Channel: target.channel}
	sub, err := tx.Begin(ctx)
	if err != nil {
		return ref, err
	}
	defer sub.Rollback(ctx)
	err = r.saveEditorPlanTx(ctx, sub, actor, productID, EditorPlan{Variants: []EditorVariantPlan{variant}}, true, target)
	if err != nil {
		return ref, err
	}
	err = sub.QueryRow(ctx, `SELECT COALESCE(pending_fingerprint,fingerprint)
		FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3`,
		ref.VariantID, ref.Channel, r.editorPublicationMode).Scan(&ref.Fingerprint)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ref, err
	}
	return ref, sub.Commit(ctx)
}
