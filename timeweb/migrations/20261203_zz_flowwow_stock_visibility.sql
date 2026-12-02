-- Older production installations already have the price opt-out and hide marker.
-- Only an actual hide initiated by us gives permission to restore a card.
ALTER TABLE catalog_editor_remote_links ADD COLUMN IF NOT EXISTS preserve_price boolean NOT NULL DEFAULT false;
ALTER TABLE flowwow_inventory_sync ADD COLUMN IF NOT EXISTS hidden_remote_id text NOT NULL DEFAULT '';
ALTER TABLE flowwow_inventory_sync ADD COLUMN IF NOT EXISTS synced_remote_id text NOT NULL DEFAULT '';
