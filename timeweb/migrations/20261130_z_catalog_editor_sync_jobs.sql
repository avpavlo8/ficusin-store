CREATE TABLE catalog_editor_sync_jobs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    product_id BIGINT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    save_id UUID NOT NULL UNIQUE,
    actor_id BIGINT NOT NULL,
    actor_role TEXT NOT NULL,
    config JSONB,
    gallery_changed BOOLEAN NOT NULL DEFAULT FALSE,
    gallery_before JSONB,
    measurement_changes JSONB NOT NULL DEFAULT '{}'::jsonb,
    queued_at TIMESTAMPTZ,
    prepared BOOLEAN NOT NULL DEFAULT FALSE,
    publications JSONB NOT NULL DEFAULT '[]'::jsonb,
    errors JSONB NOT NULL DEFAULT '[]'::jsonb,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX catalog_editor_sync_jobs_product ON catalog_editor_sync_jobs(product_id, queued_at DESC, id DESC) WHERE queued_at IS NOT NULL;
CREATE INDEX catalog_editor_sync_jobs_pending ON catalog_editor_sync_jobs(next_attempt_at, id) WHERE NOT prepared AND queued_at IS NOT NULL;
