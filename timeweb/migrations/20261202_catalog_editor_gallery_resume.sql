ALTER TABLE catalog_editor_sync_jobs
    ADD COLUMN site_save_base_id TEXT,
    ADD COLUMN gallery_captured_at TIMESTAMPTZ;

CREATE INDEX catalog_editor_sync_jobs_gallery_recovery
    ON catalog_editor_sync_jobs(product_id,site_save_base_id,id)
    WHERE NOT prepared AND queued_at IS NULL AND gallery_before IS NOT NULL;
