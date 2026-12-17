-- Opt-in, owner-approved snapshots only. No campaign starts on deployment.
CREATE TABLE plant_price_offers (
 variant_id bigint NOT NULL REFERENCES product_variants(id) ON DELETE CASCADE,
 channel text NOT NULL CHECK(channel IN ('wb','ozon')),
 target text NOT NULL CHECK(target<>''),
 retail_minor bigint NOT NULL CHECK(retail_minor>0),
 original_minor bigint NOT NULL CHECK(original_minor>0),
 offer_minor bigint NOT NULL CHECK(offer_minor>0 AND offer_minor%100=0 AND
    offer_minor<original_minor AND offer_minor::numeric*100>=original_minor::numeric*85),
 actor_id bigint NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(variant_id,channel)
);
CREATE FUNCTION plant_price_binding(vid bigint,ch text) RETURNS text LANGUAGE sql STABLE AS $$
 SELECT COALESCE(
   (SELECT CASE WHEN ch='wb' THEN l.remote_id ELSE l.offer_id END FROM catalog_editor_remote_links l
    WHERE l.variant_id=vid AND l.channel=ch AND l.execution_mode='live'),
   (SELECT CASE WHEN cardinality(ids)=1 THEN ids[1] END FROM (
      SELECT CASE WHEN ch='ozon' THEN d.ozon_articles WHEN cardinality(d.wb_nm_ids)>0 THEN d.wb_nm_ids ELSE d.wb_articles END ids
      FROM canonical_product_directory d WHERE d.variant_id=vid
    ) links))
$$;
