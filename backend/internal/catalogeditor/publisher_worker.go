package catalogeditor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type publicationLane string

const (
	allPublications         publicationLane = ""
	mainPublicationLane     publicationLane = "main"
	flowwowCardVerification publicationLane = "flowwow-verify"
)

// RunPublisher never gets a client when publication is disabled. Mock clients
// use an in-memory HTTP transport, with no route to seller APIs.
func RunPublisher(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string, logger *slog.Logger) {
	if publisher == nil || mode != "mock" && mode != "live" {
		return
	}
	if mode == "mock" {
		runPublicationLane(ctx, pool, publisher, mode, logger, allPublications)
		return
	}
	// Checking rehosted Flowwow photos can take several HTTP calls. Keep that
	// read-only stage independent while leaving all writes on the main lane.
	var lanes sync.WaitGroup
	lanes.Go(func() { runPublicationLane(ctx, pool, publisher, mode, logger, flowwowCardVerification) })
	runPublicationLane(ctx, pool, publisher, mode, logger, mainPublicationLane)
	lanes.Wait()
}

func runPublicationLane(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string, logger *slog.Logger, lane publicationLane) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	// Reserve every fourth claim for season-wide packaging. The other work
	// can use that slot when no packaging work is due, and vice versa.
	slot := 0
	limit := 1
	if mode == "mock" {
		limit = 16
	}
	for {
		if lane != flowwowCardVerification {
			if err := queueBundlePriceChanges(ctx, pool, mode); err != nil && ctx.Err() == nil {
				logger.Error("queue bundle prices", "error", err)
			}
			runDuePriceSteps(ctx, pool, publisher, mode, logger, limit)
		}
		for i := 0; i < limit && ctx.Err() == nil; i++ {
			seasonFirst := slot == 3
			slot = (slot + 1) % 4
			err := publicationStep(ctx, pool, publisher, mode, seasonFirst, lane)
			if errors.Is(err, errNoPublication) {
				break
			}
			if err != nil {
				if ctx.Err() == nil {
					logger.Error("catalog publication worker", "lane", lane, "error", err)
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

var errNoPublication = errors.New("no due catalog publication")

func PublicationStep(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string) error {
	err := publicationStep(ctx, pool, publisher, mode, false, allPublications)
	if errors.Is(err, errNoPublication) {
		return nil
	}
	return err
}

func publicationStep(ctx context.Context, pool *pgxpool.Pool, publisher Publisher, mode string, seasonFirst bool, lane publicationLane) error {
	if publisher == nil || mode != "mock" && mode != "live" {
		return nil
	}
	tx, e := pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var variant int64
	var channel, status string
	var raw, stateRaw []byte
	var attempts int
	e = tx.QueryRow(ctx, `SELECT variant_id,channel,payload,progress,status,attempts
		FROM catalog_editor_publications pub
		WHERE EXISTS(SELECT 1 FROM product_variants v JOIN products p ON p.id=v.product_id
			WHERE v.id=pub.variant_id AND v.archived_at IS NULL AND p.status<>'archived')
		AND (channel IN ('wb','ozon','flowwow') OR (channel='saby' AND $1='live')) AND execution_mode=$1
		AND ($3='' OR ($3='flowwow-verify')=(channel='flowwow' AND
			(COALESCE(progress->>'stage','')='verify' OR status='processing' AND COALESCE(progress->>'stage','') IN ('update','flowwow-send-photo-order','flowwow-retry-observed-gallery'))))
		AND ((status IN ('prepared','queued') AND next_attempt_at<=NOW()) OR (status='processing' AND lease_until<NOW()))
		ORDER BY ((COALESCE(payload->>'packagingOnly','false')='true'
			AND (pending_payload IS NULL OR COALESCE(pending_payload->>'packagingOnly','false')='true'))=$2) DESC,
			next_attempt_at,variant_id,channel
		FOR UPDATE SKIP LOCKED LIMIT 1`, mode, seasonFirst, lane).Scan(&variant, &channel, &raw, &stateRaw, &status, &attempts)
	if e == pgx.ErrNoRows {
		return errNoPublication
	}
	if e != nil {
		return e
	}
	if mode == "live" && SabyArchivePaused(channel, variant) {
		if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='cancelled',message=$2,lease_until=NULL,updated_at=NOW()
			WHERE variant_id=$1 AND channel='saby' AND execution_mode='live'`, variant, SabyArchiveMessage); e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	var priceBusy bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=$1 AND execution_mode=$2 AND channel=$3 AND status IN('queued','processing','needs_attention') AND (COALESCE(payload#>>'{price,afterContent}','false')<>'true' OR status='processing' OR progress->>'stage'='price-verify'))`, variant, mode, channel).Scan(&priceBusy); e != nil {
		return e
	}
	if priceBusy {
		if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at=NOW()+INTERVAL '10 seconds' WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	var request Request
	var progress Progress
	if e = DecodePublicationRequest(channel, raw, &request); e != nil {
		return e
	}
	if e = json.Unmarshal(stateRaw, &progress); e != nil {
		return e
	}
	titleJob := channel == "wb" && (progress.Stage == WBTitleWrite || progress.Stage == WBTitleRead)
	if titleJob {
		var current bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications j
          LEFT JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
          JOIN product_variants v ON v.id=j.variant_id JOIN products p ON p.id=v.product_id
          WHERE j.variant_id=$1 AND j.channel='wb' AND j.execution_mode=$2
          AND ((l.remote_id=$3 AND l.offer_id=$4) OR (l.variant_id IS NULL AND EXISTS(
             SELECT 1 FROM canonical_product_directory d WHERE d.variant_id=j.variant_id
             AND cardinality(d.wb_nm_ids)=1 AND d.wb_nm_ids[1]::text=$3)))
          AND j.pending_payload->>'existingId'=$3 AND j.pending_payload->>'name'=$5
          AND COALESCE(v.content_overrides->>'name',p.name)=$5 AND p.id=$6
          AND ($7::int=0 OR variant_numeric_attribute(v.id,'height_cm')=$7))`,
			variant, mode, progress.IDs.ProductID, progress.IDs.OfferID, progress.WBSiteTitle, request.ProductID, progress.WBSiteHeight).Scan(&current)
		if e != nil {
			return e
		}
		if !current {
			progress.WBSiteTitle = ""
		}
		if status == "processing" {
			progress.Stage = WBTitleRead
		}
	}
	wbPlanRead := channel == "wb" && progress.Stage == CurrentGalleryCheck && progress.WBPlanStamp != ""
	if wbPlanRead {
		stamp, current, err := WBPlanSnapshot(ctx, tx, request.ProductID, variant, mode, progress.IDs)
		if err != nil {
			return err
		}
		if stamp == progress.WBPlanStamp {
			progress.CurrentWBPlan = current
		}
	}
	ozonPlanRead := channel == "ozon" && progress.Stage == OzonPlanRead
	if ozonPlanRead {
		if progress.CurrentOzonPlan, e = readOzonComparison(ctx, tx, variant, mode, request, progress); e != nil {
			return e
		}
	}
	// A skipped import may still point to a previous shared description.
	// Reconcile against the current site only for an existing linked update.
	if channel == "ozon" && (progress.Stage == OzonImportSkipped || progress.Stage == "ozon-poll") && request.Action == "update" &&
		request.ExistingID != "" && request.ExistingID == progress.IDs.OfferID && request.VariantID == variant &&
		request.Channel.Description == nil && request.Price == nil && !request.PackagingOnly && !request.ProcurementMeasurements {
		var pendingOzon []byte
		if e = tx.QueryRow(ctx, `SELECT CASE WHEN v.product_id=$2 AND v.archived_at IS NULL
          THEN COALESCE(v.content_overrides->>'description',p.description,'') ELSE '' END, j.pending_payload
          FROM product_variants v JOIN products p ON p.id=v.product_id JOIN catalog_editor_publications j ON j.variant_id=v.id AND j.channel='ozon'
          WHERE v.id=$1`, variant, request.ProductID).Scan(&progress.CurrentOzonDescription, &pendingOzon); e != nil {
			return e
		}
		if pendingOzon != nil && !allowsOzonSharedDescription(request, progress.CurrentOzonDescription, pendingOzon) {
			progress.CurrentOzonDescription = ""
		}
	}
	if channel == "saby" {
		if progress.CurrentSabyDescription, e = currentSabyDescription(ctx, tx, variant, request, progress); e != nil {
			return e
		}
		var bundle bool
		if e = tx.QueryRow(ctx, `SELECT bundle_discount IS NOT NULL,base_price_minor FROM product_variants WHERE id=$1`, variant).Scan(&bundle, &progress.KitReadbackPrice); e != nil {
			return e
		}
		if bundle != (len(request.SabyBundle) > 0) && !request.ProcurementMeasurements {
			if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',lease_until=NULL,message='Сохраните актуальный состав комплекта в редакторе перед отправкой в СБИС',updated_at=now() WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
				return e
			}
			return tx.Commit(ctx)
		}
	}
	// These stages precede a write. Prefer a newer saved card for the same
	// binding, without carrying an old gallery repair into that revision.
	if channel == "flowwow" && canReplaceFlowwowPreparation(status, progress) {
		tag, err := tx.Exec(ctx, `UPDATE catalog_editor_publications pub SET payload=pending_payload,
			fingerprint=pending_fingerprint, pending_payload=NULL,pending_fingerprint=NULL,
			status='prepared',progress=jsonb_strip_nulls(jsonb_build_object('sitePhotos',progress->'sitePhotos')),
			next_attempt_at=now(),attempts=0,message='Проверяем последнюю сохранённую версию',updated_at=now()
			WHERE variant_id=$1 AND channel='flowwow' AND execution_mode=$2 AND pending_fingerprint IS NOT NULL
			AND pending_payload->>'action'='update' AND pending_payload->>'existingId'=$3
			AND pending_payload->>'variantId'=variant_id::text AND pending_payload->>'productId'=payload->>'productId'
			AND NOT (pending_payload ?| array['packagingOnly','procurementMeasurements','price'])
			AND EXISTS (SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=pub.variant_id AND l.channel=pub.channel
				AND l.execution_mode=pub.execution_mode AND l.remote_id=$4 AND l.offer_id=$3)`, variant, mode, progress.IDs.OfferID, progress.IDs.ProductID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			return tx.Commit(ctx)
		}
	}
	if channel == "flowwow" && (progress.WaitingStock || progress.Stage == FlowwowRestorePhotoOrder || progress.Stage == FlowwowSendPhotoOrder || progress.Stage == FlowwowRetrySavedGallery || progress.Stage == FlowwowRetryObservedGallery) && status != "processing" {
		var current bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications pub LEFT JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
   WHERE pub.variant_id=$1 AND pub.channel='flowwow' AND pub.execution_mode=$2 AND l.remote_id=$3 AND l.offer_id=$4
    AND (pub.pending_payload IS NULL OR ($5 AND pub.pending_payload->>'packagingOnly'='true'
     AND pub.pending_payload->>'action'='update' AND pub.pending_payload->>'existingId'=l.offer_id
     AND pub.pending_payload->>'variantId'=pub.variant_id::text AND pub.pending_payload->>'productId'=pub.payload->>'productId'
     AND NOT (pub.pending_payload ?| array['price','procurementMeasurements']))))`, variant, mode, progress.IDs.ProductID, progress.IDs.OfferID, progress.WaitingStock && progress.Stage == CurrentGalleryCheck || progress.Stage == FlowwowRetryObservedGallery).Scan(&current); e != nil {
			return e
		}
		if !current {
			if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',progress=jsonb_set(progress,'{stage}','"verify"'),message='Связь или данные карточки изменились. Порядок фото не отправлен.',updated_at=now() WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
				return e
			}
			return tx.Commit(ctx)
		}
	}
	if request.ProcurementMeasurements || request.PackagingOnly {
		// An Ozon content import includes a readback copy of the current price.
		// A combined approval queues both jobs. Let its price upload finish
		// before taking the first content lease to avoid restoring an old price.
		if channel == "ozon" && progress.Stage == "" && status != "processing" {
			if e = tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM procurement_action_items item JOIN procurement_action_batches b ON b.id=item.batch_id
 LEFT JOIN procurement_order_lines line ON line.id=item.procurement_order_line_id
 WHERE item.channel='ozon' AND item.status IN ('queued','processing') AND b.status<>'cancelled'
   AND COALESCE(item.pricing_variant_id,line.canonical_variant_id)=$1
)`, variant).Scan(&priceBusy); e != nil {
				return e
			}
			if priceBusy {
				if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET next_attempt_at=NOW()+INTERVAL '10 seconds',
 message='Размеры будут отправлены после подтверждения цены Ozon.' WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
					return e
				}
				return tx.Commit(ctx)
			}
		}
	}
	if request.ProcurementMeasurements {
		// Confirm that the queued physical data still belongs to this card.
		// Complete readback for an already-sent revision before promoting its
		// pending replacement. Never replay a stale write after a lost reply.
		beforeWrite := progress.Stage == "" || progress.Stage == "hydrate" || progress.Stage == "save" || progress.Stage == "send-save" || progress.Stage == "update"
		var current bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM catalog_editor_remote_links link JOIN product_variants v ON v.id=link.variant_id
 JOIN catalog_editor_publications pub ON pub.variant_id=link.variant_id AND pub.channel=link.channel
 WHERE link.variant_id=$1 AND link.channel=$2 AND link.execution_mode=$3
 AND (CASE WHEN link.channel IN ('ozon','flowwow') THEN link.offer_id ELSE link.remote_id END)=$4
 AND v.is_active<>0 AND v.archived_at IS NULL
 AND (NOT $6 OR pub.pending_payload->>'procurementMeasurements'='true' OR NOT EXISTS (
  SELECT 1 FROM jsonb_each(($5::jsonb)->'attributes') a(code,value)
  WHERE variant_numeric_attribute(v.id,a.code) IS DISTINCT FROM (a.value#>>'{}')::numeric))
)`, variant, channel, mode, request.ExistingID, raw, beforeWrite).Scan(&current); e != nil {
			return e
		}
		if !current {
			if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='needs_attention',lease_until=NULL,
 message='Связь или размеры на сайте изменились. Старое обновление остановлено.',updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
				return e
			}
			return tx.Commit(ctx)
		}
	}
	if request.PackagingOnly && (progress.Stage == "" || progress.Stage == "update" && status != "processing") {
		var current bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_variants v WHERE v.id=$1
			AND v.archived_at IS NULL
			AND COALESCE((SELECT value FROM settings WHERE key='cdek.packaging_season'),'summer')=$2
			AND shipping_package_dimension(v.id,'package_length_cm')=$3
			AND shipping_package_dimension(v.id,'package_width_cm')=$4
			AND shipping_package_dimension(v.id,'package_height_cm')=$5
			AND variant_numeric_attribute(v.id,'package_weight_grams')=$6
			AND COALESCE(
                (SELECT (CASE WHEN l.channel='wb' THEN l.remote_id ELSE l.offer_id END)=$9 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=$7 AND l.execution_mode=$8),
                CASE WHEN $8='live' THEN (SELECT CASE WHEN $7='wb' THEN CASE WHEN cardinality(wb_nm_ids)>0 THEN wb_nm_ids ELSE wb_articles END=ARRAY[$9] WHEN $7='ozon' THEN ozon_articles=ARRAY[$9] ELSE false END FROM canonical_product_directory WHERE variant_id=v.id) ELSE false END
            ))`, variant, request.Packaging.Season, request.Packaging.Length, request.Packaging.Width,
			request.Packaging.Height, request.Packaging.Weight, channel, mode, request.ExistingID).Scan(&current); e != nil {
			return e
		}
		if !current {
			progress.Stage = "packaging-obsolete"
		}
	}
	if progress.Stage == "" && request.Channel.Mode != "link" && request.Action != "resolve" && !(request.Action == "create" && request.Channel.CreatesConfirmedArticle()) {
		var ids RemoteIDs
		linkErr := tx.QueryRow(ctx, `SELECT remote_id,offer_id,sku,barcode FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3`, variant, channel, mode).Scan(&ids.ProductID, &ids.OfferID, &ids.SKU, &ids.Barcode)
		if linkErr != nil && linkErr != pgx.ErrNoRows {
			return linkErr
		}
		if linkErr == nil {
			if channel == "saby" {
				var uuids []string
				if e = tx.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT external_id FROM product_external_ids WHERE variant_id=$1 AND provider='saby' AND id_type='alias' AND status='active' AND external_id~*'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')`, variant).Scan(&uuids); e != nil {
					return e
				}
				if len(uuids) == 1 {
					ids.UUID = uuids[0]
				}
			}
			progress.IDs = ids
			progress.CreateAttempted = true
			progress.Stage = "update"
			if channel == "saby" {
				progress.Stage = "hydrate"
			}
		}
	}
	if status == "processing" && progress.Stage == "create" {
		progress.Stage = "reconcile"
		progress.Ambiguous = true
	}
	if status == "processing" && channel == "ozon" && progress.ReapplyPayload && progress.Stage == "update" {
		progress.Stage = "ozon-reapply-unknown"
		progress.Ambiguous = true
	}
	if status == "processing" && channel == "flowwow" {
		switch progress.Stage {
		case "mapping":
			progress.Stage = "mapping-verify"
		case "update", FlowwowSendPhotoOrder, FlowwowRetrySavedGallery, FlowwowRetryObservedGallery:
			progress.Stage = "verify"
		}
	}
	if status == "processing" && channel == "wb" {
		switch progress.Stage {
		case "update":
			if (progress.UpdateRequest != nil || request.Action != "update") && !request.ProcurementMeasurements && !request.PackagingOnly {
				progress.Stage = "wb-content-readback"
				progress.Ambiguous = true
			}
		case "media":
			if request.Action != "update" && (progress.UpdateRequest == nil || progress.UpdateRequest.Action != "updating") {
				progress.Stage = "wb-media-readback"
				progress.Ambiguous = true
			}
		case "price":
			progress.Stage = "price-readback"
		}
	}
	if status == "processing" && (request.Action == "update" || progress.UpdateRequest != nil && progress.UpdateRequest.Action == "updating") {
		switch {
		case request.PackagingOnly && channel == "flowwow" && progress.Stage == "update":
			progress.Stage = "verify"
			progress.Ambiguous = true
		case request.PackagingOnly && progress.Stage == "update" && progress.UpdateRequest != nil:
			progress.Stage = "packaging-readback"
			progress.Ambiguous = true
		case (channel == "ozon" || channel == "wb") && request.ProcurementMeasurements && progress.Stage == "update" && progress.UpdateRequest != nil:
			progress.Stage = "measurements-readback"
			progress.Ambiguous = true
		case channel == "ozon" && progress.Stage == "update" && progress.UpdateRequest != nil,
			channel == "wb" && progress.Stage == "media":
			progress.Stage = "gallery-update-unknown"
			progress.Ambiguous = true
		}
	}
	if status == "processing" && channel == "saby" {
		// These leases may have died after the vendor accepted a write but
		// before its reply/progress committed. Never replay that POST blindly.
		switch progress.Stage {
		case "save", "send-save":
			progress.Stage = "verify"
			progress.Ambiguous = true
		case "move":
			progress.Stage = "move-verify"
			progress.Ambiguous = true
		case "media":
			progress.Stage = "media-unknown"
			progress.Ambiguous = true
		}
	}
	// Imported links may become ambiguous after a job was queued. Only a
	// freshly checked explicit link can establish a destination in this state.
	ambiguousTarget := false
	if (channel == "ozon" || channel == "wb") && !(request.Action == "link" && request.Channel.ConfirmedArticleID(channel) != "") && !(request.Action == "create" && request.Channel.CreatesConfirmedArticle()) && !publicationPollStage(progress.Stage) {
		if e = tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3)
			AND EXISTS(SELECT 1 FROM canonical_product_directory WHERE variant_id=$1 AND cardinality(
			 CASE WHEN $2='ozon' THEN ozon_articles WHEN cardinality(wb_nm_ids)>0 THEN wb_nm_ids ELSE wb_articles END)>1)`, variant, channel, mode).Scan(&ambiguousTarget); e != nil {
			return e
		}
	}
	if !ambiguousTarget && progress.Stage == "create" && (channel == "ozon" || channel == "wb") {
		article := request.SellerArticle(channel)
		taken, err := remoteCardOccupied(ctx, tx, variant, channel, mode, RemoteIDs{OfferID: article})
		if err != nil {
			return err
		}
		if taken {
			if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='failed',lease_until=NULL,
				message='Артикул уже закреплён за другим вариантом. Создание остановлено.',updated_at=now()
				WHERE variant_id=$1 AND channel=$2`, variant, channel); e != nil {
				return e
			}
			return tx.Commit(ctx)
		}
	}
	if !ambiguousTarget && progress.Stage == "create" {
		progress.CreateAttempted = true
		if channel == "wb" {
			now := time.Now().UTC()
			progress.WBSubmittedAt = &now
		}
	}
	stateRaw, _ = json.Marshal(progress)
	if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='processing',execution_mode=$3,progress=$4,lease_until=NOW()+INTERVAL '3 minutes',attempts=attempts+1 WHERE variant_id=$1 AND channel=$2`, variant, channel, mode, stateRaw); e != nil {
		return e
	}
	if e = tx.Commit(ctx); e != nil {
		return e
	}
	callCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	var result Result
	var callErr error
	if ambiguousTarget {
		result = Result{Progress: progress, Status: "failed", Message: "У размера несколько артикулов площадки. Выберите карточку в редакторе."}
	} else {
		result, callErr = publisher.Advance(callCtx, channel, request, progress)
	}
	if callErr != nil {
		if result.Progress.Stage != "" {
			progress = result.Progress
		}
		result = Result{Progress: progress, Status: "failed", Message: callErr.Error()}
		// Only stages that read an existing receipt may run again without
		// another explicit Save. HTTP status alone cannot make a write idempotent.
		var code interface{ HTTPStatus() int }
		if progress.Stage == "create" && progress.CreateAttempted && (!errors.As(callErr, &code) || code.HTTPStatus() >= 500) {
			result.Progress.Stage, result.Progress.Ambiguous = "reconcile", true
			result.Status = "queued"
		}
		if publicationPollStage(progress.Stage) {
			var remote interface{ HTTPStatus() int }
			if errors.Is(callErr, context.DeadlineExceeded) || errors.As(callErr, &remote) && (remote.HTTPStatus() == 429 || remote.HTTPStatus() >= 500) {
				result.Status = "queued"
			}
		}
	}
	if callErr != nil || result.Status != "queued" {
		result.Progress.WaitingStock = false
	}
	if attempts > 250 && result.Status == "queued" && !result.Progress.WaitingStock {
		result.Status = "needs_attention"
		result.Message = "Площадка долго не подтверждает операцию. Отправка повторной карточки не выполнялась."
	}
	if mode == "mock" {
		result.Message = "Локальная проверка: " + result.Message + " Реальная площадка не изменялась."
	}
	if result.Status == "" {
		return errors.New("publisher returned no status")
	}
	stateRaw, e = json.Marshal(result.Progress)
	if e != nil {
		return e
	}
	tx, e = pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	// Link completion can touch the product revision for any channel. Lock the
	// product before its variant, matching the editor's acquisition order.
	var product int64
	if e = tx.QueryRow(ctx, `SELECT p.id FROM products p JOIN product_variants v ON v.product_id=p.id WHERE v.id=$1 FOR UPDATE OF p`, variant).Scan(&product); e != nil {
		return e
	}
	var currentProduct int64
	if e = tx.QueryRow(ctx, `SELECT product_id FROM product_variants WHERE id=$1 FOR UPDATE`, variant).Scan(&currentProduct); e != nil {
		return e
	}
	if currentProduct != product {
		return errors.New("publication variant changed product during completion")
	}
	if titleJob {
		// Never promote the pending media request or refresh links from a text-only operation.
		if result.Status != "queued" || attempts >= 5 {
			result.Status, result.Message = "needs_attention", WBVideoProtected
			result.Progress.Stage, result.Progress.WBSiteTitle, result.Progress.WBSiteHeight = "media", "", 0
		}
		stateRaw, e = json.Marshal(result.Progress)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status=$2,message=$3,progress=$4,
          lease_until=NULL,next_attempt_at=now()+interval '20 seconds',updated_at=now()
          WHERE variant_id=$1 AND channel='wb' AND status='processing' AND attempts=$5
          AND progress->>'stage'=$6`, variant, result.Status, result.Message, stateRaw, attempts+1, progress.Stage)
		if e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	if wbPlanRead {
		return finishWBPlanCheck(ctx, tx, variant, product, mode, attempts, progress, result)
	}
	if ozonPlanRead {
		return finishOzonPlanRead(ctx, tx, variant, mode, attempts, request, progress, result)
	}
	if channel == "flowwow" && result.AwaitingStock {
		// Nothing was sent. Keep the latest saved revision editable and cancellable
		// without consuming the retry budget or preserving a false create receipt.
		_, e = tx.Exec(ctx, `WITH destination AS (
			SELECT EXISTS (SELECT 1 FROM catalog_editor_plans plan,jsonb_array_elements(plan.config->'variants') v
				WHERE plan.product_id=$1 AND (v->>'variantId')::bigint=$2
				AND (v#>>'{flowwow,enabled}'='true' OR v#>>'{flowwow,mode}'='link')
				AND COALESCE(v#>>'{flowwow,publicationPaused}','false')='false') AS enabled)
			UPDATE catalog_editor_publications SET status=CASE WHEN enabled THEN 'prepared' ELSE 'cancelled' END,
			message=CASE WHEN NOT enabled THEN 'Площадка отключена до отправки'
				WHEN pending_payload IS NOT NULL THEN 'Сохранены новые изменения, ожидают отправки' ELSE $3 END,
			payload=COALESCE(pending_payload,payload),fingerprint=COALESCE(pending_fingerprint,fingerprint),
			next_attempt_at=CASE WHEN pending_payload IS NULL THEN NOW()+$4::interval ELSE NOW() END,
			pending_payload=NULL,pending_fingerprint=NULL,progress='{}',attempts=0,lease_until=NULL,updated_at=NOW()
			FROM destination WHERE variant_id=$2 AND channel='flowwow' AND execution_mode=$5 AND status='processing'`, product, variant, result.Message, result.RetryAfter.String(), mode)
		if e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	linkConflict := false
	if result.Progress.IDs.ProductID != "" && result.Progress.IDs.ProductID != "0" {
		occupied, err := remoteCardOccupied(ctx, tx, variant, channel, mode, result.Progress.IDs)
		if err != nil {
			return err
		}
		if occupied {
			result.Status = "failed"
			result.Message = "Этот товар площадки уже связан с другим вариантом. Прежняя связь сохранена."
			if channel == "saby" {
				// Keep the known remote draft/card receipt. Dropping its ID could
				// turn a later save into another irreversible Create.
				result.Status = "needs_attention"
				result.Progress.Stage = "conflict"
				result.Progress.CreateAttempted = true
				linkConflict = true
			} else {
				result.Progress = Progress{Stage: "conflict"}
			}
			stateRaw, _ = json.Marshal(result.Progress)
		}
	}
	if !ambiguousTarget && !linkConflict && result.Progress.IDs.ProductID != "" && result.Progress.IDs.ProductID != "0" && (channel != "saby" || result.Progress.IDs.OfferID != "") {
		ids := result.Progress.IDs
		if _, e = tx.Exec(ctx, "SAVEPOINT remote_link"); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,sku,barcode) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(variant_id,channel,execution_mode) DO UPDATE SET remote_id=EXCLUDED.remote_id,offer_id=EXCLUDED.offer_id,sku=EXCLUDED.sku,barcode=EXCLUDED.barcode,verified_at=NOW()`, variant, channel, mode, ids.ProductID, ids.OfferID, ids.SKU, ids.Barcode)
		if e != nil {
			var pgErr *pgconn.PgError
			if !errors.As(e, &pgErr) || pgErr.Code != "23505" {
				return e
			}
			if _, e = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT remote_link"); e != nil {
				return e
			}
			result.Status = "failed"
			result.Message = "Этот товар площадки уже связан с другим вариантом. Проверьте связь."
			if channel == "saby" {
				result.Status = "needs_attention"
				result.Progress.Stage = "conflict"
			} else {
				result.Progress.IDs = RemoteIDs{}
				result.Progress.Stage = "reconcile"
			}
			result.Progress.CreateAttempted = true
			stateRaw, _ = json.Marshal(result.Progress)
		} else if mode == "live" && (channel != "saby" || result.VerifiedSabyIdentity || result.Status == "created" || result.Status == "synced" || result.Status == "linked") {
			// Mock IDs never reach canonical mappings or procurement.
			if e = saveLiveRemoteLink(ctx, tx, product, variant, channel, ids); e != nil {
				return e
			}

		}
	}
	delay := publicationDelay(mode, progress.Stage, result)
	if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status=$3,message=$4,progress=$5,lease_until=NULL,
        attempts=CASE WHEN $5::jsonb->>'waitingStock'='true' THEN 0 ELSE attempts END,next_attempt_at=NOW()+$6::interval,updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel, result.Status, result.Message, stateRaw, delay.String()); e != nil {
		return e
	}
	if channel == "saby" && result.Progress.Stage == SabyKitPriceReadback && result.Status == "needs_attention" && progress.Stage != SabyKitPriceReadback {
		if _, e = tx.Exec(ctx, "INSERT INTO variant_bundle_price_changes(variant_id) VALUES($1) ON CONFLICT DO NOTHING", variant); e != nil {
			return e
		}
	}
	galleryConflict := result.Status == "needs_attention" && (channel == "wb" && result.Progress.Stage == GalleryConflictStage ||
		channel == "ozon" && result.Progress.Stage == OzonImportSkipped)
	if galleryConflict || result.Status == "created" || result.Status == "synced" || result.Status == "linked" || result.Status == "failed" {
		var pendingRaw []byte
		err := tx.QueryRow(ctx, `SELECT pending_payload FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 AND pending_payload IS NOT NULL AND pending_fingerprint IS NOT NULL`, variant, channel).Scan(&pendingRaw)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		var next Request
		decodedPending := err == nil && DecodePublicationRequest(channel, pendingRaw, &next) == nil
		canConsumeChoice := err == pgx.ErrNoRows || decodedPending && (next.Channel.ExcludeDocuments == nil || next.PackagingOnly || next.ProcurementMeasurements)
		if canConsumeChoice && channel == "wb" && (result.Status == "created" || result.Status == "synced") &&
			request.Channel.ExcludeDocuments != nil && !request.PackagingOnly && !request.ProcurementMeasurements {
			if err := consumeWBDocumentSelection(ctx, tx, product, variant, request, result.Progress.IDs); err != nil {
				return err
			}
		}
		if decodedPending {
			if nextProgress, ready := PendingPublicationProgress(channel, result.Status, request, next, result.Progress); ready {
				nextProgress.SitePhotos = CarrySitePhotos(channel, result.Status, request, next, result.Progress)
				progressRaw, _ := json.Marshal(nextProgress)
				if _, e = tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=pending_payload,fingerprint=pending_fingerprint,progress=$3,attempts=CASE WHEN $4 THEN 0 ELSE attempts END,status='prepared',message='Сохранены новые изменения, ожидают отправки',pending_payload=NULL,pending_fingerprint=NULL,next_attempt_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel, progressRaw, galleryConflict); e != nil {
					return e
				}
			}
		}
	}
	return tx.Commit(ctx)
}

func (c Channel) CreatesConfirmedArticle() bool {
	return c.Enabled && c.Mode == "create" && c.ExistingID == "" && c.ReplaceLink && c.Article != nil && c.ConfirmedNewArticle != "" && c.ConfirmedNewArticle == strings.TrimSpace(*c.Article)
}

// ConfirmedArticleID is present only for a selection pinned to both a seller
// article and a numeric vendor ID. Legacy free-text links lack this proof.
func (c Channel) ConfirmedArticleID(channel string) string {
	if c.Mode != "link" || c.Article == nil || strings.TrimSpace(*c.Article) == "" {
		return ""
	}
	id := strings.TrimSpace(c.ExistingID)
	switch channel {
	case "wb":
	case "ozon":
		var ok bool
		id, ok = strings.CutPrefix(id, "id:")
		if !ok {
			return ""
		}
	default:
		return ""
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	return id
}

// DecodePublicationRequest decodes a stored publication using the same numeric
// representation for the worker and any read-only receipt diagnostics.
func DecodePublicationRequest(channel string, raw []byte, request *Request) error {
	if channel != "saby" {
		return json.Unmarshal(raw, request)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(request); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("invalid Saby publication JSON boundary")
	}
	return nil
}

func remoteCardOccupied(ctx context.Context, tx pgx.Tx, variant int64, channel, mode string, ids RemoteIDs) (bool, error) {
	if channel == "saby" {
		var occupied bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_variants WHERE saby_id=$2 AND id<>$1) OR EXISTS(SELECT 1 FROM products WHERE saby_id=$2 AND id<>(SELECT product_id FROM product_variants WHERE id=$1)) OR EXISTS(SELECT 1 FROM product_external_ids WHERE provider='saby' AND status='active' AND (product_id<>(SELECT product_id FROM product_variants WHERE id=$1) OR (variant_id IS NOT NULL AND variant_id<>$1)) AND ((id_type='id' AND external_id=$2) OR (id_type='code' AND external_id=$3) OR (id_type='alias' AND external_id=$5 AND $5<>''))) OR EXISTS(SELECT 1 FROM catalog_editor_remote_links WHERE channel='saby' AND execution_mode=$4 AND variant_id<>$1 AND (remote_id=$2 OR offer_id=$3))`, variant, ids.ProductID, ids.OfferID, mode, ids.UUID).Scan(&occupied)
		return occupied, err
	}
	// Different variants own different queue rows. Serialize each create
	// and link decision for this article. Once the lock is released the
	// sending lease or confirmed link is visible to the next transaction.
	if (channel == "wb" || channel == "ozon") && ids.OfferID != "" {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, mode+":"+channel+":"+ids.OfferID); err != nil {
			return false, err
		}
		var claimed bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_publications
			WHERE variant_id<>$1 AND channel=$2 AND execution_mode=$3
			AND status IN ('processing','queued','needs_attention','failed') AND progress->>'createAttempted'='true'
			AND btrim(COALESCE(payload#>>'{channel,article}',payload#>>ARRAY['marketplace',$2,'article'],payload#>>'{marketplace,article}'))=$4)`, variant, channel, mode, ids.OfferID).Scan(&claimed)
		if err != nil || claimed {
			return claimed, err
		}
	}
	var occupied bool
	provider := "wildberries"
	if channel == "flowwow" {
		provider = "flowwow"
	}
	if channel == "ozon" {
		provider = "ozon"
	}
	e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_remote_links WHERE channel=$2 AND execution_mode=$3 AND variant_id<>$1 AND (($4<>'' AND remote_id=$4) OR ($5<>'' AND offer_id=$5))) OR EXISTS(SELECT 1 FROM product_external_ids WHERE provider=$6 AND variant_id IS DISTINCT FROM $1 AND ((id_type IN ('sku','nm_id') AND external_id=$4 AND $2='wb') OR (id_type IN ('vendor_code','offer_id') AND external_id=$5)))`, variant, channel, mode, ids.ProductID, ids.OfferID, provider).Scan(&occupied)
	return occupied, e
}
func saveLiveRemoteLink(ctx context.Context, tx pgx.Tx, product, variant int64, channel string, ids RemoteIDs) error {
	if channel == "flowwow" {
		return nil
	}
	if channel == "saby" {
		return saveLiveSabyLink(ctx, tx, product, variant, ids)
	}
	// Keep the old procurement mirror consistent before changing canonical IDs.
	var sabyID string
	e := tx.QueryRow(ctx, `SELECT COALESCE(saby_id,'') FROM canonical_product_directory WHERE variant_id=$1`, variant).Scan(&sabyID)
	if e != nil {
		return e
	}
	if sabyID != "" {
		query := `UPDATE procurement_product_channels SET wb_nm_id=$2::bigint,wb_vendor_code=$3,wb_article=$2,updated_at=NOW() WHERE saby_id=$1 AND (SELECT COUNT(*) FROM canonical_product_directory WHERE saby_id=$1)=1`
		if channel == "ozon" {
			query = `UPDATE procurement_product_channels SET ozon_offer_id=$3,ozon_article=$3,updated_at=NOW() WHERE saby_id=$1 AND $2<>'' AND (SELECT COUNT(*) FROM canonical_product_directory WHERE saby_id=$1)=1`
		}
		if _, e = tx.Exec(ctx, query, sabyID, ids.ProductID, ids.OfferID); e != nil {
			return e
		}
	}
	provider := "wildberries"
	identities := map[string]string{"sku": ids.ProductID, "vendor_code": ids.OfferID}
	if channel == "ozon" {
		provider = "ozon"
		identities = map[string]string{"offer_id": ids.OfferID}
	}
	for typ, external := range identities {
		if _, e = tx.Exec(ctx, `UPDATE product_external_ids SET status='legacy',is_primary=FALSE,updated_at=NOW() WHERE variant_id=$1 AND provider=$2 AND (id_type=$3 OR ($3='sku' AND id_type='nm_id')) AND external_id<>$4`, variant, provider, typ, external); e != nil {
			return e
		}
		tag, err := tx.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,source,status,is_primary) VALUES($1,$2,$3,$4,$5,'catalog-editor','active',TRUE) ON CONFLICT(provider,id_type,external_id) DO UPDATE SET status='active',is_primary=TRUE,source='catalog-editor',updated_at=NOW() WHERE product_external_ids.variant_id=EXCLUDED.variant_id`, product, variant, provider, typ, external)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("товар площадки уже связан с другим вариантом")
		}
	}
	return nil
}

func publicationDelay(mode, previousStage string, result Result) time.Duration {
	if mode == "mock" {
		return 0
	}
	if result.ReadyForNextStep && result.Status == "queued" && result.Progress.Stage != previousStage {
		return max(0, result.RetryAfter)
	}
	return max(20*time.Second, result.RetryAfter)
}

func publicationPollStage(stage string) bool {
	switch stage {
	case "flowwow-compare", "reconcile", "ozon-poll", OzonImportSkipped, OzonModerationReadback, "ozon-check-rejected", "ozon-readback", "ozon-reapply-unknown",
		WBLinkedGalleryReadback, "measurements-readback", "wb-content-readback", "wb-media-readback", "price-readback", "verify", "mapping-verify", "move-verify":
		return true
	}
	return false
}

func canReplaceFlowwowPreparation(status string, p Progress) bool {
	if status != "queued" && status != "prepared" || p.Ambiguous || p.PhotoOrderVATRetry {
		return false
	}
	switch p.Stage {
	case FlowwowRestorePhotoOrder, FlowwowSendPhotoOrder, FlowwowRetrySavedGallery, FlowwowRetryObservedGallery:
		return true
	default:
		return p.WaitingStock && status == "queued"
	}
}
