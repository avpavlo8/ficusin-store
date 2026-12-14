-- Local validation stopped these existing-card updates before the seller POST.
-- Retain the original payload, gallery baseline and destination for the retry.
UPDATE catalog_editor_publications pub
SET status='queued', progress=pub.progress || '{"waitingStock":true}'::jsonb,
    message='Ожидаем проверки остатка СБИС для обновления Flowwow',
    attempts=0, next_attempt_at=now()+ (pub.variant_id % 120)*interval '1 second',updated_at=now()
FROM product_variants v JOIN products p ON p.id=v.product_id
JOIN catalog_editor_plans plan ON plan.product_id=p.id, catalog_editor_remote_links link
WHERE pub.variant_id=v.id AND p.status IN ('draft','published') AND v.is_active<>0 AND v.archived_at IS NULL
  AND pub.execution_mode='live' AND pub.channel='flowwow' AND pub.status='failed'
  AND pub.message='Flowwow: заполните «Количество товаров, шт.»'
  AND pub.payload->>'action'='update' AND pub.progress->>'stage'='flowwow-retry-observed-gallery'
  AND pub.progress->'flowwowObservedOrder'=pub.progress->'photoWrite'
  AND jsonb_typeof(pub.progress->'flowwowObservedOrder')='array'
  AND pub.progress->>'photoCount' IN ('1','2','3','4','5','6')
  AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)
  AND pub.pending_payload IS NULL AND pub.pending_fingerprint IS NULL
  AND pub.progress->>'ambiguous' IS DISTINCT FROM 'true'
  AND pub.payload->>'packagingOnly' IS DISTINCT FROM 'true'
  AND pub.payload->>'procurementMeasurements' IS DISTINCT FROM 'true'
  AND (link.variant_id,link.channel,link.execution_mode)=(pub.variant_id,pub.channel,pub.execution_mode)
  AND link.remote_id=pub.progress#>>'{ids,productId}' AND link.offer_id=pub.progress#>>'{ids,offerId}'
  AND link.offer_id=pub.payload->>'existingId' AND link.remote_id<>'' AND link.offer_id<>''
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(plan.config->'variants') row
              WHERE row->>'variantId'=v.id::text AND row->'flowwow' IS NOT NULL
              AND COALESCE(row#>>'{flowwow,publicationPaused}','false')='false');
