-- The catalogue worker confirms the accounting identity after the invoice was matched.
-- Populate the same IDs that a match to an already-linked site card would have supplied.
CREATE FUNCTION procurement_fill_new_accounting_link() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE procurement_supplier_aliases
     SET matched_saby_id = NEW.saby_id, updated_at = now()
   WHERE canonical_variant_id = NEW.id AND match_status = 'confirmed' AND matched_saby_id IS NULL;

  UPDATE procurement_order_lines l
     SET saby_id = NEW.saby_id, updated_at = now()
    FROM procurement_orders o
   WHERE l.procurement_order_id = o.id AND o.status NOT IN ('received', 'cancelled')
     AND l.canonical_variant_id = NEW.id AND l.saby_id IS NULL
     AND l.match_status = 'confirmed' AND l.receiving_mode = 'catalog'
     AND l.receiving_parent_line_id IS NULL AND NOT l.invoice_excluded
     AND l.reconciliation_status NOT IN ('missing', 'superseded');
  RETURN NEW;
END;
$$;

CREATE TRIGGER procurement_fill_new_accounting_link
AFTER UPDATE OF saby_id ON product_variants
FOR EACH ROW WHEN (NULLIF(OLD.saby_id, '') IS NULL AND NULLIF(NEW.saby_id, '') IS NOT NULL)
EXECUTE FUNCTION procurement_fill_new_accounting_link();
