-- The seller's pricing policy is independent of the commission on a sale.
ALTER TABLE flowwow_item_tariffs
    ADD COLUMN retail_markup_percent integer CHECK (retail_markup_percent >= 0);

UPDATE flowwow_item_tariffs SET retail_markup_percent = 20
WHERE shop_id = '255831' AND category_id = 14;
