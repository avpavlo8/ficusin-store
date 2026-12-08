-- Older editors could keep the site cover solely in the default size's gallery.
-- Prefer an existing product image, then the default size's first visible photo.
WITH default_sizes AS (
    SELECT DISTINCT ON (v.product_id) v.product_id, v.id, v.site_gallery_explicit
    FROM product_variants v
    WHERE v.archived_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)
    ORDER BY v.product_id, v.is_active DESC, v.id
), candidates AS (
    SELECT DISTINCT ON (m.product_id) m.product_id, m.id, m.variant_id, m.object_key, m.alt_text
    FROM product_media m
    JOIN default_sizes v ON v.product_id=m.product_id
    LEFT JOIN media_mirror mirror ON mirror.source_url=m.object_key
    WHERE (m.variant_id=v.id OR (m.variant_id IS NULL AND NOT v.site_gallery_explicit))
      AND COALESCE(NULLIF(mirror.large_url,''),m.object_key) !~* '\.(mp4|webm|mov|m3u8)([?#]|$)'
      AND NOT EXISTS (SELECT 1 FROM product_media cover WHERE cover.product_id=m.product_id AND cover.variant_id IS NULL AND cover.is_primary<>0)
      AND NOT EXISTS (SELECT 1 FROM catalog_supplementary_media s WHERE s.product_id=m.product_id AND s.object_key=m.object_key)
    ORDER BY m.product_id, (m.variant_id IS NULL) DESC, m.is_primary DESC, m.sort_order, m.id
), shared AS (
    UPDATE product_media m SET is_primary=1
    FROM candidates c WHERE c.variant_id IS NULL AND m.id=c.id
)
INSERT INTO product_media(product_id,object_key,alt_text,is_primary)
SELECT product_id,object_key,alt_text,1 FROM candidates WHERE variant_id IS NOT NULL;
