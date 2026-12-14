-- The catalog and the price worker must agree about a waiting command.
CREATE FUNCTION catalog_price_content_busy(bigint,text,text) RETURNS boolean
LANGUAGE sql STABLE AS $$
SELECT EXISTS(
        SELECT 1 FROM catalog_editor_publications
        WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3
        AND (status IN('prepared','queued','processing','needs_attention')
          OR (status NOT IN('synced','created','linked','cancelled')
            AND (progress->>'ambiguous'='true' OR progress->>'createAttempted'='true')))
        AND NOT(channel='flowwow' AND pending_payload IS NULL
          AND ((status='needs_attention' AND COALESCE(progress->>'stage','')='verify')
            OR (status='failed' AND COALESCE(progress->>'stage','')='update'))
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

-- Resume only readback of an already saved kit. Never replay its content update.
UPDATE catalog_editor_publications SET status='queued', attempts=0,
 next_attempt_at=now(), updated_at=now()
WHERE channel='saby' AND status='needs_attention' AND progress->>'stage'='verify'
 AND payload ? 'sabyBundle' AND message='Цена СБИС не совпала с ценой сайта';
