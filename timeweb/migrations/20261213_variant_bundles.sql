ALTER TABLE product_variants ADD COLUMN bundle_discount numeric(5,2)
  CHECK(bundle_discount BETWEEN 0 AND 100);

CREATE TABLE variant_bundle_parts (
  bundle_id bigint NOT NULL REFERENCES product_variants(id) ON DELETE CASCADE,
  component_id bigint NOT NULL REFERENCES product_variants(id) ON DELETE RESTRICT,
  quantity integer NOT NULL CHECK(quantity > 0),
  PRIMARY KEY(bundle_id,component_id),
  CHECK(bundle_id <> component_id)
);
CREATE INDEX variant_bundle_component_idx ON variant_bundle_parts(component_id,bundle_id);

CREATE FUNCTION calculate_variant_bundle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.bundle_discount IS NOT NULL THEN
    SELECT round(sum(v.base_price_minor::numeric * p.quantity) * (100-NEW.bundle_discount)/100)
      INTO STRICT NEW.base_price_minor
      FROM variant_bundle_parts p JOIN product_variants v ON v.id=p.component_id
      WHERE p.bundle_id=NEW.id;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER calculate_bundle_price BEFORE UPDATE OF base_price_minor,bundle_discount
  ON product_variants FOR EACH ROW EXECUTE FUNCTION calculate_variant_bundle();

CREATE FUNCTION refresh_component_bundles() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE parent bigint;
BEGIN
  FOR parent IN SELECT bundle_id FROM variant_bundle_parts WHERE component_id=NEW.id ORDER BY bundle_id LOOP
    PERFORM id FROM product_variants WHERE id=parent FOR UPDATE;
    UPDATE product_variants SET base_price_minor=base_price_minor,updated_at=now() WHERE id=parent;
  END LOOP;
  RETURN NULL;
END $$;
CREATE TRIGGER refresh_component_bundles AFTER UPDATE OF base_price_minor ON product_variants
  FOR EACH ROW WHEN (NEW.base_price_minor IS DISTINCT FROM OLD.base_price_minor)
  EXECUTE FUNCTION refresh_component_bundles();

DO $$
DECLARE bundle bigint;
BEGIN
  SELECT v.id INTO bundle FROM product_variants v JOIN products p ON p.id=v.product_id
    WHERE v.sku='164' AND v.archived_at IS NULL AND p.name ILIKE '%пальм%'
      AND p.name ILIKE '%арека%' AND p.name ILIKE '%хамедоре%';
  IF bundle IS NOT NULL AND (SELECT count(*) FROM product_variants v JOIN products p ON p.id=v.product_id
    WHERE v.archived_at IS NULL AND ((v.sku='229' AND p.name ILIKE '%хамедоре%')
    OR (v.sku='91' AND p.name ILIKE '%арека%')))=2 THEN
    INSERT INTO variant_bundle_parts SELECT bundle,id,1 FROM product_variants WHERE sku IN ('229','91');
    UPDATE product_variants SET bundle_discount=10,base_price_minor=base_price_minor,updated_at=now() WHERE id=bundle;
  END IF;
END $$;
