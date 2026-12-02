package admin

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
)

// Plans belong to immutable variants. Combining their parent product must not
// discard the source variants' channel categories, attributes or identities.
func moveMergedEditorPlan(ctx context.Context, tx pgx.Tx, target, source int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config)
  SELECT $1,jsonb_build_object('variants',COALESCE(config->'variants','[]'::jsonb)) FROM catalog_editor_plans WHERE product_id=$2
  ON CONFLICT(product_id) DO UPDATE SET config=jsonb_set(catalog_editor_plans.config,'{variants}',COALESCE(catalog_editor_plans.config->'variants','[]'::jsonb)||(EXCLUDED.config->'variants')),updated_at=NOW()`, target, source)
	return err
}

func recordVariantMergeRevision(ctx context.Context, tx pgx.Tx, productID int64, actor Actor) error {
	_, err := tx.Exec(ctx, `INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role,site_saved_at,prepared)
 VALUES($1,gen_random_uuid(),$2,$3,clock_timestamp(),TRUE)`, productID, actor.CustomerID, actor.Role)
	return err
}

// Both products survive. Move only records owned by this variant. The shared
// preflight rejects unscoped source media and identifiers before this point.
func transferPublishedVariant(ctx context.Context, tx pgx.Tx, target, source, variant int64) error {
	for _, stmt := range []string{
		`UPDATE products SET saby_fields=array_append(saby_fields,'stock') WHERE id=$1 AND NOT ('stock'=ANY(saby_fields)) AND EXISTS(SELECT 1 FROM products JOIN product_variants ON product_variants.product_id=products.id WHERE products.id=$2 AND product_variants.id=$3 AND 'stock'=ANY(saby_fields))`,
		`UPDATE product_variants SET product_id=$1,updated_at=NOW() WHERE product_id=$2 AND id=$3`,
		`UPDATE product_external_ids SET product_id=$1,updated_at=NOW() WHERE product_id=$2 AND variant_id=$3`,
		`UPDATE order_items SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`UPDATE product_reviews SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`INSERT INTO catalog_supplementary_media(product_id,object_key,reason,created_at)
    SELECT $1,s.object_key,s.reason,s.created_at FROM catalog_supplementary_media s
    WHERE s.product_id=$2 AND EXISTS(SELECT 1 FROM product_media m WHERE m.product_id=$2 AND m.variant_id=$3 AND m.object_key=s.object_key)
    ON CONFLICT DO NOTHING`,
		`UPDATE product_media SET product_id=$1 WHERE product_id=$2 AND variant_id=$3`,
		`INSERT INTO catalog_editor_plans(product_id,config)
    SELECT $1,jsonb_build_object('variants',jsonb_agg(v)) FROM catalog_editor_plans,
      LATERAL jsonb_array_elements(config->'variants') v WHERE product_id=$2 AND v->>'variantId'=$3::bigint::text
    HAVING count(*)>0 ON CONFLICT(product_id) DO UPDATE SET config=jsonb_set(catalog_editor_plans.config,'{variants}',
      COALESCE(catalog_editor_plans.config->'variants','[]'::jsonb)||(EXCLUDED.config->'variants')),updated_at=NOW()`,
	} {
		if _, err := tx.Exec(ctx, stmt, target, source, variant); err != nil {
			return err
		}
	}
	return removeEditorPlanVariant(ctx, tx, source, variant)
}
func removeEditorPlanVariant(ctx context.Context, tx pgx.Tx, source, variant int64) error {
	_, err := tx.Exec(ctx, `UPDATE catalog_editor_plans SET config=jsonb_set(config,'{variants}',COALESCE(
   (SELECT jsonb_agg(v ORDER BY n) FROM jsonb_array_elements(config->'variants') WITH ORDINALITY AS rows(v,n)
    WHERE v->>'variantId' IS DISTINCT FROM $2::bigint::text),'[]'::jsonb)),updated_at=NOW() WHERE product_id=$1`, source, variant)
	return err
}

// A placeholder may only be removed when every variant reference is accounted
// for, including tables with ON DELETE CASCADE. New tables are checked too.
func checkEmptyReplacement(ctx context.Context, tx pgx.Tx, variant int64) error {
	var used bool
	if err := tx.QueryRow(ctx, `SELECT saby_id IS NOT NULL AND saby_id<>'' OR archived_at IS NOT NULL
 OR EXISTS(SELECT 1 FROM inventory WHERE variant_id=$1 AND (available_qty<>0 OR reserved_qty<>0))
 OR EXISTS(SELECT 1 FROM catalog_external_operation_history WHERE variant_id=$1)
 FROM product_variants WHERE id=$1`, variant).Scan(&used); err != nil {
		return err
	}
	if used {
		return fmt.Errorf("%w: у выбранного варианта есть связь, остаток или история", ErrInvalidInput)
	}
	rows, err := tx.Query(ctx, `SELECT n.nspname,c.relname,a.attname FROM pg_constraint fk JOIN pg_class c ON c.oid=fk.conrelid
 JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum=fk.conkey[1]
 WHERE fk.contype='f' AND fk.confrelid='product_variants'::regclass AND fk.conrelid<>'inventory'::regclass`)
	if err != nil {
		return err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Schema, Table, Column string }])
	if err != nil {
		return err
	}
	for _, r := range refs {
		stmt := fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE %s=$1)", pgx.Identifier{r.Schema, r.Table}.Sanitize(), pgx.Identifier{r.Column}.Sanitize())
		if err = tx.QueryRow(ctx, stmt, variant).Scan(&used); err != nil {
			return err
		}
		if used {
			return fmt.Errorf("%w: вариант уже содержит данные (%s); сохраните обе позиции и сверьте их связи", ErrInvalidInput, r.Table)
		}
	}
	return nil
}
