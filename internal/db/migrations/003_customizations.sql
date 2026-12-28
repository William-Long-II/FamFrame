-- Household Appearance, Clock Format, Reward Currency, and Star Adjustments

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS accent_color TEXT NOT NULL DEFAULT 'terracotta',
    ADD COLUMN IF NOT EXISTS clock_24h BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS reward_unit TEXT NOT NULL DEFAULT 'Stars',
    ADD COLUMN IF NOT EXISTS reward_icon TEXT NOT NULL DEFAULT '★';

ALTER TABLE reward_redemptions
    ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'redeem';
