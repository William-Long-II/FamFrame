-- Shopping Trips history for Grocery / Store Lists

CREATE TABLE IF NOT EXISTS shopping_trips (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    household_id UUID NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    list_id UUID NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
    label TEXT NOT NULL DEFAULT 'Shopping Trip',
    item_count INTEGER NOT NULL DEFAULT 0,
    completed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_shopping_trips_list ON shopping_trips(list_id, completed_at DESC);

CREATE TABLE IF NOT EXISTS shopping_trip_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trip_id UUID NOT NULL REFERENCES shopping_trips(id) ON DELETE CASCADE,
    text TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_shopping_trip_items_trip ON shopping_trip_items(trip_id);
