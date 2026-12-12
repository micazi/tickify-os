package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func openTestSQLiteDB(t *testing.T, path string, foreignKeys bool) *sql.DB {
	t.Helper()
	fk := "0"
	if foreignKeys {
		fk = "1"
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_busy_timeout=5000&_foreign_keys="+fk+"&_journal_mode=WAL&_synchronous=FULL")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func parsePersistenceLogs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	out := make([]map[string]any, 0, len(lines))
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d invalid JSON: %v\n%s", i, err, line)
		}
		if rec["category"] != string(logging.CategoryPersistence) {
			t.Fatalf("line %d category = %v, want persistence", i, rec["category"])
		}
		out = append(out, rec)
	}
	return out
}

func TestLoadEmbeddedMigrationsAndValidation(t *testing.T) {
	migrations, err := defaultMigrations()
	if err != nil {
		t.Fatalf("defaultMigrations: %v", err)
	}
	if len(migrations) != 7 || migrations[0].Version != 1 || migrations[0].Name != "initial" || migrations[1].Version != 2 || migrations[1].Name != "topics" || migrations[2].Version != 3 || migrations[2].Name != "history_visibility" || migrations[3].Version != 4 || migrations[3].Name != "connected_devices" || migrations[4].Version != 5 || migrations[4].Name != "device_platform_version" || migrations[5].Version != 6 || migrations[5].Name != "device_push" || migrations[6].Version != 7 || migrations[6].Name != "relay_usage_reset" {
		t.Fatalf("unexpected default migrations: %+v", migrations)
	}

	validFS := fstest.MapFS{
		"0002_add_notes.sql": {Data: []byte("ALTER TABLE tickers ADD COLUMN notes TEXT NOT NULL DEFAULT '';")},
		"0001_initial.sql":   {Data: []byte("CREATE TABLE t (id TEXT PRIMARY KEY);")},
	}
	loaded, err := loadEmbeddedMigrations(validFS)
	if err != nil {
		t.Fatalf("loadEmbeddedMigrations valid: %v", err)
	}
	if len(loaded) != 2 || loaded[0].Version != 1 || loaded[1].Version != 2 || loaded[1].Name != "add_notes" {
		t.Fatalf("unexpected loaded order: %+v", loaded)
	}

	invalidCases := []struct {
		name  string
		files fstest.MapFS
	}{
		{
			name:  "empty",
			files: fstest.MapFS{},
		},
		{
			name: "gap in versions",
			files: fstest.MapFS{
				"0001_initial.sql": {Data: []byte("CREATE TABLE t (id TEXT);")},
				"0003_jump.sql":    {Data: []byte("CREATE TABLE u (id TEXT);")},
			},
		},
		{
			name: "duplicate version",
			files: fstest.MapFS{
				"0001_initial.sql": {Data: []byte("CREATE TABLE t (id TEXT);")},
				"0001_dup.sql":     {Data: []byte("CREATE TABLE u (id TEXT);")},
			},
		},
		{
			name: "bad filename",
			files: fstest.MapFS{
				"initial.sql": {Data: []byte("CREATE TABLE t (id TEXT);")},
			},
		},
		{
			name: "comment only sql",
			files: fstest.MapFS{
				"0001_initial.sql": {Data: []byte("-- only comments\n\n")},
			},
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadEmbeddedMigrations(tc.files); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestHasSQLStatementAndExecStatements(t *testing.T) {
	if hasSQLStatement("-- comment only\n   \n-- another") {
		t.Fatal("comment-only segment should return false")
	}
	if !hasSQLStatement("-- leading comment\nCREATE TABLE demo (id TEXT);") {
		t.Fatal("comment-prefixed SQL segment should return true")
	}
	db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "exec.db"), true)
	script := "-- leading comment\nCREATE TABLE demo (id TEXT PRIMARY KEY);\n-- next statement\n-- trailing comment only\n"
	if err := execStatements(context.Background(), db, script); err != nil {
		t.Fatalf("execStatements failed: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='demo'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("demo table not created: count=%d err=%v", count, err)
	}
}

func TestMigrateFreshInitAndIdempotentReopen(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	logger := logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: &buf})

	store, err := OpenWithLogger(dir, logger)
	if err != nil {
		t.Fatalf("OpenWithLogger: %v", err)
	}
	var version, fk int
	if err := store.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 7 {
		t.Fatalf("user_version = %d, err = %v, want 7", version, err)
	}
	if err := store.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, err = %v, want 1", fk, err)
	}
	var migName string
	if err := store.DB().QueryRow(`SELECT name FROM schema_migrations WHERE version = 1`).Scan(&migName); err != nil || migName != "initial" {
		t.Fatalf("schema_migrations v1 = %q, err = %v", migName, err)
	}
	if err := store.DB().QueryRow(`SELECT name FROM schema_migrations WHERE version = 2`).Scan(&migName); err != nil || migName != "topics" {
		t.Fatalf("schema_migrations v2 = %q, err = %v", migName, err)
	}
	_ = store.Close()

	buf.Reset()
	store, err = OpenWithLogger(dir, logger)
	if err != nil {
		t.Fatalf("reopen OpenWithLogger: %v", err)
	}
	_ = store.Close()

	records := parsePersistenceLogs(t, buf.String())
	if len(records) != 1 || records[0]["level"] != "DEBUG" || !strings.Contains(records[0]["msg"].(string), "up to date") {
		t.Fatalf("expected single DEBUG up-to-date log on reopen, got:\n%s", buf.String())
	}
}

func TestMigrateAdoptsPrePhase3V1DatabaseAndUpgrades(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pre_phase3.db")
	db := openTestSQLiteDB(t, path, true)

	// Simulate pre-Phase-3 v1 database: 0001_initial.sql + PRAGMA user_version = 1, NO schema_migrations table.
	v1, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := execStatements(ctx, db, v1[0].SQL); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tickers(id, name, created_at) VALUES('tkr-1', 'Backups', '2026-11-29T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO ticks(id, ticker_id, event_sequence, type, title, priority, created_at, updated_at) VALUES('tick-1', 'tkr-1', 1, 'notification', 'Done', 'normal', '2026-11-29T00:00:00Z', '2026-11-29T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	logger := logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: &buf})
	v2Migrations := []Migration{
		v1[0],
		{
			Version: 2,
			Name:    "add_ticker_note",
			SQL:     `ALTER TABLE tickers ADD COLUMN note TEXT NOT NULL DEFAULT 'migrated';`,
		},
	}
	if err := migrate(ctx, db, v2Migrations, logger, true); err != nil {
		t.Fatalf("migrate pre-Phase-3 v1 -> v2: %v", err)
	}

	var version int
	var name, note, tickTitle string
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 2 {
		t.Fatalf("user_version = %d, err = %v", version, err)
	}
	if err := db.QueryRow(`SELECT name, note FROM tickers WHERE id = 'tkr-1'`).Scan(&name, &note); err != nil || name != "Backups" || note != "migrated" {
		t.Fatalf("ticker row = (%q, %q), err = %v", name, note, err)
	}
	if err := db.QueryRow(`SELECT title FROM ticks WHERE id = 'tick-1'`).Scan(&tickTitle); err != nil || tickTitle != "Done" {
		t.Fatalf("tick row = %q, err = %v", tickTitle, err)
	}
	var migCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version IN (1, 2)`).Scan(&migCount); err != nil || migCount != 2 {
		t.Fatalf("schema_migrations count = %d, err = %v", migCount, err)
	}
	if !strings.Contains(buf.String(), "adopted existing database schema") {
		t.Fatalf("expected adoption persistence log, got:\n%s", buf.String())
	}
}

func TestMigrateMultiStepForwardUpgradeSQLGoAndTableRebuild(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "multi.db")
	db := openTestSQLiteDB(t, path, true)

	v1, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, v1[:1], nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tickers(id, name, created_at) VALUES('tkr-1', 'CI', '2026-11-29T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	migrations := []Migration{
		v1[0],
		{
			Version: 2,
			Name:    "add_label_table",
			SQL:     `CREATE TABLE custom_meta (ticker_id TEXT NOT NULL REFERENCES tickers(id), k TEXT NOT NULL, PRIMARY KEY(ticker_id, k));`,
		},
		{
			Version: 3,
			Name:    "seed_custom_meta_go",
			Run: func(ctx context.Context, tx queryer) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO custom_meta(ticker_id, k) VALUES('tkr-1', 'env')`)
				return err
			},
		},
		{
			Version:            4,
			Name:               "rebuild_tickers_add_env",
			DisableForeignKeys: true,
			SQL: `CREATE TABLE tickers_new (id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, revoked_at TEXT, env TEXT NOT NULL DEFAULT 'prod');
-- next statement
INSERT INTO tickers_new (id, name, description, created_at, revoked_at) SELECT id, name, description, created_at, revoked_at FROM tickers;
-- next statement
DROP TABLE tickers;
-- next statement
ALTER TABLE tickers_new RENAME TO tickers;`,
		},
	}

	if err := migrate(ctx, db, migrations, nil, true); err != nil {
		t.Fatalf("multi-step upgrade failed: %v", err)
	}

	var version, fk, metaCount int
	var env string
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 4 {
		t.Fatalf("user_version = %d, err = %v", version, err)
	}
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, err = %v", fk, err)
	}
	if err := db.QueryRow(`SELECT env FROM tickers WHERE id = 'tkr-1'`).Scan(&env); err != nil || env != "prod" {
		t.Fatalf("rebuilt ticker env = %q, err = %v", env, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM custom_meta WHERE ticker_id = 'tkr-1'`).Scan(&metaCount); err != nil || metaCount != 1 {
		t.Fatalf("custom_meta count = %d, err = %v", metaCount, err)
	}
}

func TestMigrateDisableForeignKeysCheckFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fk_fail.db")
	db := openTestSQLiteDB(t, path, true)

	v1, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, v1[:1], nil, true); err != nil {
		t.Fatal(err)
	}

	badFK := []Migration{
		v1[0],
		{
			Version:            2,
			Name:               "broken_fk_insert",
			DisableForeignKeys: true,
			SQL:                `INSERT INTO ticker_allowed_types(ticker_id, tick_type) VALUES('missing-ticker', 'notification');`,
		},
	}
	err = migrate(ctx, db, badFK, nil, true)
	if err == nil || !strings.Contains(err.Error(), "foreign key") {
		t.Fatalf("expected foreign key check failure, got: %v", err)
	}
	var version, fk, count int
	_ = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	_ = db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	_ = db.QueryRow(`SELECT COUNT(*) FROM ticker_allowed_types`).Scan(&count)
	if version != 1 || fk != 1 || count != 0 {
		t.Fatalf("expected clean rollback (version=1 fk=1 count=0), got version=%d fk=%d count=%d", version, fk, count)
	}
}

func TestMigrateTransactionalRollbackAndPartialMultiStepFailure(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "partial.db")
	db := openTestSQLiteDB(t, path, true)

	v1, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, v1[:1], nil, true); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	logger := logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: &buf})
	failing := []Migration{
		v1[0],
		{
			Version: 2,
			Name:    "good_v2",
			SQL:     `CREATE TABLE v2_ok (id TEXT PRIMARY KEY);`,
		},
		{
			Version: 3,
			Name:    "bad_v3",
			SQL: `CREATE TABLE v3_partial (id TEXT PRIMARY KEY);
-- next statement
THIS IS INVALID SQL;`,
		},
	}
	err = migrate(ctx, db, failing, logger, true)
	if err == nil || !strings.Contains(err.Error(), "v3") || !strings.Contains(err.Error(), "bad_v3") {
		t.Fatalf("expected clear v3 failure error, got: %v", err)
	}

	var version, v2Exists, v3Exists int
	_ = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	_ = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='v2_ok'`).Scan(&v2Exists)
	_ = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='v3_partial'`).Scan(&v3Exists)
	if version != 2 || v2Exists != 1 || v3Exists != 0 {
		t.Fatalf("partial multi-step state unexpected: version=%d v2=%d v3=%d", version, v2Exists, v3Exists)
	}
	records := parsePersistenceLogs(t, buf.String())
	sawError := false
	for _, rec := range records {
		if rec["level"] == "ERROR" {
			sawError = true
		}
	}
	if !sawError {
		t.Fatalf("expected ERROR persistence log on migration failure:\n%s", buf.String())
	}
}

func TestMigrateGuardsRejectWithoutModifyingDatabase(t *testing.T) {
	ctx := context.Background()
	v1, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("legacy unversioned database", func(t *testing.T) {
		db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "legacy.db"), true)
		if _, err := db.Exec(`CREATE TABLE legacy_marker (v TEXT); INSERT INTO legacy_marker(v) VALUES('keep');`); err != nil {
			t.Fatal(err)
		}
		err := migrate(ctx, db, v1, nil, true)
		if err == nil || !strings.Contains(err.Error(), "reset") {
			t.Fatalf("expected error containing reset, got: %v", err)
		}
		var v string
		if err := db.QueryRow(`SELECT v FROM legacy_marker`).Scan(&v); err != nil || v != "keep" {
			t.Fatalf("legacy database was altered: %q, %v", v, err)
		}
	})

	t.Run("future schema version rejected", func(t *testing.T) {
		db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "future.db"), true)
		if err := migrate(ctx, db, v1, nil, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
			t.Fatal(err)
		}
		err := migrate(ctx, db, v1, nil, true)
		if err == nil || !strings.Contains(err.Error(), "99") {
			t.Fatalf("expected future version error, got: %v", err)
		}
	})

	t.Run("negative user_version rejected", func(t *testing.T) {
		db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "neg.db"), true)
		if _, err := db.Exec(`PRAGMA user_version = -1`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(ctx, db, v1, nil, true); err == nil {
			t.Fatal("expected error for negative user_version")
		}
	})

	t.Run("empty versioned database rejected", func(t *testing.T) {
		db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "empty_ver.db"), true)
		if _, err := db.Exec(`PRAGMA user_version = 1`); err != nil {
			t.Fatal(err)
		}
		if err := migrate(ctx, db, v1, nil, true); err == nil {
			t.Fatal("expected error for empty database with user_version=1")
		}
	})

	t.Run("user_version and schema_migrations mismatch rejected", func(t *testing.T) {
		db := openTestSQLiteDB(t, filepath.Join(t.TempDir(), "mismatch.db"), true)
		if err := migrate(ctx, db, v1, nil, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES(99, 'ghost', '2026-11-29T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
		err := migrate(ctx, db, v1, nil, true)
		if err == nil || !strings.Contains(err.Error(), "mismatch") {
			t.Fatalf("expected mismatch error, got: %v", err)
		}
	})

	t.Run("errors wrap cleanly without nil panic", func(t *testing.T) {
		if err := validateMigrations(nil); !errors.Is(err, err) || err == nil {
			t.Fatal("expected non-nil error for empty migrations")
		}
	})
}

func TestMigrateV1ToV2TopicsUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tickify.db")

	allMigrations, err := defaultMigrations()
	if err != nil {
		t.Fatalf("defaultMigrations: %v", err)
	}
	v1Only := allMigrations[:1]

	db := openTestSQLiteDB(t, dbPath, true)
	if err := migrate(ctx, db, v1Only, nil, true); err != nil {
		t.Fatalf("init v1: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO tickers(id, name, description, created_at) VALUES('tk1', 'Backup', '', '2026-11-28T00:00:00Z');
		INSERT INTO ticks(id, ticker_id, event_sequence, type, title, priority, tags_json, created_at, updated_at)
			VALUES('t1', 'tk1', 1, 'notification', 'Done', 'normal', '["ops","Café"]', '2026-11-28T00:00:00Z', '2026-11-28T00:00:00Z');
		INSERT INTO ticks(id, ticker_id, event_sequence, type, title, priority, tags_json, created_at, updated_at)
			VALUES('t2', 'tk1', 2, 'notification', 'NullTags', 'normal', 'null', '2026-11-28T00:00:01Z', '2026-11-28T00:00:01Z');
		INSERT INTO ticks(id, ticker_id, event_sequence, type, title, priority, tags_json, created_at, updated_at)
			VALUES('t3', 'tk1', 3, 'progress', 'Pending', 'normal', '[" Café "]', '2026-11-28T00:00:02Z', '2026-11-28T00:00:02Z');
		INSERT INTO progress_ticks(tick_id, ticker_id, external_id, progress_type, status, client_sequence, request_hash, last_activity_at)
			VALUES('t3', 'tk1', 'legacy', 'percentage', 'ongoing', 1, 'version-1', '2026-11-28T00:00:02Z');
		INSERT INTO ticker_allowed_types(ticker_id,tick_type) VALUES('tk1','progress');
		INSERT INTO tick_events(event_sequence,tick_id,created_at) VALUES(3,'t3','2026-11-28T00:00:02Z');
	`); err != nil {
		t.Fatalf("seed v1 data: %v", err)
	}
	const fixtureKey = "migration-test-key"
	if _, err := db.Exec(`INSERT INTO ticker_keys(id,ticker_id,key_hash,key_prefix,created_at) VALUES('key1','tk1',?,'migration-test','2026-11-28T00:00:00Z')`, entities.TickerKeyDigest(fixtureKey)); err != nil {
		t.Fatalf("seed v1 Ticker key: %v", err)
	}
	_ = db.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("upgrade v1 -> v2: %v", err)
	}
	defer store.Close()

	var version int
	if err := store.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 7 {
		t.Fatalf("user_version = %d, err = %v, want 7", version, err)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='feed_labels'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("feed_labels should be dropped: count=%d err=%v", count, err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'capture_feed_labels%'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("feed_labels triggers should be dropped: count=%d err=%v", count, err)
	}
	var topics1, topics2 string
	if err := store.DB().QueryRow(`SELECT topics_json FROM ticks WHERE id='t1'`).Scan(&topics1); err != nil || topics1 != `["ops","Café"]` {
		t.Fatalf("t1 topics_json = %q, err = %v", topics1, err)
	}
	if err := store.DB().QueryRow(`SELECT topics_json FROM ticks WHERE id='t2'`).Scan(&topics2); err != nil || topics2 != `[]` {
		t.Fatalf("t2 topics_json = %q, err = %v, want []", topics2, err)
	}
	uc := usecases.New(store)
	page, err := uc.Feed.List(ctx, entities.FeedParams{Limit: 30, Topics: []string{"CAFÉ"}}, "UTC")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "t1" {
		t.Fatalf("Unicode filter on migrated Ticks: items=%+v err=%v", page.Items, err)
	}
	update, _, err := uc.Progress.Upsert(ctx, fixtureKey, "legacy", entities.ProgressInput{Sequence: 2})
	if err != nil || len(update.Topics) != 1 || update.Topics[0] != " Café " {
		t.Fatalf("omitted topics on migrated Progress: topics=%q err=%v", update.Topics, err)
	}
	trimmed := []string{"Café"}
	if _, _, err := uc.Progress.Upsert(ctx, fixtureKey, "legacy", entities.ProgressInput{Sequence: 3, Topics: &trimmed}); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("changing migrated topic whitespace: err=%v, want conflict", err)
	}
	var restricted int
	if err := store.DB().QueryRow(`SELECT topics_restricted FROM tickers WHERE id='tk1'`).Scan(&restricted); err != nil || restricted != 0 {
		t.Fatalf("topics_restricted = %d, err = %v, want 0", restricted, err)
	}
	if _, err := store.DB().Exec(`
		INSERT INTO topics(name_lower, name, description, created_at) VALUES('ops', 'Ops', 'Operations', '2026-11-29T00:00:00Z');
		UPDATE tickers SET topics_restricted = 1 WHERE id = 'tk1';
		INSERT INTO ticker_allowed_topics(ticker_id, topic_name_lower) VALUES('tk1', 'ops');
		DELETE FROM topics WHERE name_lower = 'ops';
	`); err != nil {
		t.Fatalf("verify cascade delete: %v", err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM ticker_allowed_topics WHERE ticker_id='tk1'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("ticker_allowed_topics should cascade delete: count=%d err=%v", count, err)
	}
	if err := store.DB().QueryRow(`SELECT topics_restricted FROM tickers WHERE id='tk1'`).Scan(&restricted); err != nil || restricted != 1 {
		t.Fatalf("topics_restricted should stay 1 after topic deletion: %d err=%v", restricted, err)
	}
}

func TestMigrateV2ToV3KeepsHistoryVisible(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	migrations, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	db := openTestSQLiteDB(t, filepath.Join(dir, "tickify.db"), true)
	if err := migrate(ctx, db, migrations[:2], nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO tickers(id,name,created_at) VALUES('ticker','Legacy','2026-11-28T00:00:00Z');
		INSERT INTO ticks(id,ticker_id,type,title,priority,created_at,updated_at) VALUES
			('notice','ticker','notification','Notice','normal','2026-11-28T00:00:00Z','2026-11-28T00:00:00Z'),
			('decision','ticker','decision','Decision','normal','2026-11-28T00:00:00Z','2026-11-28T00:00:00Z'),
			('progress','ticker','progress','Progress','normal','2026-11-28T00:00:00Z','2026-11-28T00:00:00Z');
		INSERT INTO decisions(tick_id,ticker_id,request_id,request_hash,await_mode,deadline_at,status)
			VALUES('decision','ticker','decision','decision-hash',0,'2026-11-28T01:00:00Z','chosen');
		INSERT INTO progress_ticks(tick_id,ticker_id,external_id,progress_type,status,client_sequence,request_hash,last_activity_at)
			VALUES('progress','ticker','job','percentage','completed',1,'progress-hash','2026-11-28T00:00:00Z');
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := feedRepo{q: store.DB()}
	page, _, err := repo.QueryFeed(ctx, entities.FeedQuery{Limit: 30}, "")
	if err != nil || page.HistoryRevision != 0 || len(page.Items) != 3 {
		t.Fatalf("migrated page = %+v, %v", page, err)
	}
	const query = `EXPLAIN QUERY PLAN SELECT COALESCE(MAX(history_hidden_revision),0)
		FROM ticks WHERE history_hidden_revision IS NOT NULL`
	var id, parent, aux int
	var detail string
	if err := store.DB().QueryRow(query).Scan(&id, &parent, &aux, &detail); err != nil || !strings.Contains(detail, "idx_ticks_history_hidden_revision") {
		t.Fatalf("revision query plan = %s, %v", detail, err)
	}
}

func TestUpgradeV3ToV4ConnectedDevices(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "tickify.db")

	migrations, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	db := openTestSQLiteDB(t, path, true)
	if err := migrate(ctx, db, migrations[:3], nil, true); err != nil {
		t.Fatalf("seed v3: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO admin_account(id, username, password_hash, time_zone) VALUES(1, 'admin', 'hash', 'Europe/Rome')`); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	_ = db.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("upgrade v3 -> v4: %v", err)
	}
	defer store.Close()

	var version int
	if err := store.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 7 {
		t.Fatalf("user_version = %d, err = %v, want 7", version, err)
	}
	var username string
	if err := store.DB().QueryRow(`SELECT username FROM admin_account WHERE id = 1`).Scan(&username); err != nil || username != "admin" {
		t.Fatalf("admin_account preserved = %q, err = %v", username, err)
	}
	for _, table := range []string{"connected_devices", "device_pairings"} {
		var count int
		if err := store.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("missing table %s: count=%d err=%v", table, count, err)
		}
	}
}

func TestUpgradeV4ToV5DevicePlatformVersion(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "tickify.db")

	migrations, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	db := openTestSQLiteDB(t, path, true)
	if err := migrate(ctx, db, migrations[:4], nil, true); err != nil {
		t.Fatalf("seed v4: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO connected_devices (id, name, platform, app_version, token_hash, token_prefix, created_at, last_seen_at)
		VALUES ('dev-legacy', 'Old Phone', 'android', '1.0.0', 'hash-legacy', 'tkd_legacy', 1000, 1000)
	`); err != nil {
		t.Fatalf("seed legacy device: %v", err)
	}
	_ = db.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("upgrade v4 -> v5: %v", err)
	}
	defer store.Close()

	var version int
	if err := store.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 7 {
		t.Fatalf("user_version = %d, err = %v, want 7", version, err)
	}

	var legacyPlatformVersion string
	if err := store.DB().QueryRow(`SELECT platform_version FROM connected_devices WHERE id = 'dev-legacy'`).Scan(&legacyPlatformVersion); err != nil || legacyPlatformVersion != "" {
		t.Fatalf("legacy platform_version = %q, err = %v, want empty string", legacyPlatformVersion, err)
	}

	if _, err := store.DB().Exec(`
		INSERT INTO connected_devices (id, name, platform, platform_version, app_version, token_hash, token_prefix, created_at, last_seen_at)
		VALUES ('dev-new', 'Pixel 9', 'android', '15', '1.2.3', 'hash-new', 'tkd_new', 2000, 2000)
	`); err != nil {
		t.Fatalf("insert v5 device: %v", err)
	}
}

func TestUpgradeV5ToV6DevicePush(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "tickify.db")
	migrations, err := defaultMigrations()
	if err != nil {
		t.Fatal(err)
	}
	db := openTestSQLiteDB(t, path, true)
	if err := migrate(ctx, db, migrations[:5], nil, true); err != nil {
		t.Fatalf("seed v5: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO connected_devices (id, name, platform, platform_version, app_version, token_hash, token_prefix, created_at, last_seen_at)
		VALUES ('dev-legacy', 'Old Phone', 'android', '14', '1.0.0', 'hash-legacy', 'tkd_legacy', 1000, 1000)
	`); err != nil {
		t.Fatalf("seed legacy device: %v", err)
	}
	_ = db.Close()

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("upgrade v5 -> v6: %v", err)
	}
	defer store.Close()

	var encKey, token, env string
	if err := store.DB().QueryRow(`SELECT enc_public_key, push_token, push_env FROM connected_devices WHERE id = 'dev-legacy'`).Scan(&encKey, &token, &env); err != nil || encKey != "" || token != "" || env != "" {
		t.Fatalf("legacy push columns = %q %q %q, err = %v", encKey, token, env, err)
	}
	var settings int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM push_settings WHERE id = 1 AND relay_key_enc = ''`).Scan(&settings); err != nil || settings != 1 {
		t.Fatalf("push_settings rows = %d, err = %v", settings, err)
	}
	if _, err := store.DB().Exec(`UPDATE connected_devices SET push_env = 'bogus' WHERE id = 'dev-legacy'`); err == nil {
		t.Fatal("expected push_env CHECK constraint to reject an unknown env")
	}
	if _, err := store.DB().Exec(`INSERT INTO push_outbox (tick_id, event, device_id, payload, created_at, next_attempt_at) VALUES ('t1', 'test', 'dev-legacy', '{}', 1, 1)`); err != nil {
		t.Fatalf("insert outbox: %v", err)
	}
	if _, err := store.DB().Exec(`DELETE FROM connected_devices WHERE id = 'dev-legacy'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM push_outbox`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("outbox rows after device delete = %d, err = %v (want cascade)", left, err)
	}
}
