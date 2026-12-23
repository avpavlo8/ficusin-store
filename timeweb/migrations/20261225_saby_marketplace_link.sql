-- Only newly confirmed marketplace identities enter automatic matching.
ALTER TABLE catalog_editor_remote_links
 ADD COLUMN IF NOT EXISTS saby_match_state text NOT NULL DEFAULT 'legacy',
 ADD COLUMN IF NOT EXISTS saby_match_attempts integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS saby_match_after timestamptz NOT NULL DEFAULT now(),
 ADD COLUMN IF NOT EXISTS saby_match_imported timestamptz,
 ADD COLUMN IF NOT EXISTS saby_match_target text;
ALTER TABLE catalog_editor_remote_links ALTER COLUMN saby_match_state SET DEFAULT 'pending';
