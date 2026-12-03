-- Resume only the native readback of an existing create receipt. The verify
-- stage checks the saved request hash and identity and never repeats the save.
UPDATE catalog_editor_publications
SET status='queued', next_attempt_at=now(), updated_at=now()
WHERE channel='saby' AND execution_mode='live' AND status='needs_attention'
  AND message='СБИС не подтвердил сохранённое описание'
  AND progress->>'stage'='verify' AND progress#>>'{native,created}'='true'
  AND progress#>>'{ids,productId}' ~ '^[1-9][0-9]*$'
  AND COALESCE(progress#>>'{native,preparedHash}','')<>'';
