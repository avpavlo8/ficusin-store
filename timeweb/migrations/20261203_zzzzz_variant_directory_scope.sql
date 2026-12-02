-- A product-level integration identity belongs to a size only when it is the sole current variant.
CREATE OR REPLACE VIEW canonical_product_directory AS
SELECT
  variant.id AS variant_id,
  variant.product_id,
  variant.sku AS internal_sku,
  variant.sku AS display_sku,
  COALESCE(saby_code.external_id, nomenclature.code, '') AS master_code,
  COALESCE(saby_id.external_id, variant.saby_id, CASE WHEN ownership.only_size THEN product.saby_id END, '') AS saby_id,
  product.name,
  variant.label,
  product.status AS product_status,
  variant.is_active <> 0 AND variant.archived_at IS NULL AS active,
  COALESCE(wb.vendor_codes, ARRAY[]::TEXT[]) AS wb_articles,
  COALESCE(wb.legacy_vendor_codes, ARRAY[]::TEXT[]) AS wb_legacy_articles,
  COALESCE(wb.technical_ids, ARRAY[]::TEXT[]) AS wb_nm_ids,
  COALESCE(ozon.offer_ids, ARRAY[]::TEXT[]) AS ozon_articles,
  COALESCE(ozon.legacy_offer_ids, ARRAY[]::TEXT[]) AS ozon_legacy_articles
FROM product_variants variant
JOIN products product ON product.id = variant.product_id
CROSS JOIN LATERAL (
 SELECT variant.archived_at IS NULL AND NOT EXISTS (
   SELECT 1 FROM product_variants sibling WHERE sibling.product_id=variant.product_id AND sibling.id<>variant.id AND sibling.archived_at IS NULL
 ) AS only_size
) ownership
LEFT JOIN LATERAL (
  SELECT external_id FROM product_external_ids
  WHERE product_id = product.id AND (variant_id = variant.id OR variant_id IS NULL AND ownership.only_size)
    AND provider = 'saby' AND id_type = 'code'
    AND status IN ('active', 'legacy')
  ORDER BY (variant_id = variant.id) DESC NULLS LAST, (status = 'active') DESC,
    is_primary DESC, updated_at DESC LIMIT 1
) saby_code ON TRUE
LEFT JOIN LATERAL (
  SELECT external_id FROM product_external_ids
  WHERE product_id = product.id AND (variant_id = variant.id OR variant_id IS NULL AND ownership.only_size)
    AND provider = 'saby' AND id_type = 'id'
    AND status IN ('active', 'legacy')
  ORDER BY (variant_id = variant.id) DESC NULLS LAST, (status = 'active') DESC,
    is_primary DESC, updated_at DESC LIMIT 1
) saby_id ON TRUE
LEFT JOIN saby_nomenclature nomenclature
  ON nomenclature.saby_id = COALESCE(saby_id.external_id, variant.saby_id, CASE WHEN ownership.only_size THEN product.saby_id END)
LEFT JOIN LATERAL (
  SELECT
    ARRAY_AGG(external_id ORDER BY is_primary DESC, (status = 'active') DESC, updated_at DESC)
      FILTER (WHERE id_type = 'vendor_code' AND status='active') AS vendor_codes,
    ARRAY_AGG(external_id ORDER BY updated_at DESC)
      FILTER (WHERE id_type = 'vendor_code' AND status='legacy') AS legacy_vendor_codes,
    ARRAY_AGG(external_id ORDER BY is_primary DESC, (status = 'active') DESC, updated_at DESC)
      FILTER (WHERE id_type IN ('sku', 'nm_id') AND status='active') AS technical_ids
  FROM product_external_ids
  WHERE variant_id = variant.id AND provider = 'wildberries'
    AND status IN ('active', 'legacy')
) wb ON TRUE
LEFT JOIN LATERAL (
  SELECT ARRAY_AGG(external_id ORDER BY is_primary DESC,updated_at DESC)
      FILTER(WHERE status='active') AS offer_ids,
    ARRAY_AGG(external_id ORDER BY updated_at DESC)
      FILTER(WHERE status='legacy') AS legacy_offer_ids
  FROM product_external_ids
  WHERE variant_id = variant.id AND provider = 'ozon'
    AND id_type = 'offer_id' AND status IN ('active', 'legacy')
) ozon ON TRUE;
