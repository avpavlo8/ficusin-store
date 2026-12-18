-- Seller export and individual live article lookups, 2026-12-18.
-- Only retry failed packaging-only updates. The worker verifies site dimensions,
-- reads back the destination and promotes its offer to the canonical directory
-- and procurement mirror via saveLiveRemoteLink, retaining the old alias.
WITH verified(id, name, label, old_offer, offer, remote, sku) AS (VALUES
 (58,'Бонсай Вяз мелколистный','D15','Бонсай Дзельква 25','зелкова 25','1187443850','1694724422'),
 (87,'Венерина мухоловка','D5','Мухоловка','мухоловка','2157420086','2429345134'),
 (102,'Драцена Маргината Маджента','D11','Драцена Маргината 35','драцена 40','1252755274','1750990830'),
 (145,'Мирт','D11','Мирт','мирт','1186965489','1694311089'),
 (204,'Фикус Бенджамина Голден Кинг','D10','Голден Кинг','фикус голден кинг д10','5366858290','4966603784')
), eligible AS MATERIALIZED (
 SELECT v.* FROM verified v
 JOIN canonical_product_directory d ON d.variant_id=v.id AND d.product_id=v.id
   AND d.name=v.name AND d.label=v.label AND d.internal_sku=v.id::text
   AND d.ozon_articles=ARRAY[v.old_offer] AND d.product_status='published'
 JOIN catalog_editor_publications j ON j.variant_id=v.id AND j.channel='ozon'
   AND j.execution_mode='live' AND j.status='failed' AND j.pending_payload IS NULL
   AND j.message='связанная карточка не найдена на площадке'
   AND j.payload @> '{"action":"update","packagingOnly":true,"packaging":{"season":"winter"}}'
   AND j.payload->>'existingId'=v.old_offer
 WHERE (SELECT value FROM settings WHERE key='cdek.packaging_season')='winter'
 AND NOT EXISTS (SELECT FROM product_external_ids e WHERE e.provider='ozon'
   AND e.id_type='offer_id' AND e.external_id=v.offer AND e.variant_id IS DISTINCT FROM v.id)
 AND NOT EXISTS (SELECT FROM catalog_editor_remote_links l WHERE l.channel='ozon'
   AND l.execution_mode='live' AND l.variant_id<>v.id
   AND (l.remote_id=v.remote OR l.offer_id=v.offer OR l.sku=v.sku))
 FOR UPDATE OF j
), repaired AS (
 INSERT INTO catalog_editor_remote_links AS existing
   (variant_id,channel,execution_mode,remote_id,offer_id,sku,barcode)
 SELECT id,'ozon','live',remote,offer,sku,'OZN'||sku FROM eligible
 ON CONFLICT(variant_id,channel,execution_mode) DO UPDATE
 SET offer_id=EXCLUDED.offer_id,sku=EXCLUDED.sku,barcode=EXCLUDED.barcode,verified_at=now()
 WHERE existing.remote_id=EXCLUDED.remote_id AND existing.sku IN ('',EXCLUDED.sku)
   AND existing.barcode IN ('',EXCLUDED.barcode)
   AND existing.offer_id=(SELECT old_offer FROM eligible WHERE id=existing.variant_id)
 RETURNING variant_id,offer_id
)
UPDATE catalog_editor_publications j
SET payload=jsonb_set(j.payload,'{existingId}',to_jsonb(r.offer_id)),
    fingerprint=encode(sha256(convert_to(j.fingerprint||':winter-relink:'||r.offer_id,'UTF8')),'hex'),
    status='prepared',message='Связь Ozon проверена. Сверяем зимнюю упаковку',
    progress='{}',attempts=0,next_attempt_at=now(),lease_until=NULL,updated_at=now()
FROM repaired r WHERE j.variant_id=r.variant_id AND j.channel='ozon';
