ALTER TABLE orders ADD COLUMN restock_resumed_at TIMESTAMPTZ;

-- Keep the original realization and its audit trail. Rejoin FIFO at resume.
CREATE OR REPLACE VIEW order_sale_stock_hold_layers AS
 SELECT h.intent_id,h.order_id,h.warehouse_id,h.variant_id,h.layer_id,
  GREATEST(h.admitted_at,o.restock_resumed_at) AS admitted_at,h.quantity,
  h.reflected_quantity,h.pending_quantity,h.posted_quantity,h.unpost_credit
 FROM order_sale_realization_hold_layers h JOIN orders o ON o.id=h.order_id
 WHERE o.status<>'waiting_stock'
 UNION ALL
 SELECT -r.id AS intent_id,r.order_id,r.warehouse_id,l.variant_id,-l.id AS layer_id,l.admitted_at,
  (l.quantity-l.released_quantity)::BIGINT AS quantity,
  CASE WHEN r.completed_at IS NOT NULL AND stock.stock_observed_at>r.completed_at
   THEN (l.quantity-l.released_quantity)::BIGINT ELSE 0::BIGINT END AS reflected_quantity,
  CASE WHEN r.completed_at IS NOT NULL AND stock.stock_observed_at>r.completed_at
   THEN 0::BIGINT ELSE (l.quantity-l.released_quantity)::BIGINT END AS pending_quantity,
  0::BIGINT AS posted_quantity,0::BIGINT AS unpost_credit
 FROM cashier_stock_reservations r JOIN cashier_stock_layers l ON l.reservation_id=r.id
 LEFT JOIN inventory stock ON stock.warehouse_id=r.warehouse_id AND stock.variant_id=l.variant_id
 WHERE r.cancelled_at IS NULL AND l.quantity>l.released_quantity;
