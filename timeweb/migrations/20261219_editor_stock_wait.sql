-- The catalog and the price worker must agree about a waiting command.
CREATE OR REPLACE FUNCTION catalog_price_content_busy(bigint,text,text) RETURNS boolean
LANGUAGE sql STABLE AS $$
SELECT EXISTS(
        SELECT 1 FROM catalog_editor_publications
        WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3
        AND (status IN('prepared','queued','processing','needs_attention')
          OR (status NOT IN('synced','created','linked','cancelled')
            AND (progress->>'ambiguous'='true' OR progress->>'createAttempted'='true')))
        AND NOT(channel='flowwow' AND pending_payload IS NULL
          AND ((status='needs_attention' AND COALESCE(progress->>'stage','')='verify')
            OR (status='failed' AND COALESCE(progress->>'stage','')='update')
            OR (status='queued' AND progress->>'waitingStock'='true' AND progress->>'stage' IN ('update','flowwow-retry-observed-gallery','flowwow-retry-saved-gallery'))) IS TRUE
          AND COALESCE(progress->>'ambiguous','false')<>'true'
          AND EXISTS (SELECT 1 FROM catalog_editor_remote_links link
            WHERE link.variant_id=$1 AND link.channel='flowwow' AND link.execution_mode=$3
              AND link.remote_id=progress#>>'{ids,productId}' AND link.offer_id=progress#>>'{ids,offerId}'
              AND link.remote_id<>'' AND link.offer_id<>''))
        AND NOT(channel='saby' AND status='needs_attention'
          AND ((progress->>'stage'='verify-main-price' AND COALESCE(progress#>>'{native,created}','')='true')
               OR (progress->>'stage'='kit-price-readback' AND payload ? 'sabyBundle' AND pending_payload IS NULL))
          IS TRUE
          AND COALESCE(progress#>>'{ids,productId}','')~'^[1-9][0-9]*$'
          AND COALESCE(progress#>>'{ids,uuid}','')<>'')
    );
$$;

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
  AND pub.payload->>'action'='update' AND pub.progress->>'stage'='update'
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

-- Read back saved card data once more, with no gallery upload.
UPDATE catalog_editor_publications pub SET status='queued',attempts=0,next_attempt_at=now(),updated_at=now()
FROM catalog_editor_remote_links link
WHERE pub.execution_mode='live' AND pub.channel='saby' AND pub.status='needs_attention'
 AND pub.pending_payload IS NULL AND pub.message='СБИС не подтвердил порядок фотографий и обложку'
 AND pub.progress->>'stage'='verify' AND pub.progress ? 'native'
 AND (link.variant_id,link.channel,link.execution_mode)=(pub.variant_id,pub.channel,pub.execution_mode)
 AND link.remote_id=pub.progress#>>'{ids,productId}' AND link.offer_id=pub.progress#>>'{ids,offerId}';

-- No gallery edits or pending changes: compare the full set of requested
-- fields with the seller card. This stage cannot submit products/update.
UPDATE catalog_editor_publications pub SET status='queued',attempts=0,
 progress=jsonb_set(pub.progress,'{stage}','"flowwow-compare"'),
 next_attempt_at=now()+(pub.variant_id % 120)*interval '1 second',updated_at=now()
FROM catalog_editor_remote_links link
WHERE pub.execution_mode='live' AND pub.channel='flowwow' AND pub.status='needs_attention'
 AND pub.pending_payload IS NULL AND pub.message LIKE 'Не удалось подтвердить текущую обложку Flowwow.%'
 AND pub.progress->>'stage'='gallery-conflict' AND pub.progress->>'ambiguous' IS DISTINCT FROM 'true'
 AND pub.payload->>'action'='update' AND pub.payload#>'{channel,gallery}' IS NULL
 AND pub.payload->>'existingId'=link.offer_id AND link.offer_id<>'' AND link.remote_id<>''
 AND (link.variant_id,link.channel,link.execution_mode)=(pub.variant_id,pub.channel,pub.execution_mode)
 AND link.remote_id=pub.progress#>>'{ids,productId}' AND link.offer_id=pub.progress#>>'{ids,offerId}';
