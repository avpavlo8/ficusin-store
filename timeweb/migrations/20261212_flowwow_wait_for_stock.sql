-- Only the old service's pre-create stock check produced this local failure.
-- Uncertain requests, later edits, paused destinations and existing links retain
-- their receipts. The worker will read inventory again before any seller write.
UPDATE catalog_editor_publications pub
SET status='prepared', progress='{}', attempts=0, lease_until=NULL,
    next_attempt_at=NOW(), updated_at=NOW(), message='Ожидаем проверки остатка СБИС для создания карточки Flowwow.'
FROM product_variants v JOIN products p ON p.id=v.product_id
JOIN catalog_editor_plans plan ON plan.product_id=p.id
WHERE pub.variant_id=v.id AND pub.channel='flowwow' AND pub.execution_mode='live'
  AND pub.status='failed' AND pub.message='Flowwow: у товара нет свежего остатка для создания. Обновите остатки и повторите отправку'
  AND pub.payload->>'action'='create' AND pub.pending_payload IS NULL AND pub.pending_fingerprint IS NULL
  AND pub.progress - 'ids' = '{}'::jsonb AND COALESCE(pub.progress->'ids','{}'::jsonb)='{}'::jsonb
  AND p.status IN ('draft','published') AND v.is_active<>0 AND v.archived_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id)
  AND NOT EXISTS (SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel=pub.channel AND l.execution_mode=pub.execution_mode)
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(plan.config->'variants') row
              WHERE row->>'variantId'=v.id::text AND row->'flowwow'=pub.payload->'channel'
                AND row#>>'{flowwow,enabled}'='true' AND COALESCE(row#>>'{flowwow,publicationPaused}','false')='false');
