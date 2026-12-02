-- An old instance can still serve Save between the earlier drain/receipt
-- migrations and the load-balancer switch. Serialize the final drain with its
-- INSERT/UPDATE, then reject future legacy enqueues in that same transaction.
LOCK TABLE catalog_editor_sync_jobs IN SHARE ROW EXCLUSIVE MODE;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM catalog_editor_sync_jobs
        WHERE NOT packaging_only AND NOT prepared AND (
            queued_at IS NOT NULL OR site_save_started_at > clock_timestamp() - interval '10 minutes'
        )
    ) THEN
        RAISE EXCEPTION 'Предыдущий редактор ещё сохраняет карточки. Дождитесь окончания сохранения и обработки очереди, затем повторите обновление.'
            USING ERRCODE = '55000';
    END IF;
END $$;

INSERT INTO catalog_editor_commits(save_id, product_id, actor_id, command_digest, commit_result)
SELECT save_id, product_id, actor_id, command_digest, commit_result
FROM catalog_editor_sync_jobs
WHERE command_digest IS NOT NULL AND commit_result IS NOT NULL
ON CONFLICT (save_id) DO NOTHING;

CREATE FUNCTION reject_legacy_editor_enqueue() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Редактор обновился. Откройте карточку заново и повторите сохранение.'
        USING ERRCODE = '55000';
END $$;

-- AFTER respects a no-op ON CONFLICT replay. Ordinary metadata moves and
-- receipts stay writable, including seasonal jobs consumed by both versions.
CREATE TRIGGER reject_legacy_editor_enqueue
AFTER INSERT OR UPDATE OF queued_at, prepared, site_save_started_at ON catalog_editor_sync_jobs
FOR EACH ROW WHEN (NOT NEW.packaging_only AND NOT NEW.prepared AND
                   (NEW.queued_at IS NOT NULL OR NEW.site_save_started_at IS NOT NULL))
EXECUTE FUNCTION reject_legacy_editor_enqueue();
