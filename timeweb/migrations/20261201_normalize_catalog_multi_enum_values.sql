CREATE OR REPLACE FUNCTION sync_product_catalog_attributes() RETURNS trigger AS $$
BEGIN
  INSERT INTO product_attribute_values(product_id,attribute_id,value,source,updated_at)
  SELECT NEW.id,a.id,
    CASE WHEN a.data_type='multi_enum' THEN jsonb_build_array(v.value) ELSE to_jsonb(v.value) END,
    'local',CURRENT_TIMESTAMP
  FROM (VALUES
    ('light_level',NEW.light_level,OLD.light_level),
    ('watering',NEW.watering,OLD.watering),
    ('care_level',NEW.care_level,OLD.care_level),
    ('pet_safety',NEW.pet_safety,OLD.pet_safety),
    ('placement',NEW.placement,OLD.placement),
    ('growth_habit',NEW.growth_habit,OLD.growth_habit)
  ) v(code,value,previous)
  JOIN attribute_definitions a ON a.code=v.code
  WHERE NULLIF(BTRIM(v.value),'') IS NOT NULL
    AND (a.data_type<>'multi_enum' OR TG_OP='INSERT' OR v.value IS DISTINCT FROM v.previous)
  ON CONFLICT(product_id,attribute_id) DO UPDATE SET value=EXCLUDED.value,updated_at=CURRENT_TIMESTAMP;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

UPDATE product_attribute_values value
SET value=jsonb_build_array(value.value)
FROM attribute_definitions definition
JOIN attribute_options option ON option.attribute_id=definition.id AND option.is_active
WHERE value.attribute_id=definition.id AND definition.is_active AND definition.data_type='multi_enum'
  AND jsonb_typeof(value.value)='string' AND option.code=(value.value#>>'{}');

UPDATE variant_attribute_values value
SET value=jsonb_build_array(value.value)
FROM attribute_definitions definition
JOIN attribute_options option ON option.attribute_id=definition.id AND option.is_active
WHERE value.attribute_id=definition.id AND definition.is_active AND definition.data_type='multi_enum'
  AND jsonb_typeof(value.value)='string' AND option.code=(value.value#>>'{}');
