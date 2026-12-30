-- Only the content bot owns content_bot_state. The store owns this outbox.
CREATE TABLE social_briefs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 revision integer NOT NULL DEFAULT 1,
 actor bigint NOT NULL,
 title text NOT NULL, brief text NOT NULL, draft text NOT NULL,
 platform text NOT NULL CHECK(platform IN ('Telegram','VK','MAX','Instagram')),
 publish_at timestamptz NOT NULL,
 sku text NOT NULL DEFAULT '',
 product jsonb,
 status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','queued','sending','sent','review','cancelled')),
 changed_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE social_service (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 seen_at timestamptz NOT NULL, channels jsonb NOT NULL
);
CREATE VIEW social_catalog AS
 SELECT v.sku, p.product_code::text AS code, p.name, coalesce(v.label,'') AS label,
 v.base_price_minor AS minor, a.arrival_date::text AS arrival,
 coalesce((SELECT sum(greatest(i.available_qty-i.reserved_qty,0))
 FROM order_sale_inventory i
 JOIN warehouses w ON w.id=i.warehouse_id AND w.saby_id='saby-ryazan-main' AND w.is_active=1
 JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 WHERE i.variant_id=v.id AND 'stock'=ANY(p.saby_fields)
 AND i.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours'),0)::integer AS stock
 FROM product_variants v JOIN products p ON p.id=v.product_id
 LEFT JOIN procurement_catalog_arrivals a ON a.variant_id=v.id
 WHERE p.status='published' AND v.is_active=1 AND v.archived_at IS NULL
 AND v.base_price_minor>0 AND NOT EXISTS
 (SELECT 1 FROM launch_hidden_extra_plant_variants h WHERE h.variant_id=v.id);
