-- Prepared rows already have explicit publication records and the new worker
-- can resume them. Rows without queued_at are not accepted exchange commands.
DO $$
DECLARE pending bigint;
BEGIN
 IF to_regclass('catalog_editor_sync_jobs') IS NOT NULL THEN
   SELECT count(*) INTO pending FROM catalog_editor_sync_jobs WHERE queued_at IS NOT NULL AND NOT prepared;
   IF pending>0 THEN
     RAISE EXCEPTION 'Предыдущий редактор ещё готовит % сохранений к обмену. Дождитесь подготовки прежним worker и повторите обновление.', pending
       USING ERRCODE='55000';
   END IF;
 END IF;
END $$;
