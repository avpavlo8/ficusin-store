ALTER TABLE catalog_editor_sync_jobs
    ADD COLUMN site_save_started_at TIMESTAMPTZ,
    ADD COLUMN site_saved_at TIMESTAMPTZ;

CREATE INDEX catalog_editor_site_save_active
    ON catalog_editor_sync_jobs(product_id,site_save_started_at)
    WHERE site_save_started_at IS NOT NULL;

CREATE INDEX catalog_editor_site_save_revision
    ON catalog_editor_sync_jobs(product_id,COALESCE(site_saved_at,queued_at) DESC,id DESC)
    WHERE NOT packaging_only AND (site_saved_at IS NOT NULL OR queued_at IS NOT NULL);
