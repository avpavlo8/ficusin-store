-- Manual corrections apply only to the same imported supplier row in the same invoice.
CREATE TABLE procurement_invoice_size_corrections (
    order_line_id BIGINT PRIMARY KEY REFERENCES procurement_order_lines(id) ON DELETE CASCADE,
    document_id BIGINT NOT NULL REFERENCES procurement_documents(id) ON DELETE CASCADE,
    source_line INTEGER,
    source_page INTEGER,
    pot_diameter_cm NUMERIC CHECK (pot_diameter_cm > 0),
    height_cm NUMERIC CHECK (height_cm > 0)
);

CREATE OR REPLACE VIEW procurement_invoice_dimensions AS
SELECT l.id AS line_id,
    COALESCE(c.pot_diameter_cm,(l.invoice_components->0->>'potDiameterCm')::numeric,a.pot_diameter_cm,
        CASE WHEN a.id IS NULL OR l.dimensions_reviewed OR l.ordered_qty=0 THEN l.pot_diameter_cm END) AS pot_diameter_cm,
    COALESCE(c.height_cm,(l.invoice_components->0->>'heightCm')::numeric,a.height_cm,
        CASE WHEN a.id IS NULL OR l.dimensions_reviewed OR l.ordered_qty=0 THEN l.height_cm END) AS height_cm
FROM procurement_order_lines l LEFT JOIN procurement_supplier_aliases a ON a.id=l.supplier_alias_id
LEFT JOIN procurement_invoice_size_corrections c ON c.order_line_id=l.id AND c.document_id=l.procurement_document_id
    AND c.source_line IS NOT DISTINCT FROM l.source_line AND c.source_page IS NOT DISTINCT FROM l.source_page;
