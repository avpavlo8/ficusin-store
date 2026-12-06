-- Verified against the October 30 Flowwow schedule, parent 3, subcategories 18 and 431.
-- Both use the potted plant markup configured in flowwow_retail_markup_categories.
UPDATE marketplace_price_checks c
SET due_at='-infinity'
FROM catalog_editor_remote_links l
WHERE c.variant_id=l.variant_id AND c.channel=l.channel
  AND l.channel='flowwow' AND l.execution_mode='live'
  AND (l.remote_id,l.offer_id) IN (('78084755','368615442877'),('78079790','563904020534'));
