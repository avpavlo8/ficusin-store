-- Only retry local preflight failures. Keep the saved request and force the
-- normal worker to reread the live product, warehouse and category rules.
UPDATE catalog_editor_publications pub
SET status='queued', attempts=0, lease_until=NULL, next_attempt_at=now()+(pub.variant_id%90)*interval '1 second',
    updated_at=now(),message='Повторная проверка условий обновления Flowwow'
FROM product_variants v JOIN products p ON p.id=v.product_id, catalog_editor_remote_links l
WHERE pub.variant_id=v.id AND p.status<>'archived' AND v.archived_at IS NULL
  AND pub.execution_mode='live' AND pub.channel='flowwow' AND pub.status='failed'
  AND pub.pending_payload IS NULL AND pub.pending_fingerprint IS NULL
  AND pub.progress->>'stage'='update' AND pub.progress->>'ambiguous' IS DISTINCT FROM 'true'
  AND pub.payload->>'variantId'=v.id::text AND pub.payload->>'productId'=p.id::text
  AND pub.payload->>'action'='update' AND pub.payload->>'existingId'=l.offer_id
  AND NOT (pub.payload ?| array['price','procurementMeasurements'])
  AND (l.variant_id,l.channel,l.execution_mode)=(pub.variant_id,pub.channel,pub.execution_mode)
  AND l.remote_id=pub.progress#>>'{ids,productId}' AND l.offer_id=pub.progress#>>'{ids,offerId}'
  AND l.offer_id<>'' AND l.remote_id<>''
  AND NOT EXISTS (SELECT FROM catalog_editor_plans plan, jsonb_array_elements(plan.config->'variants') x
      WHERE plan.product_id=p.id AND x->>'variantId'=v.id::text AND x#>>'{flowwow,publicationPaused}'='true')
  AND ((pub.message='Flowwow: габариты упаковки недоступны для почтовой доставки этой карточки'
        AND pub.payload->>'packagingOnly'='true')
    OR (pub.message='Flowwow: «Документ соответствия» нельзя передавать вместе с complianceDocumentType'
        AND pub.payload#>>'{channel,publicationPaused}' IS DISTINCT FROM 'true'
        AND COALESCE(pub.payload#>>'{channel,article}',l.offer_id)=l.offer_id
        AND v.is_active<>0 AND NOT EXISTS (SELECT FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)));

-- Never replay a photo write. An interrupted stock wait lost its stage when
-- seasonal packaging was enqueued. Compare the saved selection read-only.
UPDATE catalog_editor_publications pub
SET status='queued',attempts=0,lease_until=NULL,updated_at=now(),
    next_attempt_at=now()+(pub.variant_id%60)*interval '1 second',
    message='Сверяем карточку Flowwow без повторной отправки фото',
    progress=CASE WHEN pub.progress->>'waitingStock'='true' THEN
      (pub.progress-'waitingStock') || jsonb_build_object('stage','check-current-gallery',
        'checkSitePhotos',COALESCE(pub.progress->'checkSitePhotos',pub.payload->'images','[]'::jsonb))
      ELSE pub.progress || '{"checks":99}'::jsonb END
FROM catalog_editor_remote_links l JOIN product_variants v ON v.id=l.variant_id
JOIN products p ON p.id=v.product_id
WHERE (pub.variant_id,pub.channel,pub.execution_mode)=(l.variant_id,l.channel,l.execution_mode)
  AND pub.channel='flowwow' AND pub.execution_mode='live' AND pub.status='needs_attention'
  AND v.archived_at IS NULL AND p.status<>'archived'
  AND pub.progress->>'stage'='verify' AND pub.progress->>'ambiguous' IS DISTINCT FROM 'true'
  AND pub.payload->>'variantId'=v.id::text AND pub.payload->>'productId'=v.product_id::text
  AND l.remote_id=pub.progress#>>'{ids,productId}' AND l.offer_id=pub.progress#>>'{ids,offerId}'
  AND l.offer_id<>'' AND l.remote_id<>'' AND NOT (pub.payload ?| array['price','packagingOnly','procurementMeasurements'])
  AND ((pub.message='Связь или данные карточки изменились. Порядок фото не отправлен.'
        AND pub.progress->>'waitingStock'='true'
        AND ((pub.payload->>'action'='update' AND pub.payload->>'existingId'=l.offer_id)
          OR (pub.payload->>'action'='link' AND pub.payload#>>'{channel,existingId}'=l.remote_id))
        AND pub.pending_payload->>'packagingOnly'='true' AND pub.pending_payload->>'existingId'=l.offer_id
        AND pub.pending_payload->>'variantId'=v.id::text AND pub.pending_payload->>'productId'=v.product_id::text)
    OR (pub.message LIKE 'Фотографии невозможно сопоставить однозначно.%' AND pub.pending_payload IS NULL
        AND pub.progress->>'waitingStock' IS DISTINCT FROM 'true'));
