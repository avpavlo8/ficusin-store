package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
	"reflect"
)

func (r *PostgresRepository) reconciliationInput(ctx context.Context, tx pgx.Tx, product, variant int64, ch string) (ce.ReconcileInput, error) {
	in := ce.ReconcileInput{Channel: ch, Mode: r.editorPublicationMode}
	var name, desc, sku, sabyID string
	var attrs map[string]any
	err := tx.QueryRow(ctx, `SELECT p.name,p.description,v.sku,COALESCE(v.saby_id,''),COALESCE((SELECT jsonb_object_agg(d.code,a.value) FROM variant_attribute_values a JOIN attribute_definitions d ON d.id=a.attribute_id WHERE a.variant_id=v.id),'{}'::jsonb) FROM products p JOIN product_variants v ON p.id=v.product_id WHERE p.id=$1 AND v.id=$2 AND v.archived_at IS NULL`, product, variant).Scan(&name, &desc, &sku, &sabyID, &attrs)
	if err != nil {
		return in, err
	}
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT config FROM (SELECT config,updated_at AS t FROM catalog_editor_plans WHERE product_id=$1 UNION ALL SELECT config,queued_at FROM catalog_editor_sync_jobs WHERE product_id=$1 AND command_digest IS NOT NULL AND queued_at IS NOT NULL AND config IS NOT NULL) s ORDER BY t DESC LIMIT 1`, product).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return in, err
	}
	var plan EditorPlan
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &plan); err != nil {
			return in, err
		}
	}
	var v EditorVariantPlan
	for _, row := range plan.Variants {
		if row.VariantID == variant {
			v = row
			break
		}
	}
	links, err := editorLinkedChannels(ctx, tx, variant, in.Mode)
	if err != nil {
		return in, err
	}
	in.Link = links[ch]
	var progress ce.Progress
	var previous ce.Request
	err = tx.QueryRow(ctx, `SELECT payload,progress,status FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3`, variant, ch, in.Mode).Scan(&previous, &progress, &in.Status)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return in, err
	}
	if ch != "saby" {
		var bound string
		e := tx.QueryRow(ctx, `SELECT remote_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3`, variant, ch, in.Mode).Scan(&bound)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return in, e
		}
		in.BoundID = bound
	}
	if ch == "saby" {
		in.Link = sabyID
	}
	if in.Link == "" || in.Link == "!ambiguous" {
		return in, fmt.Errorf("%w: отсутствует однозначная связь варианта с площадкой", ErrInvalidInput)
	}
	channel := v.Marketplace.WB
	switch ch {
	case "ozon":
		channel = v.Marketplace.Ozon
	case "flowwow":
		channel = v.Flowwow
	}
	in.Request = ce.Request{ProductID: product, VariantID: variant, SKU: sku, Saby: v.Saby, SabyID: sabyID, Channel: channel, Marketplace: v.Marketplace, SavedContent: true}
	// Only use ownership evidence from the very same external card.
	if previous.ExistingID == in.Link || progress.IDs.ProductID == in.Link || progress.IDs.OfferID == in.Link {
		in.Baseline = progress.SitePhotos
		if in.Baseline == nil {
			in.Baseline = previous.GalleryBefore
		}
		if in.BoundID == "" {
			in.BoundID = progress.IDs.ProductID
		}
	}
	if ch == "saby" {
		if in.Request.Saby.ExistingCode == "" {
			if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT code FROM saby_nomenclature WHERE saby_id=$1 AND missing_since IS NULL),'')`, sabyID).Scan(&in.Request.Saby.ExistingCode); err != nil {
				return in, err
			}
		}
		in.Request.SabyUUID = previous.SabyUUID
	}
	data, err := json.Marshal(in.Request)
	if err != nil {
		return in, err
	}
	data, err = editorSyncContent(ctx, tx, data, product, variant, ch, in.Link, name, desc, attrs)
	if err != nil {
		return in, err
	}
	if err = json.Unmarshal(data, &in.Request); err != nil {
		return in, err
	}
	err = tx.QueryRow(ctx, "SELECT COALESCE((SELECT save_id::text FROM ("+latestEditorSiteSave+") s),'')", product).Scan(&in.Revision)
	return in, err
}

func (r *PostgresRepository) ReadReconciliation(ctx context.Context, p, v int64, ch string) (ce.ReconcileInput, error) {
	tx, e := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return ce.ReconcileInput{}, e
	}
	defer tx.Rollback(ctx)
	return r.reconciliationInput(ctx, tx, p, v, ch)
}

// Reserve a single reviewed operation before contacting a write API. A lost
// response must never turn a second click into a second external write.
func (r *PostgresRepository) ReserveFieldRepair(ctx context.Context, actor Actor, in ce.ReconcileInput, ids ce.RemoteIDs, token, field, action, actual string) error {
	if !Can(actor.Role, PermissionProductsManage) {
		return ErrForbidden
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	p, v := in.Request.ProductID, in.Request.VariantID
	var id int64
	if err = tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", p).Scan(&id); err != nil {
		return err
	}
	current, err := r.reconciliationInput(ctx, tx, p, v, in.Channel)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(in, current) {
		return ErrEditorSiteSaveChanged
	}
	occupied, err := ce.RemoteCardOccupied(ctx, tx, v, in.Channel, in.Mode, ids)
	if err != nil {
		return err
	}
	if occupied {
		return fmt.Errorf("%w: эта карточка площадки закреплена за другим размером. Проверьте владельца связи перед исправлением", ErrInvalidInput)
	}
	var busy bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_sync_jobs WHERE product_id=$1 AND ((queued_at IS NOT NULL AND NOT prepared) OR site_save_started_at>now()-interval '10 minutes'))
 OR EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$2 AND channel=$3 AND (status IN ('queued','prepared','processing') OR COALESCE(pending_fingerprint,'')<>''))
 OR EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=$2 AND channel=$3 AND status IN ('queued','processing','needs_attention'))
 OR EXISTS(SELECT 1 FROM editor_field_repairs WHERE variant_id=$2 AND channel=$3 AND outcome='sending' AND created_at>now()-interval '2 minutes')`, p, v, in.Channel).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return ErrEditorSiteSaveBusy
	}
	tag, err := tx.Exec(ctx, `INSERT INTO editor_field_repairs(token,variant_id,channel,field,actor_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, token, v, in.Channel, field, actor.CustomerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: эта операция уже зарегистрирована. Сверьте результат на площадке", ErrInvalidInput)
	}
	if action == "adopt" {
		if in.Channel != "wb" && in.Channel != "ozon" && in.Channel != "flowwow" || field != "article" && field != "description" {
			return ErrInvalidInput
		}
		if err = adoptEditorField(ctx, tx, in, field, actual); err != nil {
			return err
		}
		if err = recordVariantMergeRevision(ctx, tx, p, actor); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE editor_field_repairs SET outcome='local' WHERE token=$1", token); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func adoptEditorField(ctx context.Context, tx pgx.Tx, in ce.ReconcileInput, field, value string) error {
	var config map[string]any
	err := tx.QueryRow(ctx, `SELECT config FROM (SELECT config,updated_at AS t FROM catalog_editor_plans WHERE product_id=$1 UNION ALL SELECT config,queued_at FROM catalog_editor_sync_jobs WHERE product_id=$1 AND command_digest IS NOT NULL AND queued_at IS NOT NULL AND config IS NOT NULL) s ORDER BY t DESC LIMIT 1`, in.Request.ProductID).Scan(&config)
	if err != nil {
		return err
	}
	rows, _ := config["variants"].([]any)
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if fmt.Sprint(row["variantId"]) != fmt.Sprint(in.Request.VariantID) {
			continue
		}
		parent := row
		if in.Channel != "flowwow" {
			parent, _ = row["marketplace"].(map[string]any)
		}
		ch, _ := parent[in.Channel].(map[string]any)
		if ch == nil {
			return fmt.Errorf("%w: сначала настройте поля площадки", ErrInvalidInput)
		}
		if field == "article" {
			ch["article"] = value
		} else {
			content, _ := ch["content"].(map[string]any)
			if content == nil {
				m := in.Request.Marketplace
				name := m.Name
				if name == "" || in.Channel == "flowwow" {
					name = in.Request.Name
				}
				content = map[string]any{"name": name, "brand": m.Brand, "brandId": m.BrandID, "model": m.Model, "units": m.Units, "tnved": m.TNVED, "tnvedId": m.TNVEDID}
				ch["content"] = content
			}
			content["description"] = value
		}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config,updated_at) VALUES($1,$2,clock_timestamp()) ON CONFLICT(product_id) DO UPDATE SET config=EXCLUDED.config,updated_at=EXCLUDED.updated_at`, in.Request.ProductID, config)
		return err
	}
	return fmt.Errorf("%w: в сохранённой конфигурации отсутствует вариант", ErrInvalidInput)
}
func (r *PostgresRepository) FinishFieldRepair(ctx context.Context, token, outcome, message string) error {
	_, e := r.pool.Exec(ctx, "UPDATE editor_field_repairs SET outcome=$2,message=$3 WHERE token=$1", token, outcome, message)
	return e
}
