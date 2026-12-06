-- Flowwow parent 3 «Комнатные растения»: public schedule effective 2026-10-30,
-- https://flowwow.com/s/tarif/. Both verified subcategories have the same
-- seller tariff and catalog markup as the shop's existing potted plants.
INSERT INTO flowwow_item_tariffs
    (shop_id,category_id,wowpass,fixed_bps,variable_bps,vat_bps,evidence,confirmed_at,retail_markup_percent)
SELECT shop_id, subcategory, wowpass, 1100, 250, 2200,
    'Flowwow, тарифная сетка от 30.10.2026, без WowPass, категория «Комнатные растения». https://flowwow.com/s/tarif/',
    now(), retail_markup_percent
FROM flowwow_item_tariffs CROSS JOIN unnest(ARRAY[18,431]) subcategory
WHERE shop_id='255831' AND category_id=14 AND NOT wowpass
ON CONFLICT(shop_id,category_id) DO NOTHING;

UPDATE marketplace_price_checks c
SET due_at='-infinity'
FROM catalog_editor_remote_links l
WHERE c.variant_id=l.variant_id AND c.channel=l.channel
  AND l.channel='flowwow' AND l.execution_mode='live'
  AND (l.remote_id,l.offer_id) IN (('78084755','368615442877'),('78079790','563904020534'));
