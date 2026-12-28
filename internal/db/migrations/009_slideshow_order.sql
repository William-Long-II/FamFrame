-- FamFrame Migration 009: Photo Frame Slideshow Playback Order ('random', 'newest', 'oldest')

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS screensaver_order TEXT NOT NULL DEFAULT 'random';
