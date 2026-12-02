-- Only changes to editable catalogue data invalidate a draft. Inventory and
-- publication receipts live in separate tables and do not touch the revision.
ALTER TABLE products ADD COLUMN editor_revision bigint NOT NULL DEFAULT 0;

CREATE FUNCTION editor_product_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.editor_revision := txid_current();
  RETURN NEW;
END $$;
CREATE TRIGGER editor_product_changed BEFORE UPDATE ON products FOR EACH ROW
WHEN ((NEW.name, NEW.latin_name, NEW.description, NEW.care_instructions, NEW.short_description,
       NEW.category_id, NEW.catalog_section, NEW.plant_passport, NEW.important_warnings, NEW.status, NEW.is_featured, NEW.plant_kind, NEW.light_level, NEW.watering, NEW.height_class, NEW.care_level, NEW.placement, NEW.pet_safety, NEW.growth_habit)
 IS DISTINCT FROM
      (OLD.name, OLD.latin_name, OLD.description, OLD.care_instructions, OLD.short_description,
       OLD.category_id, OLD.catalog_section, OLD.plant_passport, OLD.important_warnings, OLD.status, OLD.is_featured, OLD.plant_kind, OLD.light_level, OLD.watering, OLD.height_class, OLD.care_level, OLD.placement, OLD.pet_safety, OLD.growth_habit))
EXECUTE FUNCTION editor_product_changed();

CREATE FUNCTION editor_child_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  previous jsonb;
  current_row jsonb;
  owner_id bigint;
BEGIN
  previous := to_jsonb(OLD) - ARRAY['updated_at','created_at'];
  current_row := to_jsonb(NEW) - ARRAY['updated_at','created_at'];
  IF TG_TABLE_NAME='product_external_ids' THEN
    previous := previous - ARRAY['first_seen_at','last_seen_at','confirmed_at','source','linked_by','metadata'];
    current_row := current_row - ARRAY['first_seen_at','last_seen_at','confirmed_at','source','linked_by','metadata'];
  ELSIF TG_TABLE_NAME='product_variants' THEN
    previous := previous - ARRAY['current_unit_cost_rub','current_unit_cost_kind','current_unit_cost_effective_at','generated_barcode'];
    current_row := current_row - ARRAY['current_unit_cost_rub','current_unit_cost_kind','current_unit_cost_effective_at','generated_barcode'];
  END IF;
  IF previous IS NOT DISTINCT FROM current_row THEN RETURN NULL; END IF;
  FOR owner_id IN SELECT DISTINCT (r->>'product_id')::bigint FROM unnest(ARRAY[previous,current_row]) r
                  WHERE r->>'product_id' IS NOT NULL
                  UNION SELECT v.product_id FROM product_variants v
                  WHERE TG_TABLE_NAME='variant_attribute_values'
                  AND v.id IN ((previous->>'variant_id')::bigint,(current_row->>'variant_id')::bigint)
  LOOP
    UPDATE products SET editor_revision=txid_current()
    WHERE id=owner_id AND editor_revision<>txid_current();
  END LOOP;
  RETURN NULL;
END $$;
CREATE TRIGGER editor_variant_changed AFTER INSERT OR UPDATE OR DELETE ON product_variants FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_media_changed AFTER INSERT OR UPDATE OR DELETE ON product_media FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_attribute_changed AFTER INSERT OR UPDATE OR DELETE ON product_attribute_values FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_variant_attribute_changed AFTER INSERT OR UPDATE OR DELETE ON variant_attribute_values FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_collection_changed AFTER INSERT OR UPDATE OR DELETE ON collection_products FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_plan_changed AFTER INSERT OR UPDATE OR DELETE ON catalog_editor_plans FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
CREATE TRIGGER editor_external_id_changed AFTER INSERT OR UPDATE OR DELETE ON product_external_ids FOR EACH ROW EXECUTE FUNCTION editor_child_changed();
