-- FamFrame Migration 004: Reward Quantities/Reset Windows & Shopping List Quantities

ALTER TABLE rewards
    ADD COLUMN IF NOT EXISTS max_redemptions INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS reset_period TEXT NOT NULL DEFAULT 'unlimited',
    ADD COLUMN IF NOT EXISTS limit_scope TEXT NOT NULL DEFAULT 'household';

ALTER TABLE list_items
    ADD COLUMN IF NOT EXISTS quantity TEXT NOT NULL DEFAULT '';

ALTER TABLE shopping_trip_items
    ADD COLUMN IF NOT EXISTS quantity TEXT NOT NULL DEFAULT '';
