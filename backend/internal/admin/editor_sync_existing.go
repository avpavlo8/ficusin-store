package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

type EditorSyncResult struct {
	Queued   int      `json:"queued"`
	Skipped  int      `json:"skipped"`
	Warnings []string `json:"warnings"`
}

// SyncExistingEditorPlan never consumes an editor draft. Only an established
// publication supplies vendor configuration; only saved content is refreshed.
func (r *PostgresRepository) SyncExistingEditorPlan(ctx context.Context, actor Actor, productID int64) (EditorSyncResult, error) {
	out := EditorSyncResult{Warnings: []string{}}
	if !Can(actor.Role, PermissionProductsEdit) {
		return out, ErrForbidden
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if err := checkEditorRevision(ctx, tx, actor.EditorRevision, productID, false); err != nil {
		return out, err
	}
	out, err = r.syncExistingEditorPlanTx(ctx, tx, actor, productID, false)
	if err != nil {
		return out, err
	}
	if err = commitEditorRevision(ctx, tx, actor.EditorRevision); err != nil {
		return out, err
	}
	return out, nil
}

func (r *PostgresRepository) syncExistingEditorPlanTx(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, resumeFailed bool) (EditorSyncResult, error) {
	out := EditorSyncResult{Warnings: []string{}}
	var err error
	var name, description string
	var stored EditorPlan
	if err = tx.QueryRow(ctx, `SELECT name,description,COALESCE((SELECT config FROM catalog_editor_plans WHERE product_id=$1),'{}'::jsonb) FROM products WHERE id=$1 FOR UPDATE`, productID).Scan(&name, &description, &stored); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM product_variants WHERE product_id=$1 AND archived_at IS NULL ORDER BY id FOR UPDATE`, productID)
	if err != nil {
		return out, err
	}
	var variants []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		variants = append(variants, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	skip := func(channel, reason string) {
		out.Skipped++
		out.Warnings = append(out.Warnings, fmt.Sprintf("%s: %s", channel, reason))
	}
	plans := make(map[int64]EditorVariantPlan, len(stored.Variants))
	for _, v := range stored.Variants {
		plans[v.VariantID] = v
	}
	for _, variant := range variants {
		if err := excludeEditorMarketplaceCovers(ctx, tx, productID, plans[variant], r.editorSiteURL); err != nil {
			return out, err
		}
		var sabyID string
		var attrs map[string]any
		if err = tx.QueryRow(ctx, `SELECT COALESCE(saby_id,''),COALESCE((SELECT jsonb_object_agg(d.code,a.value) FROM variant_attribute_values a JOIN attribute_definitions d ON d.id=a.attribute_id WHERE a.variant_id=v.id),'{}'::jsonb) FROM product_variants v WHERE id=$1`, variant).Scan(&sabyID, &attrs); err != nil {
			return out, err
		}
		links, e := editorLinkedChannels(ctx, tx, variant, r.editorPublicationMode)
		if e != nil {
			return out, e
		}
		links["saby"] = sabyID
		for _, channel := range []string{"saby", "wb", "ozon", "flowwow"} {
			if ce.SabyArchivePaused(channel, variant) {
				continue
			}
			if plans[variant].PublicationPaused(channel) {
				continue
			}
			linked := strings.TrimSpace(links[channel])
			if linked == "" && !resumeFailed {
				continue
			}
			if linked == "!ambiguous" {
				skip(channel, "несколько артикулов у размера; выберите артикул в редакторе товара")
				continue
			}
			var status, mode, oldHash, priorMessage string
			var raw, pending []byte
			var progress ce.Progress
			err = tx.QueryRow(ctx, `SELECT status,execution_mode,fingerprint,payload,pending_payload,progress,message FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, variant, channel).Scan(&status, &mode, &oldHash, &raw, &pending, &progress, &priorMessage)
			if err == pgx.ErrNoRows {
				if linked == "" {
					continue
				}
				skip(channel, "настройка обмена отсутствует; контент сохранён, настройку должен завершить владелец")
				continue
			}
			if err != nil {
				return out, err
			}
			retry := resumeFailed && (status == "failed" || status == "needs_attention")
			if linked == "" && !retry {
				continue
			}
			if priceErr := ce.GuardContentPriceConflict(ctx, tx, variant, r.editorPublicationMode); priceErr != nil {
				if !errors.Is(priceErr, ce.ErrPricePublicationBusy) {
					return out, priceErr
				}
				skip(channel, "подтверждённая цена ещё проверяется; контент сохранён на сайте, повторите синхронизацию после завершения цены")
				continue
			}
			if mode != r.editorPublicationMode || (mode != "live" && mode != "mock") {
				skip(channel, "режим обмена не совпадает с сохранённой настройкой")
				continue
			}
			var prior ce.Request
			if err = json.Unmarshal(raw, &prior); err != nil {
				return out, err
			}
			if prior.ProductID != productID || prior.VariantID != variant {
				skip(channel, "сохранённая настройка не принадлежит этому варианту")
				continue
			}
			if prior.ProcurementMeasurements {
				skip(channel, "выполняется отдельная сверка размеров")
				continue
			}
			// A persisted link proves that even a historical creation now
			// addresses an existing card. Never revise an uncertain create.
			failedSabyRead := retry && channel == "saby" && status == "failed" && progress.Stage == "hydrate" &&
				!progress.Ambiguous && linked != "" && linked == progress.IDs.ProductID &&
				(prior.Action == "create" || prior.Action == "update") &&
				(prior.SabyID == "" || prior.SabyID == linked) && (prior.ExistingID == "" || prior.ExistingID == linked)
			if retry && progress.Stage == ce.CurrentGalleryCheck {
				skip(channel, "повторите сверку фотографий в карточке")
				continue
			}
			if retry && prior.Action != "update" && !failedSabyRead {
				if linked != "" && progress.IDs.ProductID != linked && progress.IDs.OfferID != linked {
					skip(channel, "связь изменилась; проверьте соответствие карточек")
					continue
				}
				// Resume only the owner's previously saved immutable publication.
				if err = resumeEditorPublication(ctx, tx, variant, channel, status, progress, raw); err != nil {
					return out, err
				}
				out.Queued++
				continue
			}
			finished := status == "created" || status == "synced" || status == "linked" || status == "simulated"
			// A nonterminal creation/link or an ambiguous failure belongs to its
			// original owner operation. Content saving must not restart it.
			if !retry && !finished && (prior.Action != "update" || status == "failed" || status == "needs_attention" || progress.Ambiguous) {
				skip(channel, "предыдущая отправка требует проверки; новые данные сохранены на сайте")
				continue
			}
			if linked == "" || !editorSyncTargetMatches(channel, linked, prior, progress, finished || failedSabyRead) {
				skip(channel, "связь изменилась; владелец должен проверить настройку")
				continue
			}
			base := raw
			preserveGallery := finished || prior.PreserveChannelGallery
			if len(pending) > 0 {
				var next ce.Request
				if json.Unmarshal(pending, &next) != nil || next.ProductID != productID || next.VariantID != variant || next.Action != "update" || next.ExistingID != linked {
					skip(channel, "ожидается изменение связи или настройки владельцем")
					continue
				}
				base = pending
				preserveGallery = next.PreserveChannelGallery
			}
			updated, e := r.editorSyncContent(ctx, tx, base, productID, variant, channel, linked, name, description, attrs, preserveGallery, !finished || len(pending) > 0)
			if e != nil {
				return out, e
			}
			hash := editorPublicationFingerprint(channel, updated)
			// A failed initial read of the confirmed Saby update has made no
			// content write. Retry the current site gallery on the same identity.
			if failedSabyRead && hash != oldHash {
				var next ce.Request
				if err = json.Unmarshal(updated, &next); err != nil {
					return out, err
				}
				if fresh, ok := ce.SabyPublicationRevision(status, prior, next, progress); ok {
					receipt, err := json.Marshal(fresh)
					if err != nil {
						return out, err
					}
					if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=$3,fingerprint=$4,pending_payload=NULL,pending_fingerprint=NULL,progress=$5,status='queued',attempts=0,lease_until=NULL,message='Проверяем актуальные фотографии сайта',next_attempt_at=NOW(),updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel, updated, hash, receipt); err != nil {
						return out, err
					}
					out.Queued++
					continue
				}
			}
			if retry && stoppedContentUpdate(channel, status, priorMessage, raw, progress) {
				if hash == oldHash || sameEditorUpdate(channel, raw, updated) {
					continue
				}
				if status == "needs_attention" || progress.Ambiguous || progress.CreateAttempted {
					if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=$3,pending_fingerprint=$4,updated_at=NOW() WHERE variant_id=$1 AND channel=$2 AND COALESCE(pending_payload->>'packagingOnly','false')<>'true' AND COALESCE(pending_payload->>'procurementMeasurements','false')<>'true'`, variant, channel, updated, hash); err != nil {
						return out, err
					}
					skip(channel, "предыдущая отправка требует проверки, правки сохранены на сайте")
					continue
				}
				retry = false
			}
			if retry {
				if err = resumeEditorPublication(ctx, tx, variant, channel, status, progress, raw); err != nil {
					return out, err
				}
				out.Queued++
				status = "queued"
			}
			if len(pending) == 0 && (hash == oldHash || status == "synced" && sameEditorUpdate(channel, raw, updated)) {
				continue
			}
			if len(pending) > 0 && hash == editorPublicationFingerprint(channel, pending) {
				continue
			}
			if status == "processing" || status == "queued" {
				_, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=$3,pending_fingerprint=$4,updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel, updated, hash)
			} else {
				next := ce.Request{Action: "update", ExistingID: linked, ProductID: productID, VariantID: variant}
				progressRaw, _ := json.Marshal(ce.Progress{SitePhotos: ce.CarrySitePhotos(channel, status, prior, next, progress)})
				_, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=$3,fingerprint=$4,pending_payload=NULL,pending_fingerprint=NULL,progress=$5,status='prepared',message='Сохранённый контент ожидает обновления',next_attempt_at=NOW(),updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, variant, channel, updated, hash, progressRaw)
			}
			if err != nil {
				return out, err
			}
			if !retry {
				out.Queued++
			}
		}
	}
	if err = insertAudit(ctx, tx, actor, "catalog.editor.sync-existing", "product", fmt.Sprint(productID), nil, out); err != nil {
		return out, err
	}
	return out, nil
}

func editorSyncTargetMatches(channel, linked string, request ce.Request, progress ce.Progress, finished bool) bool {
	if request.Action == "update" {
		return request.ExistingID == linked
	}
	if !finished {
		return false
	}
	if channel == "ozon" || channel == "flowwow" {
		return progress.IDs.OfferID == linked
	}
	return progress.IDs.ProductID == linked
}

func (r *PostgresRepository) editorSyncContent(ctx context.Context, tx pgx.Tx, raw []byte, productID, variant int64, channel, linked, name, description string, attrs map[string]any, preserveGallery, carryTextIntent bool) ([]byte, error) {
	if err := tx.QueryRow(ctx, `SELECT COALESCE(content_overrides->>'name',$2),COALESCE(content_overrides->>'description',$3) FROM product_variants WHERE id=$1 AND product_id=$4`, variant, name, description, productID).Scan(&name, &description); err != nil {
		return nil, err
	}
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, err
	}
	oldName, oldDescription := payload["name"], payload["description"]
	if channel != "saby" {
		var previous ce.Request
		if err := json.Unmarshal(raw, &previous); err != nil {
			return nil, err
		}
		editorSiteTextIntent(payload, previous, name, description, carryTextIntent)
	}
	payload["action"], payload["existingId"] = "update", linked
	// A completed repair authorizes only its original resolve operation. A
	// later content-only save targets the newly confirmed binding.
	if channel == "wb" {
		if config, ok := payload["channel"].(map[string]any); ok && config["staleLinkId"] != nil {
			delete(config, "staleLinkId")
			delete(config, "replaceLink")
			delete(config, "existingId")
		}
	}
	payload["attributes"], payload["name"], payload["description"] = attrs, name, description
	if channel == "saby" {
		payload["name"] = editorSabyName(name, attrs)
		payload["sabyId"] = linked
		parts, err := snapshotSabyBundle(ctx, tx, variant, r.editorPublicationMode)
		if err != nil {
			return nil, err
		}
		delete(payload, "sabyBundle")
		if len(parts) > 0 {
			var price int64
			if err := tx.QueryRow(ctx, "SELECT base_price_minor FROM product_variants WHERE id=$1", variant).Scan(&price); err != nil {
				return nil, err
			}
			payload["sabyBundle"] = parts
			payload["priceMinor"] = price
		}
	}
	// Explicit vendor copy remains an override. Previously inherited copy
	// follows the site's saved content without changing vendor configuration.
	if m, ok := payload["marketplace"].(map[string]any); ok && channel != "saby" {
		if m["name"] == oldName {
			m["name"] = name
		}
		if m["description"] == oldDescription {
			m["description"] = description
		}
	}
	images := []string{}
	var err error
	config, _ := payload["channel"].(map[string]any)
	if channel == "saby" {
		images, err = editorSitePhotos(ctx, tx, productID, variant, r.editorSiteURL, 0)
		if err != nil {
			return nil, err
		}
		if config == nil {
			config = make(map[string]any)
			payload["channel"] = config
		}
		config["gallery"] = images
		delete(payload, "preserveChannelGallery")
	} else if _, explicit := config["gallery"].([]any); explicit {
		var stored ce.Request
		if err := json.Unmarshal(raw, &stored); err != nil {
			return nil, err
		}
		images = *stored.Channel.Gallery
		if preserveGallery {
			payload["preserveChannelGallery"] = true
		}
	} else if channel == "flowwow" {
		images, err = editorFlowwowGallery(ctx, tx, productID, variant)
		if err != nil {
			return nil, err
		}
	} else {
		seen := map[string]bool{}
		rows, err := tx.Query(ctx, `SELECT COALESCE(m.large_url,p.object_key) FROM product_media p LEFT JOIN media_mirror m ON m.source_url=p.object_key WHERE p.product_id=$1 AND (p.variant_id=$2 OR p.variant_id IS NULL) ORDER BY (p.variant_id IS NULL AND p.is_primary<>0) DESC,p.is_primary DESC,p.sort_order,p.id`, productID, variant)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var image string
			if err = rows.Scan(&image); err != nil {
				rows.Close()
				return nil, err
			}
			if (strings.HasPrefix(image, "https://") || strings.HasPrefix(image, "http://")) && !editorVideoURL(image) && !seen[image] {
				images = append(images, image)
				seen[image] = true
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if excludesSiteCover(channel) {
		_, cover, err := editorSitePhotosWithCover(ctx, tx, productID, variant, r.editorSiteURL, 1)
		if err != nil {
			return nil, err
		}
		images = withoutSiteCover(images, cover)
		if channel == "ozon" {
			images = ce.OzonPhotos(images)
		}
		if len(images) == 0 {
			delete(config, "gallery")
			delete(config, "galleryBase")
			payload["preserveChannelGallery"] = true
		} else if _, explicit := config["gallery"]; explicit {
			config["gallery"] = images
		}
	}
	payload["images"] = images
	if channel != "saby" {
		var season string
		var length, width, height, weight float64
		err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key='cdek.packaging_season'),'summer'),COALESCE(shipping_package_dimension($1,'package_length_cm'),0),COALESCE(shipping_package_dimension($1,'package_width_cm'),0),COALESCE(shipping_package_dimension($1,'package_height_cm'),0),COALESCE(variant_numeric_attribute($1,'package_weight_grams'),0)`, variant).Scan(&season, &length, &width, &height, &weight)
		if err != nil {
			return nil, err
		}
		payload["packaging"] = ce.Packaging{Season: season, Length: length, Width: width, Height: height, Weight: weight}
	}
	return json.Marshal(payload)
}

// These flags describe a change to the inherited site text for this publication,
// independently of the persistent per-channel overrides. Carry unconfirmed edits
// into replacement snapshots when another field changes before dispatch.
func editorSiteTextIntent(payload map[string]any, previous ce.Request, name, description string, carry bool) {
	delete(payload, "applySiteName")
	delete(payload, "applySiteDescription")
	if previous.Name != name || carry && previous.ApplySiteName {
		payload["applySiteName"] = true
	}
	if previous.Description != description || carry && previous.ApplySiteDescription {
		payload["applySiteDescription"] = true
	}
}
