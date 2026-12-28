-- FamFrame Migration 005: Open Family Locations, Saved Places (Geofences), and School Bus Alerts

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS bus_webhook_token TEXT NOT NULL DEFAULT '';

ALTER TABLE family_members
    ADD COLUMN IF NOT EXISTS location_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS bus_aliases TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_family_members_location_token
    ON family_members(location_token) WHERE location_token <> '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_households_bus_webhook_token
    ON households(bus_webhook_token) WHERE bus_webhook_token <> '';

CREATE TABLE IF NOT EXISTS member_locations (
    member_id UUID PRIMARY KEY REFERENCES family_members(id) ON DELETE CASCADE,
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    lat DOUBLE PRECISION NOT NULL,
    lon DOUBLE PRECISION NOT NULL,
    accuracy_m DOUBLE PRECISION NOT NULL DEFAULT 0,
    battery INTEGER NOT NULL DEFAULT -1,
    speed_mps DOUBLE PRECISION NOT NULL DEFAULT 0,
    place_name TEXT NOT NULL DEFAULT '',
    place_icon TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'owntracks',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_member_locations_household ON member_locations(household_id);

CREATE TABLE IF NOT EXISTS saved_places (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    icon TEXT NOT NULL DEFAULT '📍',
    lat DOUBLE PRECISION NOT NULL,
    lon DOUBLE PRECISION NOT NULL,
    radius_m INTEGER NOT NULL DEFAULT 150,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_saved_places_household ON saved_places(household_id);

CREATE TABLE IF NOT EXISTS bus_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    member_id UUID REFERENCES family_members(id) ON DELETE SET NULL,
    member_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'info',
    bus_label TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    raw_message TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_bus_events_household_time ON bus_events(household_id, received_at DESC);
