-- FamFrame Migration 006: Kitchen Today Dashboard, Fridge Notes/Countdowns, and In-App OAuth Credentials

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS default_view TEXT NOT NULL DEFAULT 'today',
    ADD COLUMN IF NOT EXISTS google_client_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS google_client_secret_enc BYTEA,
    ADD COLUMN IF NOT EXISTS microsoft_client_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS microsoft_client_secret_enc BYTEA,
    ADD COLUMN IF NOT EXISTS microsoft_tenant_id TEXT NOT NULL DEFAULT 'common';

CREATE TABLE IF NOT EXISTS family_notes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    kind TEXT NOT NULL DEFAULT 'note',
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    icon TEXT NOT NULL DEFAULT '📌',
    color TEXT NOT NULL DEFAULT '#F59E0B',
    target_date DATE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_family_notes_household ON family_notes(household_id, created_at DESC);
