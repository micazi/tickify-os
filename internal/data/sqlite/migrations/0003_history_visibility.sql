ALTER TABLE ticks ADD COLUMN history_hidden_revision INTEGER CHECK(history_hidden_revision > 0);
-- next statement
CREATE INDEX idx_ticks_history_hidden_revision ON ticks(history_hidden_revision) WHERE history_hidden_revision IS NOT NULL;
