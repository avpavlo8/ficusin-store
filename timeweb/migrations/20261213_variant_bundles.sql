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

-- Coalesce procurement changes while a previous Saby write awaits readback.
CREATE TABLE variant_bundle_price_changes (
  variant_id bigint PRIMARY KEY REFERENCES product_variants(id) ON DELETE CASCADE
);

CREATE FUNCTION refresh_component_bundles() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE parent bigint;
BEGIN
  FOR parent IN SELECT bundle_id FROM variant_bundle_parts WHERE component_id=NEW.id ORDER BY bundle_id LOOP
    PERFORM id FROM product_variants WHERE id=parent FOR UPDATE;
    UPDATE product_variants SET base_price_minor=base_price_minor,updated_at=now() WHERE id=parent;
    INSERT INTO variant_bundle_price_changes VALUES(parent) ON CONFLICT(variant_id) DO UPDATE SET variant_id=EXCLUDED.variant_id;
  END LOOP;
  RETURN NULL;
END $$;
CREATE TRIGGER refresh_component_bundles AFTER UPDATE OF base_price_minor ON product_variants
  FOR EACH ROW WHEN (NEW.base_price_minor IS DISTINCT FROM OLD.base_price_minor)
  EXECUTE FUNCTION refresh_component_bundles();
