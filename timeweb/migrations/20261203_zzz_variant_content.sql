ALTER TABLE product_variants ADD COLUMN content_overrides jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(content_overrides)='object');
