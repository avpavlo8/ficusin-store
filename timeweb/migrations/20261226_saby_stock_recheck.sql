-- Prioritise seller zeroes observed on 26 December. Never repeat an uncertain LinkItem.
WITH verified(variant,channel,target,remote,offer,sku) AS (VALUES
 (19,'ozon','2537','3530444436','алоказия полли Р10','3466897824'),
 (5,'ozon','1100','2297516423','аглаонема','2538463284'),
 (38,'ozon','3007','4156718182','антуриум луизиана','3959536841'),
 (64,'ozon','1123','2219912286','лиственница','2477726423'),
 (81,'ozon','2952','3830388560','самшит 25','3698607827'),
 (196,'ozon','1171','2581297758','одри','2756050273'),
 (11458,'ozon','4037','7467074281','кордилина пурпл компакта','6770968781'),
 (11452,'wb','4013','2678095390','аглаонема рэд экзотик','')
)
UPDATE catalog_editor_remote_links l SET saby_match_state='repair',saby_match_target=a.target,
 saby_match_after=now()-interval '1 day'
FROM verified a JOIN product_variants v ON v.id=a.variant AND v.saby_id=a.target
WHERE l.variant_id=a.variant AND l.channel=a.channel AND l.execution_mode='live'
 AND l.remote_id=a.remote AND l.offer_id=a.offer AND (l.channel='wb' OR l.sku IN ('','0',a.sku))
 AND (l.saby_match_target IS NULL OR l.saby_match_target=a.target)
 AND l.saby_match_state IN ('legacy','submitted','matched','pending');
