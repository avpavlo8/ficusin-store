ALTER TABLE catalog_editor_remote_links ADD COLUMN preserve_price BOOLEAN NOT NULL DEFAULT FALSE;

-- Keep a claim while Seller API assignment is unconfirmed. A retry of the
-- same pair can read back the result, while a different pair cannot reuse it.
CREATE TABLE flowwow_attach_claims (
 variant_id BIGINT NOT NULL REFERENCES product_variants(id) ON DELETE CASCADE,
 execution_mode TEXT NOT NULL CHECK (execution_mode IN ('mock','live')),
 remote_id BIGINT NOT NULL CHECK (remote_id > 0),
 offer_id TEXT NOT NULL CHECK (offer_id <> ''),
 PRIMARY KEY(variant_id,execution_mode),
 UNIQUE(execution_mode,remote_id),
 UNIQUE(execution_mode,offer_id)
);
