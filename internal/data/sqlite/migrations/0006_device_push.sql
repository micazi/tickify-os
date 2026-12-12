-- End-to-end encrypted push through an opt-in push relay.
ALTER TABLE connected_devices ADD COLUMN enc_public_key TEXT NOT NULL DEFAULT '';
-- next statement
ALTER TABLE connected_devices ADD COLUMN push_token TEXT NOT NULL DEFAULT '';
-- next statement
ALTER TABLE connected_devices ADD COLUMN push_env TEXT NOT NULL DEFAULT '' CHECK(push_env IN ('','fcm','apns-sandbox','apns-production'));
-- next statement
ALTER TABLE connected_devices ADD COLUMN push_status TEXT NOT NULL DEFAULT '';
-- next statement
ALTER TABLE connected_devices ADD COLUMN push_updated_at INTEGER NOT NULL DEFAULT 0;
-- next statement
CREATE TABLE push_settings (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	instance_id TEXT NOT NULL DEFAULT '',
	sign_key_enc TEXT NOT NULL DEFAULT '',
	relay_key_enc TEXT NOT NULL DEFAULT '',
	relay_key_prefix TEXT NOT NULL DEFAULT '',
	check_at INTEGER NOT NULL DEFAULT 0,
	check_status TEXT NOT NULL DEFAULT '',
	check_detail TEXT NOT NULL DEFAULT '',
	check_key_name TEXT NOT NULL DEFAULT '',
	check_platforms TEXT NOT NULL DEFAULT '',
	check_plan TEXT NOT NULL DEFAULT '',
	check_monthly_cap INTEGER,
	check_used INTEGER NOT NULL DEFAULT 0
);
-- next statement
INSERT INTO push_settings (id) VALUES (1);
-- next statement
CREATE TABLE push_outbox (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tick_id TEXT NOT NULL,
	event TEXT NOT NULL,
	device_id TEXT NOT NULL REFERENCES connected_devices(id) ON DELETE CASCADE,
	payload TEXT NOT NULL,
	urgent INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	next_attempt_at INTEGER NOT NULL,
	attempts INTEGER NOT NULL DEFAULT 0,
	UNIQUE(tick_id, event, device_id)
);
-- next statement
CREATE INDEX idx_push_outbox_due ON push_outbox(next_attempt_at, id);
