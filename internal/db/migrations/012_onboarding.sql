-- FamFrame Migration 012: Guided first-time setup wizard state

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS onboarding_completed BOOLEAN NOT NULL DEFAULT true;
