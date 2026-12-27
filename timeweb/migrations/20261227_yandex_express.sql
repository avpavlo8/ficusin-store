CREATE TABLE IF NOT EXISTS yandex_express (
    order_id BIGINT PRIMARY KEY REFERENCES orders(id) ON DELETE CASCADE,
    quote JSONB NOT NULL,
    unit TEXT NOT NULL DEFAULT '',
    request_key TEXT NOT NULL UNIQUE,
    tracking TEXT NOT NULL DEFAULT '',
    claim_id TEXT UNIQUE,
    accepted BOOLEAN NOT NULL DEFAULT FALSE
);
