CREATE TABLE catalog_editor_commits (
  save_id uuid PRIMARY KEY,
  product_id bigint NOT NULL REFERENCES products(id) ON DELETE CASCADE,
  actor_id bigint NOT NULL,
  command_digest bytea NOT NULL,
  commit_result jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS catalog_editor_uploads (
  product_id BIGINT NOT NULL,
  actor_id BIGINT NOT NULL,
  token TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  published BOOLEAN NOT NULL DEFAULT FALSE,
  card_url TEXT NOT NULL,
  large_url TEXT NOT NULL,
  PRIMARY KEY(product_id,actor_id,token)
);
-- Earlier releases reserved an upload token before storing either image.
-- Only published tokens have durable evidence of completion.
ALTER TABLE catalog_editor_uploads ADD COLUMN IF NOT EXISTS ready boolean NOT NULL DEFAULT false;
UPDATE catalog_editor_uploads SET ready=true WHERE published AND NOT ready;
CREATE INDEX IF NOT EXISTS catalog_editor_uploads_age ON catalog_editor_uploads(created_at) WHERE NOT published;


-- Preserve receipts from the previous editor, including requests whose response
-- was lost during deployment. Its content-preparation queue remains historical.
DO $$
BEGIN
 IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema()
   AND table_name='catalog_editor_sync_jobs' AND column_name='commit_result') THEN
   INSERT INTO catalog_editor_commits(save_id, product_id, actor_id, command_digest, commit_result)
   SELECT save_id, product_id, actor_id, command_digest, commit_result
   FROM catalog_editor_sync_jobs WHERE command_digest IS NOT NULL AND commit_result IS NOT NULL;
 END IF;
END $$;
