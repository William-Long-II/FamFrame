-- FamFrame Migration 010: Photo content hash for duplicate detection & slideshow deduplication

ALTER TABLE photos
    ADD COLUMN IF NOT EXISTS content_hash TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_photos_household_hash
    ON photos (household_id, content_hash)
    WHERE content_hash <> '';
