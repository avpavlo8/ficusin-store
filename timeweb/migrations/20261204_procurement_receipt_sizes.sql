-- Physical receipt measurements are independent of invoiced logistics data.
CREATE TABLE IF NOT EXISTS procurement_receipt_sizes (
    order_line_id BIGINT PRIMARY KEY REFERENCES procurement_order_lines(id) ON DELETE CASCADE,
    document_id BIGINT NOT NULL REFERENCES procurement_documents(id) ON DELETE CASCADE,
    variant_id BIGINT NOT NULL REFERENCES product_variants(id) ON DELETE CASCADE,
    pot_diameter_cm NUMERIC NOT NULL CHECK (pot_diameter_cm > 0),
    height_cm NUMERIC NOT NULL CHECK (height_cm > 0)
);

CREATE OR REPLACE VIEW procurement_invoice_dimensions AS
SELECT l.id AS line_id,
    COALESCE((l.invoice_components->0->>'potDiameterCm')::numeric,a.pot_diameter_cm,
        CASE WHEN a.id IS NULL OR l.dimensions_reviewed OR l.ordered_qty=0 THEN l.pot_diameter_cm END) AS pot_diameter_cm,
    COALESCE((l.invoice_components->0->>'heightCm')::numeric,a.height_cm,
        CASE WHEN a.id IS NULL OR l.dimensions_reviewed OR l.ordered_qty=0 THEN l.height_cm END) AS height_cm
FROM procurement_order_lines l LEFT JOIN procurement_supplier_aliases a ON a.id=l.supplier_alias_id;
