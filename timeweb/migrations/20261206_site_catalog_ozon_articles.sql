-- Exact offer lookups in the live seller account on 2026-12-06.
-- Keep the absent imported label as a historical alias. Only resolve a pair
-- if it still has exactly the two audited active entries and no explicit link.
WITH verified(variant_id, name, live_offer, absent_offer) AS (VALUES
 (14,'Азалия на штамбе','азалия на штамбе 40','Азалия 40 см штамб'),
 (15,'Азалия на штамбе','азалия на штамбе 60','Азалия штамб 65'),
 (32,'Ананас Корона','ананас','Ананас Корона 40'),
 (42,'Аспидистра высокая','аспидистра','Аспидистра 55'),
 (58,'Бонсай Вяз мелколистный','зелкова 25','Бонсай Дзельква 25'),
 (60,'Бонсай Кармона','кармона 25','Кармона 20'),
 (63,'Бонсай Кизильник','кизильник','Бонсай Кизильник'),
 (65,'Бонсай Бирючина китайская','лигуструм 25','Лигуструм 28'),
 (79,'Бонсай Сагереция чайная','сагеретия 25','Сагереция чайная 24'),
 (118,'Каламондин на штамбе','каламондин на штамбе','Каламондин штамб 45'),
 (134,'Ливистона','ливистона','жрливист'),
 (159,'Олива европейская','олива','Олива 30'),
 (175,'Сансевиерия цилиндрическая Твист','сансевиерия 30','Твист 35 см БОЛЬШАЯ'),
 (181,'Соланум — паслён ложноперечный','соланум','Соланум'),
 (209,'Фикус микрокарпа Мокламе','мокламе','Фикус Мокламе 70'),
 (229,'Хамедорея изящная — Элеганс','хамедория','Пальма Хамедорея 45'),
 (240,'Циртомиум','циртомиум','Папоротник Циртомиум')
)
UPDATE product_external_ids e SET status='legacy', is_primary=false, updated_at=now()
FROM verified v JOIN canonical_product_directory d ON d.variant_id=v.variant_id AND d.name=v.name AND d.active
WHERE e.variant_id=v.variant_id AND e.provider='ozon' AND e.id_type='offer_id'
  AND e.external_id=v.absent_offer AND e.status='active'
  AND cardinality(d.ozon_articles)=2 AND d.ozon_articles @> ARRAY[v.live_offer,v.absent_offer]
  AND NOT EXISTS (SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.variant_id AND l.channel='ozon' AND l.execution_mode='live')
  AND NOT EXISTS (SELECT 1 FROM product_external_ids other WHERE other.provider='ozon' AND other.id_type='offer_id' AND other.status='active' AND other.external_id=v.live_offer AND other.variant_id IS DISTINCT FROM v.variant_id);

-- Refresh the inspected card immediately. Other eligible variants continue
-- through their existing catalog-wide hourly schedule.
UPDATE marketplace_price_checks c SET due_at='-infinity'
FROM canonical_product_directory d
WHERE c.variant_id=d.variant_id AND c.channel='wb' AND d.variant_id=194
  AND d.name='Фикус Алтиссима' AND '568791820'=ANY(d.wb_nm_ids);
