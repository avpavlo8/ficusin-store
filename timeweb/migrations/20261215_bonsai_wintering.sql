-- Availability is inherited by descendant categories. Keep recorded product values.
INSERT INTO categories(parent_id, name, slug, sort_order)
SELECT id, 'Бонсай', 'bonsai', 80 FROM categories WHERE slug='indoor-plants'
ON CONFLICT (slug) DO NOTHING;

INSERT INTO category_attributes(category_id,attribute_id,is_required,is_filterable,show_on_pdp,is_badge,sort_order,show_in_summary,summary_position,show_in_characteristics,is_excluded)
SELECT c.id,d.id,false,true,true,false,80,true,8,true,false
FROM categories c CROSS JOIN attribute_definitions d
WHERE c.slug='bonsai' AND d.code='wintering_type'
ON CONFLICT(category_id,attribute_id) DO UPDATE SET is_excluded=false;

DELETE FROM category_attributes a USING categories c, attribute_definitions d
WHERE a.category_id=c.id AND a.attribute_id=d.id AND c.slug<>'bonsai' AND d.code='wintering_type';

UPDATE attribute_definitions SET is_global=false WHERE code='wintering_type' AND is_global;
