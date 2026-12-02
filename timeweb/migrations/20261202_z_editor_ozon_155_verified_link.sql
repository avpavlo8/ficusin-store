-- Restore the verified link for the D11 Boston Blondie variant. The editor
-- prefers this receipt to historical offers imported from procurement.
INSERT INTO catalog_editor_remote_links AS existing
  (variant_id, channel, execution_mode, remote_id, offer_id, sku)
SELECT v.id, 'ozon', 'live', '2751939120', 'нефролепис Бостон Блонди', '2880196002'
FROM product_variants v JOIN products p ON p.id = v.product_id
JOIN canonical_product_directory d ON d.variant_id = v.id
WHERE v.id = 155 AND p.id = 155 AND p.name = 'Нефролепис Бостон Блонди'
  AND v.label = 'D11' AND v.sku = '155'
  AND d.ozon_articles = ARRAY['нефролепис бостон блонди']::TEXT[]
  AND NOT EXISTS (
    SELECT 1 FROM product_external_ids
    WHERE provider = 'ozon' AND id_type = 'offer_id'
      AND external_id = 'нефролепис Бостон Блонди' AND variant_id IS DISTINCT FROM v.id
  )
  AND NOT EXISTS (
    SELECT 1 FROM catalog_editor_remote_links
    WHERE channel = 'ozon' AND execution_mode = 'live' AND variant_id <> v.id
      AND (remote_id = '2751939120' OR offer_id = 'нефролепис Бостон Блонди' OR sku = '2880196002')
  )
ON CONFLICT (variant_id, channel, execution_mode) DO UPDATE
SET offer_id = EXCLUDED.offer_id, sku = EXCLUDED.sku, verified_at = NOW()
WHERE existing.remote_id = EXCLUDED.remote_id AND existing.sku IN ('', EXCLUDED.sku)
  AND existing.offer_id = 'нефролепис бостон блонди';
