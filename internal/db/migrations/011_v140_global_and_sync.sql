-- FamFrame Migration 011: Global week start day + Immich / watched folder photo sync

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS week_start_day SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS immich_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS immich_api_key_enc BYTEA,
    ADD COLUMN IF NOT EXISTS immich_album_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS immich_last_sync TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS immich_last_error TEXT NOT NULL DEFAULT '';

ALTER TABLE photos
    ADD COLUMN IF NOT EXISTS external_source TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_id TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_photos_household_external
    ON photos (household_id, external_source, external_id)
    WHERE external_source <> '' AND external_id <> '';
