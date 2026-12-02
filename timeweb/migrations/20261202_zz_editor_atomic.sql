ALTER TABLE catalog_editor_sync_jobs ADD COLUMN command_digest BYTEA, ADD COLUMN commit_result JSONB;
CREATE TABLE catalog_editor_uploads (
  product_id BIGINT NOT NULL,
  actor_id BIGINT NOT NULL,
  token TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  published BOOLEAN NOT NULL DEFAULT FALSE,
  card_url TEXT NOT NULL,
  large_url TEXT NOT NULL,
  PRIMARY KEY(product_id,actor_id,token)
);
CREATE INDEX catalog_editor_uploads_age ON catalog_editor_uploads(created_at);
