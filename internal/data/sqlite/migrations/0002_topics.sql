DROP TRIGGER IF EXISTS capture_feed_labels_on_insert;
-- next statement
DROP TRIGGER IF EXISTS capture_feed_labels_on_update;
-- next statement
DROP TABLE IF EXISTS feed_labels;
-- next statement
ALTER TABLE ticks RENAME COLUMN tags_json TO topics_json;
-- next statement
UPDATE ticks SET topics_json='[]' WHERE topics_json IS NULL OR topics_json='' OR topics_json='null';
-- next statement
ALTER TABLE tickers ADD COLUMN topics_restricted INTEGER NOT NULL DEFAULT 0 CHECK(topics_restricted IN (0, 1));
-- next statement
CREATE TABLE topics (
 name_lower TEXT NOT NULL PRIMARY KEY,
 name TEXT NOT NULL UNIQUE,
 description TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL
) WITHOUT ROWID;
-- next statement
CREATE TABLE ticker_allowed_topics (
 ticker_id TEXT NOT NULL REFERENCES tickers(id) ON DELETE CASCADE,
 topic_name_lower TEXT NOT NULL REFERENCES topics(name_lower) ON DELETE CASCADE,
 PRIMARY KEY (ticker_id, topic_name_lower)
) WITHOUT ROWID;
-- next statement
CREATE INDEX idx_ticker_allowed_topics_topic ON ticker_allowed_topics(topic_name_lower);
