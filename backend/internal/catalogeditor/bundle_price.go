package catalogeditor

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Only a successful kit publication authorizes following component prices.
// Keep the marker while a content or price operation is being reconciled.
func queueBundlePriceChanges(ctx context.Context, pool *pgxpool.Pool, mode string) error {
	_, err := pool.Exec(ctx, `WITH candidates AS MATERIALIZED (
 SELECT d.variant_id,v.product_id,v.base_price_minor AS price,v.saby_id,n.code,
 j.payload->'sabyBundle' AS parts,j.progress#>>'{ids,uuid}' AS uuid
 FROM variant_bundle_price_changes d
 JOIN product_variants v ON v.id=d.variant_id AND v.bundle_discount IS NOT NULL AND v.archived_at IS NULL AND v.is_active<>0
 JOIN catalog_editor_publications j ON j.variant_id=v.id AND j.channel='saby' AND j.execution_mode=$1
 AND (j.status IN ('synced','created') OR (j.status='needs_attention' AND j.progress->>'stage'='kit-price-readback'))
 AND j.pending_payload IS NULL AND j.payload ? 'sabyBundle'
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 AND n.code=j.progress#>>'{ids,offerId}' AND n.saby_id=j.progress#>>'{ids,productId}'
 WHERE v.base_price_minor>0 AND NOT EXISTS (
 SELECT 1 FROM catalog_editor_price_publications p WHERE p.target_id=n.code AND p.channel='saby'
 AND p.execution_mode=$1 AND p.status IN ('queued','processing','needs_attention'))
 ORDER BY d.variant_id LIMIT 16 FOR UPDATE OF d SKIP LOCKED
 ), requests AS (
 SELECT *,jsonb_build_object('action','price','productId',product_id,'variantId',variant_id,
 'sabyId',saby_id,'sabyUUID',uuid,'sabyBundle',parts,'priceMinor',price,
 'price',jsonb_build_object('targetId',code,'priceMinor',price,'afterContent',true)) AS body FROM candidates
 ), queued AS (
 INSERT INTO catalog_editor_price_publications(product_id,variant_id,channel,target_id,expected_site_price_minor,
 price_minor,payload,fingerprint,price_origin,status,execution_mode,approved_at)
 SELECT product_id,variant_id,'saby',code,price,price,body,encode(sha256(convert_to(body::text,'UTF8')),'hex'),
 'explicit','queued',$1,now() FROM requests ON CONFLICT DO NOTHING RETURNING variant_id
 ) DELETE FROM variant_bundle_price_changes d USING queued q WHERE d.variant_id=q.variant_id`, mode)
	return err
}
