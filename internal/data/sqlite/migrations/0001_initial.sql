-- Fresh development schema; no historical schema migrations.
CREATE TABLE tickers (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, revoked_at TEXT
);
-- next statement
CREATE TABLE ticker_keys (
 id TEXT PRIMARY KEY, ticker_id TEXT NOT NULL REFERENCES tickers(id), key_hash TEXT NOT NULL UNIQUE, key_prefix TEXT NOT NULL, created_at TEXT NOT NULL
);
-- next statement
CREATE TABLE ticker_allowed_types (
 ticker_id TEXT NOT NULL REFERENCES tickers(id), tick_type TEXT NOT NULL CHECK(tick_type IN ('notification','decision','progress')), PRIMARY KEY(ticker_id,tick_type)
);
-- next statement
CREATE TABLE ticks (
 id TEXT PRIMARY KEY, ticker_id TEXT NOT NULL REFERENCES tickers(id), event_sequence INTEGER NOT NULL DEFAULT 0,
 type TEXT NOT NULL CHECK(type IN ('notification','decision','progress')), title TEXT NOT NULL CHECK(length(title)>0), message TEXT NOT NULL DEFAULT '',
 image_url TEXT NOT NULL DEFAULT '', priority TEXT NOT NULL CHECK(priority IN ('normal','high','urgent')), tags_json TEXT NOT NULL DEFAULT '[]', url TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
-- next statement
CREATE INDEX idx_ticks_feed ON ticks(event_sequence DESC);
-- next statement
CREATE INDEX idx_ticks_history ON ticks ((substr(created_at,1,19) || '.' || substr(rtrim(substr(created_at,21),'Z') || '000000000',1,9) || 'Z') DESC, id DESC);
-- next statement
CREATE TABLE tick_events (
 event_sequence INTEGER PRIMARY KEY AUTOINCREMENT, tick_id TEXT NOT NULL REFERENCES ticks(id), created_at TEXT NOT NULL
);
-- next statement
CREATE TABLE progress_ticks (
 tick_id TEXT PRIMARY KEY REFERENCES ticks(id), ticker_id TEXT NOT NULL REFERENCES tickers(id), external_id TEXT NOT NULL,
 parent_tick_id TEXT REFERENCES progress_ticks(tick_id), progress_type TEXT NOT NULL CHECK(progress_type IN ('raw','percentage')),
 raw_total INTEGER, raw_current INTEGER, percentage REAL NOT NULL DEFAULT 0 CHECK(percentage>=0 AND percentage<=100), allocation REAL,
 status TEXT NOT NULL CHECK(status IN ('ongoing','completed','failed')), client_sequence INTEGER NOT NULL,
 request_hash TEXT NOT NULL, inactivity_timeout_seconds INTEGER NOT NULL DEFAULT 600, last_activity_at TEXT NOT NULL, acknowledged INTEGER NOT NULL DEFAULT 0,
 UNIQUE(ticker_id,external_id), CHECK((progress_type='raw' AND raw_total>0 AND raw_current>=0 AND raw_current<=raw_total AND allocation IS NULL) OR (progress_type='percentage' AND raw_total IS NULL AND raw_current IS NULL))
);
-- next statement
CREATE INDEX idx_progress_parent ON progress_ticks(parent_tick_id);
-- next statement
CREATE TABLE decisions (
 tick_id TEXT PRIMARY KEY REFERENCES ticks(id), ticker_id TEXT NOT NULL REFERENCES tickers(id), request_id TEXT NOT NULL, request_hash TEXT NOT NULL,
 await_mode INTEGER NOT NULL, timeout_seconds INTEGER, deadline_at TEXT NOT NULL, default_option TEXT,
 status TEXT NOT NULL CHECK(status IN ('awaiting_decision','chosen','timed_out','cancelled')), selected_option TEXT,
 resolved_by TEXT, resolution_reason TEXT, resolved_at TEXT, UNIQUE(ticker_id,request_id)
);
-- next statement
CREATE INDEX idx_decisions_deadline ON decisions(status,deadline_at);
-- next statement
CREATE TABLE decision_options (
 decision_id TEXT NOT NULL REFERENCES decisions(tick_id), option_id TEXT NOT NULL, label TEXT NOT NULL, position INTEGER NOT NULL,
 PRIMARY KEY(decision_id,option_id)
);
-- next statement
CREATE TABLE decision_audit (
 id INTEGER PRIMARY KEY AUTOINCREMENT, decision_id TEXT NOT NULL REFERENCES decisions(tick_id), event TEXT NOT NULL, actor TEXT NOT NULL, option_id TEXT, at TEXT NOT NULL
);
-- next statement
CREATE TABLE feed_labels (name TEXT NOT NULL PRIMARY KEY) WITHOUT ROWID;
-- next statement
CREATE TRIGGER capture_feed_labels_on_insert AFTER INSERT ON ticks
BEGIN
 INSERT INTO feed_labels(name)
 SELECT label.value FROM json_each(NEW.tags_json) label WHERE label.type='text'
 ON CONFLICT(name) DO NOTHING;
END;
-- next statement
CREATE TRIGGER capture_feed_labels_on_update AFTER UPDATE OF tags_json ON ticks
WHEN NEW.tags_json IS NOT OLD.tags_json
BEGIN
 INSERT INTO feed_labels(name)
 SELECT label.value FROM json_each(NEW.tags_json) label WHERE label.type='text'
 ON CONFLICT(name) DO NOTHING;
END;
-- next statement
CREATE TABLE admin_account (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 username TEXT NOT NULL,
 password_hash TEXT NOT NULL,
 session_version INTEGER NOT NULL DEFAULT 1,
 totp_secret TEXT NOT NULL DEFAULT '',
 totp_pending TEXT NOT NULL DEFAULT '',
 totp_pending_expires INTEGER NOT NULL DEFAULT 0,
 totp_last_step INTEGER NOT NULL DEFAULT -1,
 language TEXT NOT NULL DEFAULT 'en',
 theme_mode TEXT NOT NULL DEFAULT 'system',
 time_zone TEXT NOT NULL DEFAULT 'UTC'
);
-- next statement
CREATE TABLE admin_sessions (
 token_hash TEXT PRIMARY KEY,
 session_version INTEGER NOT NULL,
 user_agent TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL,
 expires_at INTEGER NOT NULL
);
-- next statement
CREATE TABLE admin_recovery_codes (hash TEXT PRIMARY KEY);
-- next statement
CREATE TABLE appearance (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 light_primary TEXT NOT NULL DEFAULT '#007A3D',
 dark_primary TEXT NOT NULL DEFAULT '#69DB9A',
 logo_light BLOB,
 logo_light_mime TEXT NOT NULL DEFAULT '',
 logo_dark BLOB,
 logo_dark_mime TEXT NOT NULL DEFAULT '',
 version INTEGER NOT NULL DEFAULT 1
);
-- next statement
INSERT OR IGNORE INTO appearance (id) VALUES (1);
