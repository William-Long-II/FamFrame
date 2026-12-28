-- FamFrame Migration 007: Photo Frame Fit Mode ('blur_fit', 'cover', 'contain')

ALTER TABLE households
    ADD COLUMN IF NOT EXISTS screensaver_fit TEXT NOT NULL DEFAULT 'blur_fit';
