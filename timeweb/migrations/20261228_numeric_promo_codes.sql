-- Keep issuance and redemption history, retiring unused codes in the old format.
UPDATE checkout_promo_codes
SET revoked_at = now()
WHERE used_at IS NULL AND revoked_at IS NULL AND code !~ '^[0-9]{5}$';

ALTER TABLE checkout_promo_codes ADD CONSTRAINT active_promo_five_digits
    CHECK (used_at IS NOT NULL OR revoked_at IS NOT NULL OR code ~ '^[0-9]{5}$');
