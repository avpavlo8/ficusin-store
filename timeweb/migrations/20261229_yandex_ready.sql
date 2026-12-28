-- Only new transitions enqueue work. Never dispatch existing ready orders on deploy.
ALTER TABLE yandex_express
    ADD COLUMN IF NOT EXISTS next_check timestamptz,
    ADD COLUMN IF NOT EXISTS retry_until timestamptz,
    ADD COLUMN IF NOT EXISTS dispatch_note text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS accepted_fee bigint;
CREATE INDEX IF NOT EXISTS yandex_dispatch_due ON yandex_express(next_check) WHERE next_check IS NOT NULL;
