-- Each discount return has an exclusive claim. Only ordinary order lines reserve shop inventory.
CREATE OR REPLACE FUNCTION cashier_stock_sync(order_id_arg BIGINT) RETURNS VOID LANGUAGE plpgsql AS $$
DECLARE owner RECORD; reservation RECORD; item RECORD; layer RECORD;
 site_warehouse BIGINT; warehouse_count INTEGER; current_qty BIGINT; excess BIGINT; amount INTEGER;
BEGIN
 SELECT * INTO owner FROM orders WHERE id=order_id_arg FOR UPDATE;
 IF NOT FOUND OR owner.payment_method IS DISTINCT FROM 'on_delivery' THEN RETURN; END IF;
 SELECT * INTO reservation FROM cashier_stock_reservations WHERE order_id=order_id_arg FOR UPDATE;
 IF NOT FOUND THEN
  IF owner.status IN ('completed','cancelled') OR NOT EXISTS (SELECT 1 FROM order_items WHERE order_id=order_id_arg AND discount_return_id IS NULL) THEN RETURN; END IF;
  IF EXISTS(SELECT 1 FROM order_sale_intents WHERE order_id=order_id_arg) THEN
   RAISE EXCEPTION 'Cashier reservation requires reconciliation of the existing realization intent';
  END IF;
  SELECT MIN(id),COUNT(*) INTO site_warehouse,warehouse_count FROM warehouses
   WHERE saby_id='saby-ryazan-main' AND is_active<>0;
  IF warehouse_count<>1 THEN RAISE EXCEPTION 'Cashier reservations require one confirmed site warehouse'; END IF;
  INSERT INTO cashier_stock_reservations(order_id,warehouse_id)
   VALUES(order_id_arg,site_warehouse) RETURNING * INTO reservation;
 END IF;
 IF owner.status='cancelled' THEN
  IF reservation.completed_at IS NOT NULL THEN RAISE EXCEPTION 'Issued cashier order requires a physical return'; END IF;
  UPDATE cashier_stock_reservations SET cancelled_at=COALESCE(cancelled_at,clock_timestamp()) WHERE id=reservation.id;
  RETURN;
 END IF;
 IF reservation.cancelled_at IS NOT NULL THEN RAISE EXCEPTION 'Cancelled cashier reservation cannot be reopened'; END IF;
 IF owner.status='completed' THEN
  IF owner.payment_status<>'paid' THEN RAISE EXCEPTION 'Cashier handover requires confirmed counter payment'; END IF;
  UPDATE cashier_stock_reservations SET completed_at=COALESCE(completed_at,clock_timestamp()) WHERE id=reservation.id;
  RETURN;
 END IF;
 IF reservation.completed_at IS NOT NULL THEN RAISE EXCEPTION 'Issued cashier order cannot be reopened'; END IF;
 FOR item IN SELECT variant_id,COALESCE(SUM(quantity),0)::BIGINT AS desired FROM order_items
   WHERE order_id=order_id_arg AND discount_return_id IS NULL AND variant_id IS NOT NULL GROUP BY variant_id
  UNION ALL SELECT l.variant_id,0::BIGINT FROM cashier_stock_layers l WHERE l.reservation_id=reservation.id
   AND NOT EXISTS(SELECT 1 FROM order_items oi WHERE oi.order_id=order_id_arg AND oi.discount_return_id IS NULL AND oi.variant_id=l.variant_id)
   GROUP BY l.variant_id ORDER BY variant_id
 LOOP
  PERFORM pg_advisory_xact_lock(hashtextextended('order-stock:'||item.variant_id::BIGINT::TEXT,0));
  SELECT COALESCE(SUM(quantity-released_quantity),0) INTO current_qty FROM cashier_stock_layers
   WHERE reservation_id=reservation.id AND variant_id=item.variant_id;
  IF item.desired>current_qty THEN
   INSERT INTO cashier_stock_layers(reservation_id,variant_id,quantity) VALUES(reservation.id,item.variant_id,item.desired-current_qty);
  ELSIF item.desired<current_qty THEN
   excess:=current_qty-item.desired;
   FOR layer IN SELECT * FROM cashier_stock_layers WHERE reservation_id=reservation.id
    AND variant_id=item.variant_id AND released_quantity<quantity ORDER BY id DESC FOR UPDATE
   LOOP
    EXIT WHEN excess=0;
    amount:=LEAST(excess,layer.quantity-layer.released_quantity)::INTEGER;
    UPDATE cashier_stock_layers SET released_quantity=released_quantity+amount WHERE id=layer.id;
    excess:=excess-amount;
   END LOOP;
  END IF;
 END LOOP;
END $$;

-- An active customer order may contain only returns after a composition edit
-- cancels its former stock realization. A superseded stock revision no longer
-- gates the customer's receipt or delivery of those individually claimed items.
CREATE OR REPLACE FUNCTION order_sale_revision_pending(order_id_arg BIGINT)
RETURNS BOOLEAN LANGUAGE SQL STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM order_sale_intents i
    WHERE i.order_id=order_id_arg AND i.event_trigger='created'
      AND i.desired_revision_id IS NOT NULL AND i.desired_revision_id IS DISTINCT FROM i.base_revision_id
      AND (i.desired_revision_id IS DISTINCT FROM i.applied_revision_id OR i.active_revision_id IS NOT NULL)
      AND (i.cancellation_requested_at IS NULL OR EXISTS (
        SELECT 1 FROM order_items oi WHERE oi.order_id=i.order_id AND oi.discount_return_id IS NULL))
 )
$$;
