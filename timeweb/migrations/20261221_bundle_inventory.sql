-- A kit is sold under its own SKU. Only its parts consume physical stock.
-- Keep documents and the original hold ledger in sale units.
CREATE VIEW physical_stock_layers AS
 SELECT * FROM order_sale_stock_hold_layers
 UNION ALL
 SELECT h.intent_id,h.order_id,h.warehouse_id,p.component_id,h.layer_id,h.admitted_at,
        h.quantity*p.quantity,h.reflected_quantity*p.quantity,h.pending_quantity*p.quantity,
        h.posted_quantity*p.quantity,h.unpost_credit*p.quantity
 FROM variant_bundle_parts p JOIN order_sale_stock_hold_layers h ON h.variant_id=p.bundle_id;

-- Keep the allocation query out of repeated correlated storefront joins.
CREATE FUNCTION physical_pending_units(warehouse_arg bigint, variant_arg bigint)
RETURNS numeric LANGUAGE SQL STABLE AS $$
 SELECT COALESCE(SUM(pending_quantity),0) FROM physical_stock_layers
 WHERE variant_id=variant_arg AND warehouse_id=warehouse_arg
$$;

CREATE VIEW component_inventory AS
 SELECT stock.id,stock.warehouse_id,stock.variant_id,
  GREATEST(-2147483648,LEAST(2147483647,stock.available_qty::BIGINT-physical_pending_units(stock.warehouse_id,stock.variant_id)))::INTEGER AS available_qty,
  stock.reserved_qty,stock.synced_at,stock.stock_observed_at
 FROM inventory stock;

-- Fail closed for missing, inactive, stale or nested parts. Never combine
-- stock across warehouses or count the imported kit balance a second time.
CREATE VIEW bundle_component_inventory AS
 SELECT b.id,b.warehouse_id,b.variant_id,p.component_id,p.quantity,
        GREATEST(c.available_qty::bigint-c.reserved_qty,0) AS free,
        c.synced_at,c.stock_observed_at,
        (v.is_active=1 AND v.archived_at IS NULL AND v.bundle_discount IS NULL
          AND product.status<>'archived' AND 'stock'=ANY(product.saby_fields)
          AND n.saby_id IS NOT NULL AND c.synced_at>=CURRENT_TIMESTAMP-INTERVAL '2 hours') IS TRUE AS usable
 FROM inventory b
 JOIN variant_bundle_parts p ON p.bundle_id=b.variant_id
 JOIN product_variants v ON v.id=p.component_id
 JOIN products product ON product.id=v.product_id
 LEFT JOIN saby_nomenclature n ON n.saby_id=v.saby_id AND n.missing_since IS NULL
 LEFT JOIN component_inventory c ON c.variant_id=p.component_id AND c.warehouse_id=b.warehouse_id;

CREATE OR REPLACE VIEW order_sale_inventory AS
 SELECT s.id,s.warehouse_id,s.variant_id,
        CASE WHEN v.bundle_discount IS NULL THEN s.available_qty ELSE COALESCE(kit.free,0) END AS available_qty,
        CASE WHEN v.bundle_discount IS NULL THEN s.reserved_qty ELSE 0 END AS reserved_qty,
        CASE WHEN v.bundle_discount IS NULL THEN s.synced_at ELSE kit.synced_at END AS synced_at,
        CASE WHEN v.bundle_discount IS NULL THEN s.stock_observed_at ELSE kit.stock_observed_at END AS stock_observed_at
 FROM component_inventory s JOIN product_variants v ON v.id=s.variant_id
 LEFT JOIN LATERAL (
   SELECT MIN(CASE WHEN usable THEN free/quantity ELSE 0 END)::integer AS free,
          MIN(synced_at) AS synced_at,MIN(stock_observed_at) AS stock_observed_at
   FROM bundle_component_inventory b
   WHERE v.bundle_discount IS NOT NULL AND b.id=s.id
 ) kit ON TRUE;

-- Allocate pending holds in physical units, retaining the chronological
-- priority and credit rules of the cashier and online order ledgers.
CREATE OR REPLACE FUNCTION component_owned_quantity(order_id_arg BIGINT,warehouse_id_arg BIGINT,variant_id_arg BIGINT)
RETURNS INTEGER LANGUAGE SQL STABLE AS $$
 WITH ordered AS (
  SELECT h.*,COALESCE(SUM(pending_quantity) OVER(ORDER BY admitted_at,intent_id,layer_id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING),0) AS earlier
  FROM physical_stock_layers h WHERE warehouse_id=warehouse_id_arg AND variant_id=variant_id_arg
 ), totals AS (
  SELECT COALESCE(SUM(pending_quantity),0) AS pending,
   COALESCE(SUM(GREATEST(0,LEAST(pending_quantity,stock.available_qty::BIGINT-stock.reserved_qty-earlier))+reflected_quantity) FILTER(WHERE order_id=order_id_arg),0) AS allocated,
   COALESCE(MAX(posted_quantity) FILTER(WHERE order_id=order_id_arg),0) AS posted,
   COALESCE(MAX(unpost_credit) FILTER(WHERE order_id=order_id_arg),0) AS unposted,
   COUNT(*) FILTER(WHERE order_id=order_id_arg) AS owned
  FROM inventory stock LEFT JOIN ordered ON TRUE
  WHERE stock.warehouse_id=warehouse_id_arg AND stock.variant_id=variant_id_arg
  GROUP BY stock.available_qty,stock.reserved_qty
 ) SELECT CASE WHEN totals.owned=0 THEN 0 ELSE
  LEAST(2147483647,GREATEST(0,GREATEST(totals.allocated,totals.posted,totals.unposted)
   -LEAST(0,GREATEST(-2147483648,LEAST(2147483647,stock.available_qty::BIGINT-totals.pending))-stock.reserved_qty)))::INTEGER END
 FROM inventory stock CROSS JOIN totals
 WHERE stock.warehouse_id=warehouse_id_arg AND stock.variant_id=variant_id_arg
$$;

CREATE OR REPLACE FUNCTION order_sale_owned_quantity(order_id_arg BIGINT,warehouse_id_arg BIGINT,variant_id_arg BIGINT)
RETURNS INTEGER LANGUAGE SQL STABLE AS $$
 SELECT CASE WHEN EXISTS(SELECT 1 FROM variant_bundle_parts WHERE bundle_id=variant_id_arg)
 THEN (SELECT CASE WHEN BOOL_AND(usable) THEN
          (MIN((free+COALESCE(component_owned_quantity(order_id_arg,warehouse_id,component_id),0))/quantity)
           - MIN(free/quantity))::integer ELSE 0 END
       FROM bundle_component_inventory WHERE variant_id=variant_id_arg AND warehouse_id=warehouse_id_arg)
 ELSE component_owned_quantity(order_id_arg,warehouse_id_arg,variant_id_arg) END
$$;
