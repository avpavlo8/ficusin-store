CREATE TABLE catalog_editor_commits (
  save_id uuid PRIMARY KEY,
  product_id bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
  actor_id bigint NOT NULL,
  command_digest bytea NOT NULL,
  commit_result jsonb NOT NULL
);
CREATE TABLE catalog_editor_uploads (
  product_id BIGINT NOT NULL,
  actor_id BIGINT NOT NULL,
  token TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  ready BOOLEAN NOT NULL DEFAULT FALSE,
  published BOOLEAN NOT NULL DEFAULT FALSE,
  card_url TEXT NOT NULL,
  large_url TEXT NOT NULL,
  PRIMARY KEY(product_id,actor_id,token)
);
CREATE INDEX catalog_editor_uploads_age ON catalog_editor_uploads(created_at) WHERE NOT published;
