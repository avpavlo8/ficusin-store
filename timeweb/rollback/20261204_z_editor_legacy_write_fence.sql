-- Run after draining and stopping the new editor, before routing writes to
-- the legacy binary. Reapplying forward migrations will arm the fence again.
BEGIN;
SET LOCAL lock_timeout = '10s';
LOCK TABLE catalog_editor_sync_jobs IN SHARE ROW EXCLUSIVE MODE;
DROP TRIGGER reject_legacy_editor_enqueue ON catalog_editor_sync_jobs;
DROP FUNCTION reject_legacy_editor_enqueue();

-- Invalidate old-version drafts for products edited by the new application.
-- A prepared revision marker has no outbound work and no user attribution.
INSERT INTO catalog_editor_sync_jobs(product_id, save_id, actor_id, actor_role, site_saved_at, prepared)
SELECT id, gen_random_uuid(), 0, 'system', clock_timestamp(), true
FROM products
WHERE editor_revision <> 0 AND status <> 'archived';

DELETE FROM schema_migrations WHERE name='20261204_z_editor_legacy_write_fence.sql';
COMMIT;
