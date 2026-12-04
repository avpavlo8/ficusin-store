-- A return is one physical specimen. Keep its identity on the historical line
-- even when an unfulfilled order is cancelled and that specimen can sell again.
ALTER TABLE order_items
  ADD COLUMN discount_return_id BIGINT REFERENCES marketplace_returns(id),
  ADD CONSTRAINT order_items_discount_specimen CHECK (
    discount_return_id IS NULL OR (quantity = 1 AND is_preorder = 0 AND sku IS NOT NULL AND sku = 'discount:' || discount_return_id::TEXT)
  );

CREATE TABLE discount_plant_claims (
  return_id BIGINT CONSTRAINT order_items_discount_return_claim_idx PRIMARY KEY REFERENCES marketplace_returns(id),
  order_item_id BIGINT NOT NULL UNIQUE REFERENCES order_items(id) ON DELETE CASCADE,
  order_number TEXT NOT NULL,
  sold BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE VIEW available_discount_plants AS
SELECT r.id AS return_id, 'discount:' || r.id::TEXT AS cart_key, r.canonical_variant_id AS variant_id,
       price.minor AS price_minor, ROUND(price.minor::NUMERIC * (100-r.discount_percent)/100)::BIGINT AS discounted_price_minor,
       r.discount_percent, p.name AS product_name, v.label, article.code AS article,
       p.name || ' (уценка, ' || article.code || ')' AS order_name, r.public_comment AS description,
       COALESCE('/api/v1/discount-plants/' || r.id || '/photo?v=' || photo.id,
         (SELECT COALESCE(mirror.card_url,mirror.large_url,m.object_key)
            FROM product_media m LEFT JOIN media_mirror mirror ON mirror.source_url=m.object_key
           WHERE m.product_id=p.id AND (m.variant_id=v.id OR m.variant_id IS NULL)
           ORDER BY m.is_primary DESC,m.sort_order,m.id LIMIT 1),
         '/assets/hero-monstera.webp') AS image
FROM marketplace_returns r
JOIN product_variants v ON v.id=r.canonical_variant_id
JOIN products p ON p.id=v.product_id
CROSS JOIN LATERAL (SELECT COALESCE(r.retail_price_minor_snapshot,v.base_price_minor) AS minor) price
CROSS JOIN LATERAL (SELECT 'RET-' || LPAD(r.id::TEXT,GREATEST(6,LENGTH(r.id::TEXT)),'0') AS code) article
LEFT JOIN LATERAL (
  SELECT f.id FROM marketplace_return_photos f WHERE f.marketplace_return_id=r.id AND f.deleted_at IS NULL ORDER BY f.id LIMIT 1
) photo ON TRUE
WHERE r.condition='restoring' AND r.discount_percent>0 AND r.deleted_at IS NULL AND price.minor>0
  AND NOT EXISTS (SELECT 1 FROM discount_plant_claims c WHERE c.return_id=r.id);

CREATE FUNCTION claim_discount_order_item() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
  -- Serialize against staff withdrawing or repricing the return. The primary key
  -- also rejects a concurrent sale across checkout and CRM.
  PERFORM 1 FROM marketplace_returns WHERE id=NEW.discount_return_id FOR UPDATE;
  IF NOT EXISTS (SELECT 1 FROM available_discount_plants
                  WHERE return_id=NEW.discount_return_id AND variant_id=NEW.variant_id
                    AND discounted_price_minor=NEW.unit_price*100) THEN
    RAISE EXCEPTION 'Discount plant is unavailable or its price changed'
      USING ERRCODE='23514', CONSTRAINT='discount_plant_unavailable';
  END IF;
  INSERT INTO discount_plant_claims(return_id,order_item_id,order_number)
    SELECT NEW.discount_return_id,NEW.id,order_number FROM orders WHERE id=NEW.order_id;
  RETURN NEW;
END $$;
CREATE TRIGGER claim_discount_order_item AFTER INSERT ON order_items
  FOR EACH ROW WHEN (NEW.discount_return_id IS NOT NULL) EXECUTE FUNCTION claim_discount_order_item();

-- Handover can be recorded on the full order or a separately shipped subset.
-- Keep it once observed, even if a delivered order is subsequently cancelled.
CREATE FUNCTION update_discount_order_claims() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
  IF TG_TABLE_NAME='shipment_offers' THEN
    UPDATE discount_plant_claims c SET sold=TRUE FROM shipment_offer_items i
     WHERE i.shipment_offer_id=NEW.id AND c.order_item_id=i.order_item_id AND NOT c.sold;
  ELSIF NEW.status='cancelled' THEN
    DELETE FROM discount_plant_claims c USING order_items i WHERE c.order_item_id=i.id AND i.order_id=NEW.id AND NOT c.sold;
  ELSE
    UPDATE discount_plant_claims c SET sold=TRUE FROM order_items i WHERE c.order_item_id=i.id AND i.order_id=NEW.id AND NOT c.sold;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER update_discount_order_claims AFTER UPDATE OF status ON orders
  FOR EACH ROW WHEN (NEW.status IS DISTINCT FROM OLD.status AND NEW.status IN ('cancelled','shipped','completed'))
  EXECUTE FUNCTION update_discount_order_claims();
CREATE TRIGGER update_discount_offer_claims AFTER UPDATE OF status ON shipment_offers
  FOR EACH ROW WHEN (NEW.status IS DISTINCT FROM OLD.status AND NEW.status IN ('shipped','completed'))
  EXECUTE FUNCTION update_discount_order_claims();

CREATE FUNCTION record_discount_claim_history() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE item discount_plant_claims; action TEXT;
BEGIN
  IF TG_OP='DELETE' THEN
    item := OLD;
    action := 'Освобождён из заказа ';
  ELSE
    item := NEW;
    action := CASE WHEN item.sold THEN 'Продан в заказе ' ELSE 'Добавлен в заказ ' END;
  END IF;
  INSERT INTO marketplace_return_history(marketplace_return_id,from_condition,to_condition,comment)
    SELECT id,condition,condition,action || item.order_number FROM marketplace_returns WHERE id=item.return_id;
  RETURN NULL;
END $$;
CREATE TRIGGER record_discount_claim_history AFTER INSERT OR UPDATE OF sold OR DELETE ON discount_plant_claims
  FOR EACH ROW EXECUTE FUNCTION record_discount_claim_history();

-- The return row is also locked by claim_discount_order_item. A staff edit or
-- bulk archive that races checkout sees the committed claim before it writes.
CREATE FUNCTION protect_claimed_discount_return() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE number TEXT;
BEGIN
  SELECT order_number INTO number FROM discount_plant_claims WHERE return_id=OLD.id;
  IF FOUND THEN
    RAISE EXCEPTION 'Экземпляр находится в заказе %. Обновите список возвратов.',number
      USING ERRCODE='23514',CONSTRAINT='discount_return_in_order';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER protect_claimed_discount_return BEFORE UPDATE ON marketplace_returns
  FOR EACH ROW WHEN (
    (NEW.canonical_variant_id,NEW.condition,NEW.discount_percent,NEW.retail_price_minor_snapshot,NEW.deleted_at,
     NEW.channel,NEW.channel_comment,NEW.public_comment,NEW.comment)
    IS DISTINCT FROM
    (OLD.canonical_variant_id,OLD.condition,OLD.discount_percent,OLD.retail_price_minor_snapshot,OLD.deleted_at,
     OLD.channel,OLD.channel_comment,OLD.public_comment,OLD.comment)
  ) EXECUTE FUNCTION protect_claimed_discount_return();
