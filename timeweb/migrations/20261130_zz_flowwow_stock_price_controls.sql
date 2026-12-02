ALTER TABLE flowwow_inventory_sync ADD COLUMN hidden_remote_id TEXT NOT NULL DEFAULT '';

-- Existing successful zero writes are recoverable for the same card and shop.
UPDATE flowwow_inventory_sync sync SET hidden_remote_id=link.remote_id
FROM catalog_editor_remote_links link, flowwow_shop_binding shop
WHERE link.variant_id=sync.variant_id AND link.channel='flowwow' AND link.execution_mode='live'
  AND link.offer_id=sync.offer_id AND shop.shop_id=sync.shop_id
  AND sync.stock=0 AND sync.synced_at IS NOT NULL AND sync.last_error='';

ALTER TABLE catalog_editor_price_publications DROP CONSTRAINT catalog_editor_price_publications_channel_check;
ALTER TABLE catalog_editor_price_publications ADD CONSTRAINT catalog_editor_price_publications_channel_check
 CHECK(channel IN ('wb','ozon','saby','avito','flowwow'));
