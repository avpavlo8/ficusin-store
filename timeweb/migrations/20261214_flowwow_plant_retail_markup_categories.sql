-- The shop's retail markup also applies to its species-specific potted plants.
-- Marketplace commission evidence stays scoped to the original tariff.
CREATE TABLE flowwow_retail_markup_categories (
    shop_id text NOT NULL,
    category_id bigint NOT NULL,
    markup_category_id bigint NOT NULL,
    PRIMARY KEY (shop_id, category_id),
    FOREIGN KEY (shop_id, markup_category_id) REFERENCES flowwow_item_tariffs(shop_id, category_id),
    CHECK (category_id <> markup_category_id)
);

INSERT INTO flowwow_retail_markup_categories(shop_id, category_id, markup_category_id)
SELECT '255831', category_id, 14 FROM unnest(ARRAY[
    424, 425, 426, 17, 18, 429, 16, 395, 396, 394, 427, 431, 428, 432
]) AS category_id;
