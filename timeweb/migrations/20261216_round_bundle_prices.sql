CREATE OR REPLACE FUNCTION calculate_variant_bundle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.bundle_discount IS NOT NULL THEN
    SELECT round(sum(v.base_price_minor::numeric * p.quantity) * (100-NEW.bundle_discount)/10000) * 100
      INTO STRICT NEW.base_price_minor
      FROM variant_bundle_parts p JOIN product_variants v ON v.id=p.component_id
      WHERE p.bundle_id=NEW.id;
  END IF;
  RETURN NEW;
END $$;

-- Reprice existing kits and hand changed prices to the existing Saby queue.
WITH repriced AS (
  UPDATE product_variants SET base_price_minor=base_price_minor, updated_at=now()
  WHERE bundle_discount IS NOT NULL AND mod(base_price_minor,100) <> 0
  RETURNING id
)
INSERT INTO variant_bundle_price_changes(variant_id) SELECT id FROM repriced
ON CONFLICT (variant_id) DO NOTHING;
