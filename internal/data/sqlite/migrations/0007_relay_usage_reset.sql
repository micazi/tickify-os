-- When the relay's monthly usage resets (unix seconds, UTC), as the relay reported it.
ALTER TABLE push_settings ADD COLUMN check_resets_at INTEGER NOT NULL DEFAULT 0;
