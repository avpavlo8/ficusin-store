package admin

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type DetachVariantRequest struct {
	ProductID int64 `json:"productId"`
	VariantID int64 `json:"variantId"`
	Revision  int64 `json:"revision"`
}

// Only the local parent gets a new identity. In particular, createProduct
// would allocate a second SKU, and CommitEditor would enqueue external writes.
func (r *PostgresRepository) DetachVariant(ctx context.Context, actor Actor, in DetachVariantRequest) (int64, error) {
	if !Can(actor.Role, PermissionProductsManage) {
		return 0, ErrForbidden
	}
	src, v := in.ProductID, in.VariantID
	if src <= 0 || v <= 0 || in.Revision < 0 {
		return 0, fmt.Errorf("%w: Выберите сохранённый вариант.", ErrInvalidInput)
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var rev int64
	var status string
	if err = tx.QueryRow(ctx, "SELECT editor_revision,status FROM products WHERE id=$1 FOR UPDATE", src).Scan(&rev, &status); err != nil {
		return 0, err
	}
	if rev != in.Revision {
		return 0, ErrEditorConflict
	}
	if status == "archived" {
		return 0, fmt.Errorf("%w: Восстановите карточку из архива.", ErrInvalidInput)
	}
	var name, sku string
	if err = tx.QueryRow(ctx, `SELECT coalesce(nullif(v.content_overrides->>'name',''),p.name),v.sku
 FROM product_variants v JOIN products p ON p.id=v.product_id
 WHERE v.product_id=$1 AND v.id=$2 AND v.archived_at IS NULL FOR UPDATE OF v`, src, v).Scan(&name, &sku); err != nil {
		return 0, err
	}
	var sibling, ambiguous, busy bool
	err = tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM product_variants WHERE product_id=$1 AND id<>$2 AND archived_at IS NULL),
 EXISTS(SELECT 1 FROM product_external_ids WHERE product_id=$1 AND variant_id IS NULL AND status IN('active','legacy'))
 OR EXISTS(SELECT 1 FROM products p WHERE p.id=$1 AND NULLIF(p.saby_id,'') IS NOT NULL AND NOT EXISTS(
 SELECT 1 FROM canonical_product_directory d WHERE d.product_id=p.id AND d.saby_id=p.saby_id)),
 EXISTS(SELECT 1 FROM catalog_editor_publications WHERE variant_id=$2 AND
 (status IN('prepared','queued','processing','needs_attention') OR pending_payload IS NOT NULL OR progress->>'ambiguous'='true'))
 OR EXISTS(SELECT 1 FROM catalog_editor_price_publications WHERE variant_id=$2 AND status IN('queued','processing','needs_attention'))
 OR EXISTS(SELECT 1 FROM catalog_editor_sync_jobs WHERE product_id=$1 AND NOT prepared AND queued_at IS NOT NULL)`, src, v).Scan(&sibling, &ambiguous, &busy)
	if err != nil {
		return 0, err
	}
	if !sibling {
		return 0, fmt.Errorf("%w: В исходной карточке должен остаться хотя бы один вариант.", ErrInvalidInput)
	}
	if ambiguous {
		return 0, fmt.Errorf("%w: У карточки есть внешняя связь без указания варианта. Сначала уточните привязку.", ErrInvalidInput)
	}
	if busy {
		return 0, fmt.Errorf("%w: Дождитесь завершения обмена или устраните ошибку обмена выбранного варианта.", ErrInvalidInput)
	}

	slug, err := freeSlug(ctx, tx, name+"-"+sku)
	if err != nil {
		return 0, err
	}
	var target int64
	err = tx.QueryRow(ctx, `INSERT INTO products(name,slug,latin_name,short_description,description,care_instructions,search_text,status,
 is_featured,catalog_section,plant_kind,light_level,watering,height_class,care_level,placement,pet_safety,growth_habit,category_id,
 saby_fields,plant_passport,important_warnings,humidity,toxicity)
 SELECT $2,$3,latin_name,short_description,description,care_instructions,concat_ws(' ',$2::text,latin_name),status,
 is_featured,catalog_section,plant_kind,light_level,watering,height_class,care_level,placement,pet_safety,growth_habit,category_id,
 saby_fields,plant_passport,important_warnings,humidity,toxicity FROM products WHERE id=$1 RETURNING id`, src, name, slug).Scan(&target)
	if err != nil {
		return 0, err
	}
	// Common media references and collections remain available to both cards.
	// Variant overrides, inventory, bundles and marketplace receipts stay on v.
	for _, q := range []string{
		`INSERT INTO product_attribute_values(product_id,attribute_id,value,source)
 SELECT $1,attribute_id,value,source FROM product_attribute_values WHERE product_id=$2
 ON CONFLICT(product_id,attribute_id) DO UPDATE SET value=excluded.value,source=excluded.source`,
		`INSERT INTO collection_products(collection_id,product_id,sort_order) SELECT collection_id,$1,sort_order FROM collection_products WHERE product_id=$2`,
		`INSERT INTO product_media(product_id,object_key,alt_text,sort_order,is_primary) SELECT $1,object_key,alt_text,sort_order,is_primary FROM product_media WHERE product_id=$2 AND variant_id IS NULL ORDER BY id`,
		`INSERT INTO catalog_supplementary_media(product_id,object_key,reason,created_at)
 SELECT $1,s.object_key,s.reason,s.created_at FROM catalog_supplementary_media s WHERE s.product_id=$2
 AND EXISTS(SELECT 1 FROM product_media m WHERE m.product_id=$1 AND m.object_key=s.object_key) ON CONFLICT DO NOTHING`,
	} {
		if _, err = tx.Exec(ctx, q, target, src); err != nil {
			return 0, err
		}
	}
	if err = transferPublishedVariant(ctx, tx, target, src, v); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE product_variants SET content_overrides=content_overrides-'name' WHERE id=$1 AND content_overrides ? 'name'`, v); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE products p SET saby_id=NULL,updated_at=now() WHERE p.id=$1 AND p.saby_id=(SELECT saby_id FROM canonical_product_directory WHERE variant_id=$2)`, src, v); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE products SET saby_id=NULLIF((SELECT saby_id FROM canonical_product_directory WHERE variant_id=$2),'') WHERE id=$1`, target, v); err != nil {
		return 0, err
	}
	if err = detachPublicationOwner(ctx, tx, target, v); err != nil {
		return 0, err
	}
	if err = insertAudit(ctx, tx, actor, "product.variant.detach", "product", fmt.Sprint(src), nil, map[string]any{"variantId": v, "newProductId": target, "sku": sku}); err != nil {
		return 0, err
	}
	return target, tx.Commit(ctx)
}

// Rebind the current editor configuration without scheduling any jobs or
// touching remote IDs, price approvals, native receipts or their status.
func detachPublicationOwner(ctx context.Context, tx pgx.Tx, target, v int64) error {
	rows, err := tx.Query(ctx, `SELECT channel,jsonb_set(payload,'{productId}',to_jsonb($2::bigint)) FROM catalog_editor_publications WHERE variant_id=$1 FOR UPDATE`, v, target)
	if err != nil {
		return err
	}
	type binding struct {
		channel string
		raw     []byte
	}
	bindings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (binding, error) {
		var b binding
		e := row.Scan(&b.channel, &b.raw)
		return b, e
	})
	if err != nil {
		return err
	}
	for _, b := range bindings {
		if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET payload=$3,fingerprint=$4 WHERE variant_id=$1 AND channel=$2`, v, b.channel, b.raw, editorPublicationFingerprint(b.channel, b.raw)); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE catalog_editor_price_publications SET product_id=$2,
 payload=jsonb_set(payload,'{productId}',to_jsonb($2::bigint)),
 fingerprint=encode(sha256(convert_to(jsonb_set(payload,'{productId}',to_jsonb($2::bigint))::text,'UTF8')),'hex')
 WHERE variant_id=$1 AND status='draft' AND approved_at IS NULL`, v, target)
	return err
}
