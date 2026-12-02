-- Keep the intent even if the provider accepted a request but the reply was lost.
CREATE TABLE editor_field_repairs (
 token text PRIMARY KEY, variant_id bigint NOT NULL, channel text NOT NULL,
 field text NOT NULL, actor_id bigint NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 outcome text NOT NULL DEFAULT 'sending', message text NOT NULL DEFAULT ''
);
CREATE INDEX editor_field_repairs_variant ON editor_field_repairs(variant_id, channel, created_at DESC);
