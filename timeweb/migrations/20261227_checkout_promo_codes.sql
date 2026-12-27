CREATE TABLE checkout_promo_codes (
    code text PRIMARY KEY,
    percent smallint NOT NULL CHECK (percent BETWEEN 1 AND 90),
    created_by bigint REFERENCES customers(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    revoked_by bigint REFERENCES customers(id) ON DELETE SET NULL,
    order_number text UNIQUE,
    used_at timestamptz,
    CHECK ((used_at IS NULL) = (order_number IS NULL)),
    CHECK (used_at IS NULL OR revoked_at IS NULL)
);
CREATE INDEX checkout_promo_created ON checkout_promo_codes(created_at DESC);
