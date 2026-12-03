ALTER TABLE procurement_action_batches DROP CONSTRAINT procurement_action_batches_kind_check;
ALTER TABLE procurement_action_batches ADD CONSTRAINT procurement_action_batches_kind_check
  CHECK (kind IN ('receipt','mix_receipt','prices'));

-- A variant can arrive in both documents at different times and costs. Preserve
-- the previously recorded cost when the second delivery is verified.
ALTER TABLE procurement_cost_history ADD COLUMN mix_receipt boolean NOT NULL DEFAULT false;
DROP INDEX procurement_cost_history_receipt_unique;
CREATE UNIQUE INDEX procurement_cost_history_receipt_unique
  ON procurement_cost_history(procurement_order_id,canonical_variant_id,mix_receipt)
  WHERE cost_kind='actual';

-- Rebuild unsent combined previews for orders with mixes on their next prepare.
-- Old dispatched documents retain their payload, identity and readback path.
UPDATE procurement_action_batches b SET status='cancelled',updated_at=now()
WHERE kind='receipt' AND status='draft'
  AND EXISTS (SELECT 1 FROM procurement_order_lines p WHERE p.procurement_order_id=b.procurement_order_id
    AND p.receiving_mode='assortment' AND NOT p.invoice_excluded AND p.reconciliation_status<>'superseded')
  AND NOT EXISTS (SELECT 1 FROM procurement_action_items i WHERE i.batch_id=b.id
    AND (i.status<>'draft' OR i.attempts>0 OR i.external_operation_id<>''));
