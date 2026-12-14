-- The seller replaced the two galleries in their respective cabinets. Re-read
-- those exact stopped receipts against the selected site originals, without
-- issuing another gallery write or discarding a newer edit.
WITH selection AS (
  SELECT jsonb_agg(to_jsonb('https://s3.twcstorage.ru/ficusin-photos/products/' || asset || '-large.jpg') ORDER BY ord) AS photos
  FROM unnest(ARRAY['5d5467ac8f59fcad','20682493a7d4a28b','02cb24fdb03ebcf4','a88107095db88ff1','ed4142af69177ac2']) WITH ORDINALITY AS file(asset,ord)
)
UPDATE catalog_editor_publications p
SET progress=p.progress || jsonb_build_object('stage',
      CASE WHEN p.channel='wb' THEN 'wb-linked-gallery-readback' ELSE 'verify' END,
      'photoWrite',s.photos,'photoCount',5,'checks',0)
    || CASE WHEN p.channel='wb' THEN jsonb_build_object('wbSubmittedPhotos',s.photos,'wbPhotoMatching',true) ELSE '{}'::jsonb END,
    status='queued',next_attempt_at=now(),attempts=0,updated_at=now()
FROM selection s, catalog_editor_remote_links l
WHERE p.variant_id=164 AND p.execution_mode='live' AND p.status='needs_attention'
  AND p.pending_payload IS NULL AND (p.progress->>'ambiguous') IS DISTINCT FROM 'true'
  AND (l.variant_id,l.channel,l.execution_mode)=(p.variant_id,p.channel,p.execution_mode)
  AND l.remote_id=p.progress#>>'{ids,productId}' AND l.offer_id=p.progress#>>'{ids,offerId}'
  AND ((p.channel='wb' AND l.remote_id='272970647' AND l.offer_id='микс пальмы'
        AND p.progress->>'stage'='media' AND p.progress->'photoWrite'=s.photos)
    OR (p.channel='flowwow' AND l.remote_id='77577064' AND l.offer_id='164'
        AND p.progress->>'stage'='gallery-conflict'));
