-- Add connected mobile devices and one-time pairing codes.
CREATE TABLE connected_devices (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	platform TEXT NOT NULL DEFAULT 'unknown' CHECK(platform IN ('ios','android','unknown')),
	app_version TEXT NOT NULL DEFAULT '',
	token_hash TEXT NOT NULL UNIQUE,
	token_prefix TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);
-- next statement
CREATE INDEX idx_connected_devices_created ON connected_devices(created_at DESC, id);
-- next statement
CREATE TABLE device_pairings (
	id TEXT PRIMARY KEY,
	code_hash TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	consumed_at INTEGER,
	device_id TEXT REFERENCES connected_devices(id) ON DELETE SET NULL
);
-- next statement
CREATE INDEX idx_device_pairings_expires ON device_pairings(expires_at);
-- next statement
CREATE INDEX idx_device_pairings_device ON device_pairings(device_id);
