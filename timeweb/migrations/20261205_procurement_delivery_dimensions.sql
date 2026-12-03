-- An estimate is specific to the supplier document row. It never becomes a
-- product attribute, an invoice correction or a warehouse measurement.
CREATE TABLE procurement_delivery_estimates (
    order_line_id bigint PRIMARY KEY REFERENCES procurement_order_lines(id) ON DELETE CASCADE,
    document_id bigint NOT NULL REFERENCES procurement_documents(id) ON DELETE CASCADE,
    source_page integer,
    source_line integer,
    pot_diameter_cm numeric CHECK (pot_diameter_cm > 0),
    height_cm numeric CHECK (height_cm > 0),
    CHECK (pot_diameter_cm IS NOT NULL OR height_cm IS NOT NULL)
);

CREATE VIEW procurement_delivery_dimensions AS
SELECT l.id AS line_id,
    COALESCE(i.pot_diameter_cm, NULLIF(variant_numeric_attribute(l.canonical_variant_id, 'pot_diameter_cm'),0), e.pot_diameter_cm) AS pot_diameter_cm,
    COALESCE(i.height_cm, NULLIF(variant_numeric_attribute(l.canonical_variant_id, 'height_cm'),0), e.height_cm) AS height_cm
FROM procurement_order_lines l
JOIN procurement_invoice_dimensions i ON i.line_id=l.id
LEFT JOIN procurement_delivery_estimates e ON e.order_line_id=l.id AND e.document_id=l.procurement_document_id
    AND e.source_page IS NOT DISTINCT FROM l.source_page AND e.source_line IS NOT DISTINCT FROM l.source_line;
