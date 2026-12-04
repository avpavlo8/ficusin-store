CREATE TABLE procurement_flowwow_price_previews (
    token UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id BIGINT NOT NULL REFERENCES procurement_orders(id) ON DELETE CASCADE,
    actor_id BIGINT NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    execution_mode TEXT NOT NULL,
    snapshot JSONB NOT NULL,
    snapshot_hash BYTEA NOT NULL,
    result JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX procurement_flowwow_price_previews_created ON procurement_flowwow_price_previews(created_at);
CREATE UNIQUE INDEX procurement_flowwow_pending_snapshot ON procurement_flowwow_price_previews(order_id,actor_id,execution_mode,snapshot_hash) WHERE result IS NULL;
