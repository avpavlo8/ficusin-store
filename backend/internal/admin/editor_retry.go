package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) RetryEditorPublication(ctx context.Context, actor Actor, productID, variantID int64, channel string) error {
	return r.retryEditorPublication(ctx, actor, productID, variantID, channel, false, nil, false)
}
func (r *PostgresRepository) RestoreFlowwowPhotoOrder(ctx context.Context, actor Actor, productID, variantID int64) error {
	return r.retryEditorPublication(ctx, actor, productID, variantID, "flowwow", true, nil, false)
}
func (r *PostgresRepository) RetryWithObservedFlowwowGallery(ctx context.Context, actor Actor, productID, variantID int64, photos []string) error {
	if _, ok := ce.FlowwowPhotoKeys(photos); !ok {
		return fmt.Errorf("%w: нужен полный список неповторяющихся фото из кабинета Flowwow", ErrInvalidInput)
	}
	return r.retryEditorPublication(ctx, actor, productID, variantID, "flowwow", false, photos, false)
}
func (r *PostgresRepository) RetryWithOzonPhotoSelection(ctx context.Context, actor Actor, productID, variantID int64) error {
	return r.retryEditorPublication(ctx, actor, productID, variantID, "ozon", false, nil, true)
}
func (r *PostgresRepository) retryEditorPublication(ctx context.Context, actor Actor, productID, variantID int64, channel string, restoreOrder bool, observedPhotos []string, selectOzonPhotos bool) error {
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
	if ce.SabyArchivePaused(channel, variantID) && r.editorPublicationMode == "live" {
		if e = pauseArchivedSaby(ctx, tx, actor, productID, variantID); e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	if e = ce.GuardContentPriceConflict(ctx, tx, variantID, r.editorPublicationMode); e != nil {
		if selectOzonPhotos && errors.Is(e, ce.ErrPricePublicationBusy) {
			return ErrOzonPriceBusy
		}
		return fmt.Errorf("%w: %v", ErrInvalidInput, e)
	}
	var status, message, mode string
	var progress ce.Progress
	var payload []byte
	var pending bool
	if e = tx.QueryRow(ctx, `SELECT status,message,progress,payload,execution_mode,pending_payload IS NOT NULL FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, variantID, channel).Scan(&status, &message, &progress, &payload, &mode, &pending); e == pgx.ErrNoRows {
		return ErrInvalidInput
	} else if e != nil {
		return e
	}
	if !restoreOrder && status != "failed" && status != "needs_attention" {
		return fmt.Errorf("%w: повторная проверка доступна после ошибки", ErrInvalidInput)
	}
	if failedInitialLookup(channel, message) && progress.Stage == "" {
		links, err := editorLinkedChannels(ctx, tx, variantID, mode)
		if err != nil {
			return err
		}
		if mode != r.editorPublicationMode || pending || status != "failed" || !retryInitialLookup(productID, variantID, channel, links[channel], payload, progress) {
			return ErrInvalidInput
		}
		if channel == "wb" {
			var req ce.Request
			if err = json.Unmarshal(payload, &req); err != nil {
				return err
			}
			article, err := wbUpdateArticle(ctx, tx, variantID, mode, links, req.Channel, req.SKU, true)
			if err != nil {
				return err
			}
			if article != "" && article != req.SellerArticle("wb") && req.WBInitialPrice == nil {
				if err = tx.QueryRow(ctx, `SELECT jsonb_set($1::jsonb,'{channel,article}',to_jsonb($2::text))`, payload, article).Scan(&payload); err != nil {
					return err
				}
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=$2,fingerprint=$3 WHERE variant_id=$1 AND channel='wb'`, variantID, payload, editorPublicationFingerprint(channel, payload)); err != nil {
					return err
				}
			}
		}
	}
	if selectOzonPhotos {
		var request ce.Request
		if err := json.Unmarshal(payload, &request); err != nil {
			return err
		}
		hydrated := progress.UpdateRequest
		if mode != r.editorPublicationMode || mode != "live" ||
			status != "needs_attention" || !strings.HasPrefix(message, "Ozon: после объединения получится ") ||
			progress.Stage != "update" || progress.TaskID != 0 || progress.Ambiguous || progress.ReapplyPayload ||
			progress.IDs.ProductID == "" || progress.IDs.OfferID == "" || hydrated == nil ||
			hydrated.Action != "updating" || hydrated.ExistingID != progress.IDs.OfferID ||
			request.ProductID != productID || request.VariantID != variantID ||
			request.Price != nil || hydrated.Price != nil || hydrated.Channel.Gallery != nil ||
			hydrated.PackagingOnly || hydrated.ProcurementMeasurements {
			return fmt.Errorf("%w: доступен только отбор для остановленного обновления связанной галереи Ozon", ErrInvalidInput)
		}
		links, err := editorLinkedChannels(ctx, tx, variantID, mode)
		if err != nil {
			return err
		}
		if links["ozon"] != progress.IDs.OfferID {
			return fmt.Errorf("%w: связь с карточкой Ozon изменилась", ErrInvalidInput)
		}
		if pending {
			var raw []byte
			var fingerprint, generated string
			if err := tx.QueryRow(ctx, `SELECT pending_payload, COALESCE(pending_fingerprint,''),COALESCE((SELECT generated_barcode FROM product_variants WHERE id=$1),'') FROM catalog_editor_publications WHERE variant_id=$1 AND channel='ozon'`, variantID).Scan(&raw, &fingerprint, &generated); err != nil {
				return err
			}
			var next ce.Request
			if fingerprint == "" || json.Unmarshal(raw, &next) != nil {
				return ErrOzonSelectionChanged
			}
			// The editor assigns a local barcode even to pre-existing listings.
			// Only the *stored* local code can differ. The publisher validates both
			// the live Ozon ID and its own barcode again before importing.
			if !canRefreshOzonSelection(request, next, progress, generated) {
				return ErrOzonSelectionChanged
			}
			if _, err := tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=pending_payload,fingerprint=pending_fingerprint,pending_payload=NULL,pending_fingerprint=NULL WHERE variant_id=$1 AND channel='ozon'`, variantID); err != nil {
				return err
			}
			payload = raw
			progress = ce.Progress{IDs: progress.IDs, SitePhotos: progress.SitePhotos}
		}
		progress.OzonSelectPhotos = true
	}
	if len(observedPhotos) != 0 || restoreOrder || channel == "flowwow" && (flowwowSellerCorrection(message) || message == flowwowLongDescription || strings.HasPrefix(message, "Flowwow: API вернул HTTP 423") || stoppedFlowwowGalleryRead(status, message, progress) || progress.Stage == ce.GalleryConflictStage) || channel == "wb" && (message == ce.WBVideoProtected || progress.Stage == ce.WBLinkedGalleryReadback || stoppedWBPhotoRead(status, message, progress)) {
		if mode != r.editorPublicationMode || mode == "disabled" {
			return ErrInvalidInput
		}
		var remote, offer string
		if err := tx.QueryRow(ctx, `SELECT remote_id,offer_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3 FOR SHARE`, variantID, channel, mode).Scan(&remote, &offer); err != nil && err != pgx.ErrNoRows {
			return err
		}
		var safe bool
		if len(observedPhotos) != 0 {
			var request ce.Request
			if err := json.Unmarshal(payload, &request); err != nil {
				return err
			}
			// A seasonal packaging job for the same binding is not a newer photo choice.
			packagingBehind := false
			if pending {
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM catalog_editor_publications
              WHERE variant_id=$1 AND channel='flowwow' AND execution_mode='live'
              AND pending_payload->>'packagingOnly'='true' AND pending_payload->>'action'='update'
              AND pending_payload->>'existingId'=$2 AND pending_payload->>'variantId'=variant_id::text
              AND pending_payload->>'productId'=payload->>'productId'
              AND NOT (pending_payload ?| array['price','procurementMeasurements']))`, variantID, offer).Scan(&packagingBehind); err != nil {
					return err
				}
			}
			safe = mode == "live" && (!pending || packagingBehind) && status == "needs_attention" &&
				(message == ce.FlowwowUnknownCover || message == ce.FlowwowObservedGalleryMismatch) &&
				progress.Stage == ce.GalleryConflictStage && !progress.Ambiguous && !progress.ReapplyPayload &&
				progress.PhotoCount == nil && len(progress.PhotoWrite) == 0 &&
				remote != "" && offer != "" && progress.IDs.ProductID == remote && progress.IDs.OfferID == offer &&
				request.ProductID == productID && request.VariantID == variantID && request.Price == nil &&
				!request.ProcurementMeasurements && !request.PackagingOnly &&
				(request.Action == "update" && request.ExistingID == offer ||
					request.Action == "link" && request.Channel.ExistingID == remote)
			if safe {
				progress.Stage = ce.FlowwowRetryObservedGallery
				progress.FlowwowObservedOrder = observedPhotos
				count := len(observedPhotos)
				progress.PhotoCount, progress.PhotoWrite = &count, observedPhotos
			}
		} else if restoreOrder {
			safe = !pending && canRestoreFlowwowPhotoOrder(productID, variantID, status, message, remote, offer, payload, progress)
			if safe {
				var request ce.Request
				if err := json.Unmarshal(payload, &request); err != nil {
					return err
				}
				var gallery []string
				var err error
				if request.Channel.Gallery == nil {
					gallery, err = editorFlowwowGallery(ctx, tx, productID, variantID)
				} else {
					// Repairs are bound to the current gallery of this channel and size.
					var saved EditorVariantPlan
					err = tx.QueryRow(ctx, `SELECT value FROM catalog_editor_plans p
					CROSS JOIN LATERAL jsonb_array_elements(p.config->'variants') value
					WHERE p.product_id=$1 AND (value->>'variantId')::bigint=$2`, productID, variantID).Scan(&saved)
					if current := saved.publicationGallery("flowwow", saved.Flowwow); current != nil {
						gallery = *current
					}
				}
				if err != nil {
					return err
				}
				if !slices.Equal(gallery, ce.FlowwowSubmittedGallery(request, progress)) {
					return fmt.Errorf("%w: фотографии изменились после отправки карточки Flowwow", ErrInvalidInput)
				}
				if rejectedFlowwowPhotoOrderVAT(status, message, progress) {
					progress.PhotoOrderVATRetry = true
					progress.Stage = ce.FlowwowSendPhotoOrder
				} else {
					progress.Stage = ce.FlowwowRestorePhotoOrder
				}
			}
		} else {
			if pending && (message == ce.WBVideoProtected || flowwowSellerCorrection(message)) {
				return ErrInvalidInput
			}
			progress, safe = linkedReadRetry(productID, variantID, channel, status, message, remote, offer, payload, progress)
			if channel == "flowwow" && (message == ce.FlowwowUnknownCover || progress.Stage == ce.FlowwowRetryObservedGallery) && pending {
				safe = false
			}
			if safe && progress.Stage == ce.FlowwowRetrySavedGallery {
				var current bool
				err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_plans p
					CROSS JOIN LATERAL jsonb_array_elements(p.config->'variants') v
					WHERE p.product_id=$1 AND (v->>'variantId')::bigint=$2
					AND v->'flowwow'->'gallery'=$3::jsonb->'images'
					AND v->'flowwow'->'galleryBase'->>'productId'=$4
					AND v->'flowwow'->'galleryBase'->>'offerId'=$5)`, productID, variantID, payload, remote, offer).Scan(&current)
				if err != nil {
					return err
				}
				safe = current && !pending
			}
		}
		if !safe {
			return fmt.Errorf("%w: проверьте связь с карточкой и этап обмена перед повторной проверкой", ErrInvalidInput)
		}
	}
	if channel == "ozon" && (progress.Stage == ce.OzonPlanRead || status == "needs_attention" && (progress.Stage == "update" && progress.TaskID == 0 && strings.HasPrefix(message, "В Ozon больше 15 фото. Изменения (название, характеристика №9024)") ||
		progress.Stage == ce.OzonImportSkipped && progress.TaskID > 0 && strings.HasPrefix(message, "Ozon не подтвердил изменения (описание, характеристика №4191)"))) {
		// A read-only check resolves its destination from the locked current
		// link. A stale request or a waiting edit is not itself a destination.
		if mode != r.editorPublicationMode || mode == "disabled" || progress.ReapplyPayload || progress.Ambiguous {
			return fmt.Errorf("%w: проверьте режим и результат предыдущей отправки Ozon", ErrInvalidInput)
		}
		progress.Stage = ce.OzonPlanRead
	}
	if channel == "ozon" && (progress.Stage == ce.OzonModerationReadback || progress.Stage == "ozon-rejected" &&
		(strings.HasPrefix(message, "Ozon: DESCRIPTION_DECLINE:") || strings.HasPrefix(message, "Ozon: FB_CHRISTMAS_TREE:"))) {
		var request ce.Request
		if err := json.Unmarshal(payload, &request); err != nil {
			return err
		}
		if request.Action == "update" || progress.Stage == ce.OzonModerationReadback {
			if mode != r.editorPublicationMode || mode == "disabled" || pending ||
				request.ProductID != productID || request.VariantID != variantID || !ce.CanCheckOzonModeration(request, progress) {
				return ErrInvalidInput
			}
			links, err := editorLinkedChannels(ctx, tx, variantID, mode)
			if err != nil {
				return err
			}
			if links[channel] != progress.IDs.OfferID {
				return ErrInvalidInput
			}
			// A retry after moderation can use the site's current gallery when
			// there is no explicit Ozon selection. Do not reinterpret a manual
			// cover or replacement as consent to check an unordered subset.
			progress.CheckSitePhotos = nil
			var hasSelection bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS (
                SELECT 1 FROM catalog_editor_plans p
                CROSS JOIN LATERAL jsonb_array_elements(p.config->'variants') v
                WHERE p.product_id=$1 AND (v->>'variantId')::bigint=$2 AND (
                    jsonb_typeof(v->'photoOrder')='array'
                    OR jsonb_typeof(v#>'{marketplace,ozon,gallery}')='array'
                    OR COALESCE(v#>>'{photoCovers,ozon}','')<>''))`, productID, variantID).Scan(&hasSelection); err != nil {
				return err
			}
			if !hasSelection {
				images, cover, err := editorSitePhotosWithCover(ctx, tx, productID, variantID, r.editorSiteURL, 0)
				if err != nil {
					return err
				}
				images = ce.OzonPhotos(withoutSiteCover(images, cover))
				if len(images) > 0 {
					if err = validateEditorPhotoURLs(images); err != nil {
						return err
					}
					progress.CheckSitePhotos = images
				}
			}
			progress.Stage = ce.OzonModerationReadback
		}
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
	if channel == "saby" && mode == "live" && mode == r.editorPublicationMode && progress.Stage == "verify" {
		progress.CheckSitePhotos = nil
		var request ce.Request
		valid := ce.DecodePublicationRequest("saby", payload, &request) == nil && request.ProductID == productID && request.VariantID == variantID
		if status == "needs_attention" && valid && len(request.SabyBundle) > 0 {
			parts, err := snapshotSabyBundle(ctx, tx, variantID, mode)
			if err != nil {
				return err
			}
			if slices.Equal(parts, request.SabyBundle) {
				// A later description or another channel's edits stay queued.
				// Never reissue stale prices, photos, targets or composition.
				var compatible bool
				if err = tx.QueryRow(ctx, `SELECT v.base_price_minor=$2 AND (j.pending_payload IS NULL OR (
                  (j.payload-ARRAY['actorId','description','marketplace'])=(j.pending_payload-ARRAY['actorId','description','marketplace'])
                  AND ((j.payload->'marketplace')-ARRAY['ozon','wb','flowwow']) IS NOT DISTINCT FROM
                      ((j.pending_payload->'marketplace')-ARRAY['ozon','wb','flowwow'])))
                  FROM catalog_editor_publications j JOIN product_variants v ON v.id=j.variant_id
                  WHERE j.variant_id=$1 AND j.channel='saby'`, variantID, request.PriceMinor).Scan(&compatible); err != nil {
					return err
				}
				if compatible {
					progress.Stage = ce.SabyKitRecheck
				}
			}
		}
		if valid && len(request.Images) > 1 {
			images, err := editorSitePhotos(ctx, tx, productID, variantID, r.editorSiteURL, 0)
			if err != nil {
				return err
			}
			if ce.SabySiteOrder(request, progress.IDs, images) && validateEditorPhotoURLs(images) == nil {
				var matches bool
				photos, _ := json.Marshal(images)
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM catalog_editor_publications j
					JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
					JOIN product_variants v ON v.id=j.variant_id
					WHERE j.variant_id=$1 AND j.channel='saby' AND j.execution_mode='live'
					AND v.saby_id=$2 AND l.remote_id=$2 AND l.offer_id=$3
					AND (j.pending_payload IS NULL OR (j.pending_payload->>'action'='update'
					AND j.pending_payload->>'existingId'=$2 AND j.pending_payload->'images'=$4::jsonb)))`,
					variantID, progress.IDs.ProductID, progress.IDs.OfferID, photos).Scan(&matches); err != nil {
					return err
				}
				if matches {
					progress.CheckSitePhotos = images
				}
			}
		}
	}
	if channel == "saby" && status == "needs_attention" && progress.Stage == "media-unknown" {
		var request ce.Request
		if mode != "live" || mode != r.editorPublicationMode || ce.DecodePublicationRequest("saby", payload, &request) != nil ||
			request.ProductID != productID || request.VariantID != variantID {
			return ErrInvalidInput
		}
		progress.Stage = "saby-check-media"
	}
	if e = resumeEditorPublication(ctx, tx, variantID, channel, status, progress, payload); e != nil {
		return e
	}
	action := "catalog.editor.publication.retry"
	if restoreOrder {
		action = "catalog.editor.flowwow.restore_photo_order"
	}
	if len(observedPhotos) != 0 {
		action = "catalog.editor.flowwow.retry_observed_gallery"
	}
	if selectOzonPhotos {
		action = "catalog.editor.ozon.select_photos"
	}
	if e = insertAudit(ctx, tx, actor, action, "product", fmt.Sprint(productID), nil, map[string]any{"variantId": variantID, "channel": channel}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Caller holds the publication row lock. Preserve native receipts and unknown
// write boundaries, including a newer payload waiting behind this operation.
func resumeEditorPublication(ctx context.Context, tx pgx.Tx, variantID int64, channel, status string, progress ce.Progress, payload []byte) error {
	if channel == "saby" && status == "needs_attention" && (progress.Stage == "send-save" || progress.Stage == "saby-check-media" || progress.Stage == ce.SabyKitRecheck) {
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
	preserveLockBackoff := channel == "flowwow" && progress.LockedReads > 0
	progress.LockedReads = 0
	// One status request is enough to resume the live-card check for an
	// already timed-out update. Do not start another full polling window.
	if channel == "ozon" && status == "needs_attention" && progress.Stage == "ozon-poll" &&
		progress.Checks > ce.OzonImportPollLimit && progress.UpdateRequest != nil &&
		progress.UpdateRequest.Action == "updating" && !progress.ReapplyPayload &&
		!progress.UpdateRequest.PackagingOnly && !progress.UpdateRequest.ProcurementMeasurements {
		progress.Checks = ce.OzonImportPollLimit
	} else {
		progress.Checks = 0
	}
	raw, _ := json.Marshal(progress)
	if _, e := tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='queued',progress=$3,attempts=0,next_attempt_at=CASE WHEN $4 THEN GREATEST(next_attempt_at,NOW()) ELSE NOW() END,lease_until=NULL,message='Запрошена повторная проверка',updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variantID, channel, raw, preserveLockBackoff); e != nil {
		return e
	}
	return nil
}

var ErrOzonSelectionChanged = errors.New("У товара есть другие сохранённые изменения. Проверьте состав галереи Ozon в редакторе перед отправкой.")
var ErrOzonPriceBusy = errors.New("Дождитесь проверки цены и повторите обновление фотографий Ozon.")

// Only a newer, implicit content edit of the same linked card can supersede
// the pre-import receipt. Keep the original site baseline and rehydrate.
func canRefreshOzonSelection(old, next ce.Request, p ce.Progress, generated string) bool {
	if generated != "" && next.Barcode == generated && old.Barcode == generated && p.UpdateRequest != nil && p.UpdateRequest.Barcode == p.IDs.Barcode {
		next.Barcode = p.IDs.Barcode
	}

	return next.ProductID == old.ProductID && next.VariantID == old.VariantID &&
		next.Action == "update" && next.ExistingID == p.IDs.OfferID && next.SellerArticle("ozon") == p.IDs.OfferID &&
		next.Barcode != "" && next.Barcode == p.IDs.Barcode && next.Price == nil && next.WBInitialPrice == nil &&
		!next.PackagingOnly && !next.ProcurementMeasurements && !next.PreserveChannelGallery &&
		next.Channel.Gallery == nil && len(next.Images) > 0
}
