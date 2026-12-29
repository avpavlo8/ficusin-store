-- A reconciled cash desk payment stays a spend, with its original website number retained.
ALTER TABLE gift_actions ADD COLUMN previous_saby_number text
  CHECK (previous_saby_number IS NULL OR (kind='spend' AND receipt IS NOT NULL AND actor IS NOT NULL));
