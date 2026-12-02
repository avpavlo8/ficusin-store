ALTER TABLE catalog_editor_price_publications DROP CONSTRAINT catalog_editor_price_publications_channel_check;
ALTER TABLE catalog_editor_price_publications ADD CHECK (channel IN ('wb','ozon','flowwow','saby','avito'));
CREATE TABLE catalog_editor_price_previews(
 token uuid PRIMARY KEY DEFAULT gen_random_uuid(), product_id bigint NOT NULL REFERENCES products ON DELETE CASCADE,
 actor_id bigint NOT NULL REFERENCES customers ON DELETE CASCADE, mode text NOT NULL, revision bigint NOT NULL,
 variants jsonb NOT NULL, prices jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ON catalog_editor_price_previews(created_at);
-- One confirmed current tariff per seller shop and marketplace product category.
-- No assumed rates. Non-item charges (delivery, bonuses) are not part of this rate.
CREATE TABLE flowwow_item_tariffs(shop_id text NOT NULL, category_id bigint NOT NULL, wowpass boolean NOT NULL,
 fixed_bps int NOT NULL CHECK(fixed_bps BETWEEN 0 AND 9999), variable_bps int NOT NULL CHECK(variable_bps BETWEEN 0 AND 9999),
 vat_bps int NOT NULL CHECK(vat_bps BETWEEN 0 AND 9999), evidence text NOT NULL CHECK(trim(evidence)<>''), confirmed_at timestamptz NOT NULL,
 PRIMARY KEY(shop_id,category_id), CHECK((fixed_bps+variable_bps)*(10000+vat_bps)<100000000));
ALTER TABLE catalog_editor_remote_links ADD COLUMN editor_managed_price boolean NOT NULL DEFAULT false;
