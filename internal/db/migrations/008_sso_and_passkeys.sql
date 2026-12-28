-- FamFrame Migration 008: SSO (Google, Microsoft, Generic OIDC) & WebAuthn Passkeys

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS oidc_issuer_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oidc_display_name TEXT NOT NULL DEFAULT 'SSO',
    ADD COLUMN IF NOT EXISTS oidc_client_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS oidc_client_secret_enc BYTEA;

CREATE TABLE IF NOT EXISTS user_passkeys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    name TEXT NOT NULL DEFAULT 'Passkey',
    credential_id BYTEA NOT NULL UNIQUE,
    credential_json JSONB NOT NULL,
    last_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_user_passkeys_user ON user_passkeys(user_id);
CREATE INDEX IF NOT EXISTS idx_user_passkeys_household ON user_passkeys(household_id);
