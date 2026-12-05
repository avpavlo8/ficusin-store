ALTER TABLE marketplace_price_checks ADD COLUMN observation jsonb NOT NULL DEFAULT '{}'::jsonb;
