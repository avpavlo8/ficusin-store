-- These variants had no publication in the affected channel. Match the exact
-- imported identity and the seller export. Never take over an existing receipt.
WITH verified(id,code,name,ch,old_id,remote,offer,sku,barcode) AS (VALUES
 (23,'X6110123','Алоказия Лонгилоба','wb','929580182','1710786344','алоказия лонгилоба д10','','2057449652671'),
 (173,'X669452664','Роза Патио','wb','376992395','1950411199','роза патио','','2059307694137'),
 (33,'X714435246','Антуриум Андре','ozon','Антуриум в асс 40','2219971789','антуриум','2477775548','OZN2477775548'),
 (62,'X349811247','Бонсай Кипарисовик хиноки','ozon','Бонсай Кипарис','1236157491','кипарис','1736795783','OZN1736795783'),
 (117,'X494412419','Каламондин','ozon','Каламандин','1534192841','каламандин','1969878006','OZN1969878006'),
 (137,'X276124224','Лимон Мейера','ozon','Лимон Мейера 25','2087099482','лимон','2375731463','OZN2375731463'),
 (214,'X9135072','Фикус эластика Шивериана','ozon','фикус шривериана','3767970363','фикус шривериана 11','3649388014','OZN3649388014')
), eligible AS MATERIALIZED (
 SELECT v.*,shipping_package_dimension(v.id,'package_length_cm') AS len,
   shipping_package_dimension(v.id,'package_width_cm') AS wid,
   shipping_package_dimension(v.id,'package_height_cm') AS ht,
   variant_numeric_attribute(v.id,'package_weight_grams') AS grams
 FROM verified v JOIN canonical_product_directory d ON d.variant_id=v.id AND d.product_id=v.id
   AND d.name=v.name AND d.master_code=v.code AND d.active AND d.product_status='published'
   AND CASE WHEN v.ch='wb' THEN d.wb_nm_ids ELSE d.ozon_articles END=ARRAY[v.old_id]
 WHERE (SELECT value FROM settings WHERE key='cdek.packaging_season')='winter'
 AND EXISTS(SELECT FROM catalog_editor_publications pub WHERE pub.variant_id=v.id
   AND pub.channel=CASE v.ch WHEN 'wb' THEN 'ozon' ELSE 'wb' END
   AND pub.execution_mode='live' AND pub.payload->>'packagingOnly'='true')
 AND NOT EXISTS(SELECT FROM catalog_editor_publications pub WHERE pub.variant_id=v.id AND pub.channel=v.ch)
 AND NOT EXISTS(SELECT FROM product_external_ids e WHERE e.variant_id IS DISTINCT FROM v.id
   AND ((v.ch='wb' AND e.provider IN ('wb','wildberries') AND
      ((e.id_type IN ('sku','nm_id') AND e.external_id=v.remote) OR (e.id_type='vendor_code' AND e.external_id=v.offer)))
     OR (v.ch='ozon' AND e.provider='ozon' AND e.id_type='offer_id' AND e.external_id=v.offer)))
 AND NOT EXISTS(SELECT FROM catalog_editor_remote_links l WHERE l.channel=v.ch AND l.execution_mode='live'
     AND (l.variant_id=v.id OR l.remote_id=v.remote OR l.offer_id=v.offer OR (v.sku<>'' AND l.sku=v.sku)))
 AND NOT EXISTS(SELECT FROM catalog_editor_plans p,jsonb_array_elements(p.config->'variants') i
   WHERE p.product_id=v.id AND i->>'variantId'=v.id::text AND i->(v.ch)->>'publicationPaused'='true')
), inserted AS (
 INSERT INTO catalog_editor_remote_links(variant_id,channel,execution_mode,remote_id,offer_id,sku,barcode)
 SELECT id,ch,'live',remote,offer,sku,barcode FROM eligible WHERE least(len,wid,ht,grams)>0
 AND num_nulls(len,wid,ht,grams)=0 ON CONFLICT DO NOTHING RETURNING variant_id,channel
), jobs AS (
 SELECT id,ch,jsonb_build_object('productId',id,'variantId',id,'packagingOnly',true,'action','update',
    'existingId',CASE ch WHEN 'wb' THEN remote ELSE offer END,
    'packaging',jsonb_build_object('season','winter','lengthCm',len,'widthCm',wid,'heightCm',ht,'weightGrams',grams)) AS payload
 FROM eligible JOIN inserted ON id=variant_id AND ch=channel
)
INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,status,message,payload)
SELECT id,ch,'live',encode(sha256(convert_to(payload::text,'UTF8')),'hex'),'prepared',
  'Проверяем зимнюю упаковку после восстановления связи',payload FROM jobs;
