package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func TestSharedCorePreservesProgressAndDecisionAcrossIndependentPools(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	open := func() *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(3000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	dbA, dbB := open(), open()
	if err := InitSchema(ctx, dbA); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	fixedClock := func() time.Time { return now }
	first := usecases.New(New(dbA), usecases.WithClock(fixedClock))
	second := usecases.New(New(dbB), usecases.WithClock(fixedClock))

	_, key, err := first.Tickers.Create(ctx, "Deployment", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	title, percent := "Build", 10.0
	if _, _, err := first.Progress.Upsert(ctx, key, "job", entities.ProgressInput{
		Title: &title, ProgressType: "percentage", Sequence: 1, Percentage: &percent,
	}); err != nil {
		t.Fatal(err)
	}
	update := func(b *usecases.Bundle, sequence int64) error {
		value := float64(sequence)
		_, _, err := b.Progress.Upsert(ctx, key, "job", entities.ProgressInput{Sequence: sequence, Percentage: &value})
		return err
	}
	progressResults := make(chan error, 2)
	go func() { progressResults <- update(first, 2) }()
	go func() { progressResults <- update(second, 3) }()
	for range 2 {
		if err := <-progressResults; !isConcurrencyResult(err) {
			t.Fatalf("concurrent progress write: %v", err)
		}
	}
	if err := update(second, 3); err != nil {
		t.Fatal(err)
	}
	job, err := first.Progress.Get(ctx, key, "job")
	if err != nil || job.Progress.Sequence != 3 || job.Progress.Percentage != 3 {
		t.Fatalf("progress sequence regressed: %+v, %v", job, err)
	}

	deadline := now.Add(time.Minute).UTC().Format(time.RFC3339Nano)
	decision, _, err := first.Decisions.Create(ctx, key, entities.DecisionInput{
		RequestID: "release", Title: "Release?",
		DeadlineAt: &deadline, Options: []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	decisionResults := make(chan error, 2)
	go func() {
		_, err := first.Decisions.Respond(ctx, decision.ID, "yes", "operator-a")
		decisionResults <- err
	}()
	go func() {
		_, err := second.Decisions.Respond(ctx, decision.ID, "no", "operator-b")
		decisionResults <- err
	}()
	successes := 0
	for range 2 {
		result := <-decisionResults
		if result == nil {
			successes++
		}
		if !isConcurrencyResult(result) {
			t.Fatalf("concurrent decision write: %v", result)
		}
	}
	resolved, err := second.Decisions.Get(ctx, key, decision.ID)
	if err != nil || successes != 1 || resolved.Decision.Status != "chosen" || len(resolved.Decision.Audit) != 2 {
		t.Fatalf("expected one terminal write and audit entry: successes=%d tick=%+v error=%v", successes, resolved, err)
	}
	page, err := second.Feed.List(ctx, entities.FeedParams{Limit: 30}, "UTC")
	if err != nil || len(page.Items) != 1 || len(page.Active) != 1 || len(page.Decisions) != 0 {
		t.Fatalf("unexpected feed snapshot: %+v, %v", page, err)
	}
}

func isConcurrencyResult(err error) bool {
	if err == nil || errors.Is(err, entities.ErrConflict) {
		return true
	}
	var sqliteError interface{ Code() int }
	return errors.As(err, &sqliteError) && sqliteError.Code()&255 == 5
}

func TestSharedStoreSerializesConcurrentTickWritesOnAPool(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(3000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	if err := InitSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	b := usecases.New(New(db))
	_, key, err := b.Tickers.Create(ctx, "Build", "", nil)
	if err != nil {
		t.Fatal(err)
	}

	const operations = 24
	var group sync.WaitGroup
	results := make(chan error, operations)
	together := make(chan struct{})
	for index := range operations {
		group.Go(func() {
			<-together
			if index%2 == 0 {
				_, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Build step"})
				results <- err
				return
			}
			title, percent := "Build step", 10.0
			_, _, err := b.Progress.Upsert(ctx, key, fmt.Sprintf("job-%d", index), entities.ProgressInput{
				Title: &title, ProgressType: "percentage", Sequence: 1, Percentage: &percent,
			})
			results <- err
		})
	}
	close(together)
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Errorf("independent Tick write on the same database pool: %v", err)
		}
	}
	var events int
	if err := db.QueryRow("SELECT COUNT(*) FROM tick_events").Scan(&events); err != nil || events != operations {
		t.Fatalf("expected %d committed events, got %d (%v)", operations, events, err)
	}
}

func TestBatchHydrationPreservesOrderAndNonNilSlices(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := InitSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	b := usecases.New(
		New(db),
		usecases.WithClock(func() time.Time { return now }),
	)
	_, key, err := b.Tickers.Create(ctx, "Batch", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		now = now.Add(time.Second)
		_, err := b.Notifications.Create(ctx, key, entities.Content{Title: fmt.Sprintf("Item %d", i)})
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := b.Feed.List(ctx, entities.FeedParams{Limit: 30}, "UTC")
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("expected 3 items, got %d err=%v", len(page.Items), err)
	}
	if page.Items[0].Title != "Item 2" || page.Items[1].Title != "Item 1" || page.Items[2].Title != "Item 0" {
		t.Fatalf("unexpected feed order: %+v", page.Items)
	}
	if page.Active == nil || page.Decisions == nil {
		t.Fatal("expected non-nil empty slices in FeedPage")
	}
}

func TestFeedSeekIndexPlan(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	position := &feedPositionRow{Created: "2026-11-25T11:00:00.000000000Z", ID: "boundary"}
	for name, filters := range map[string]feedFilterRow{
		"unfiltered": {},
		"combined": {
			Dates:  []feedDateRangeRow{{From: "2026-11-25T00:00:00.000000000Z", Until: "2026-11-26T00:00:00.000000000Z"}},
			Topics: []string{"rare"}, Tickers: []string{"t1"}, Types: []string{"notification"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			query, args := historySQL(feedQueryRow{Limit: 30, Cursor: position, Filters: filters}, position.Created)
			rows, err := store.DB().Query("EXPLAIN QUERY PLAN "+query, args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var a, b, c int
				var detail string
				if err := rows.Scan(&a, &b, &c, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			details := strings.Join(plan, "\n")
			if !strings.Contains(details, "SEARCH t USING INDEX idx_ticks_history") || strings.Contains(details, "USE TEMP B-TREE FOR ORDER BY") {
				t.Fatalf("continuation should seek into the history index: %s", details)
			}
		})
	}
}

func TestOpenWithLoggerPersistenceEvents(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	logger := logging.New(logging.Config{
		Level:  logging.LevelDebug,
		Format: logging.FormatJSON,
		Output: &buf,
	})

	store, err := OpenWithLogger(dir, logger)
	if err != nil {
		t.Fatalf("initial OpenWithLogger: %v", err)
	}
	_ = store.Close()

	store, err = OpenWithLogger(dir, logger)
	if err != nil {
		t.Fatalf("reopen OpenWithLogger: %v", err)
	}
	if _, err := store.DB().Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	if _, err := OpenWithLogger(dir, logger); err == nil {
		t.Fatal("expected incompatible user_version error")
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) < 5 {
		t.Fatalf("expected at least 5 persistence log lines (start, applied, completed, up-to-date, error), got %d:\n%s", len(lines), buf.String())
	}
	var sawInfoStart, sawInfoApplied, sawDebugUpToDate, sawErrorUnsupported bool
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid JSON log: %v", err)
		}
		if rec["category"] != string(logging.CategoryPersistence) {
			t.Fatalf("category = %v, want persistence", rec["category"])
		}
		lvl := fmt.Sprint(rec["level"])
		msg := fmt.Sprint(rec["msg"])
		switch {
		case lvl == "INFO" && strings.Contains(msg, "starting database migrations"):
			sawInfoStart = true
		case lvl == "INFO" && strings.Contains(msg, "applied database migration"):
			sawInfoApplied = true
		case lvl == "DEBUG" && strings.Contains(msg, "up to date"):
			sawDebugUpToDate = true
		case lvl == "ERROR" && strings.Contains(msg, "unsupported newer sqlite schema version"):
			sawErrorUnsupported = true
		}
	}
	if !sawInfoStart || !sawInfoApplied || !sawDebugUpToDate || !sawErrorUnsupported {
		t.Fatalf("missing expected persistence log events (start=%v applied=%v upToDate=%v unsupported=%v):\n%s",
			sawInfoStart, sawInfoApplied, sawDebugUpToDate, sawErrorUnsupported, buf.String())
	}
}

func TestSQLiteTopicsAllowlistsAndUnicodeFeedFilter(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	b := usecases.New(store, usecases.WithClock(func() time.Time { return now }))

	if _, err := b.Topics.Create(ctx, "Café", "Coffee jobs"); err != nil {
		t.Fatalf("create Café: %v", err)
	}
	if _, err := b.Topics.Create(ctx, "ci,build", "Comma topic"); err != nil {
		t.Fatalf("create ci,build: %v", err)
	}
	restricted := true
	ticker, key, err := b.Tickers.CreateWithTopics(ctx, "Worker", "", nil, &restricted, []string{"café", "ci,build"})
	if err != nil {
		t.Fatalf("create ticker with topics: %v", err)
	}
	if !ticker.TopicsRestricted || len(ticker.AllowedTopics) != 2 || ticker.AllowedTopics[0] != "Café" || ticker.AllowedTopics[1] != "ci,build" {
		t.Fatalf("unexpected ticker allowlist (comma safety): %+v", ticker)
	}

	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Brew", Topics: []string{"CAFÉ"}}); err != nil {
		t.Fatalf("notify café: %v", err)
	}
	now = now.Add(time.Second)
	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Build", Topics: []string{"ci,build"}}); err != nil {
		t.Fatalf("notify ci,build: %v", err)
	}

	// Delete Café and verify Unicode filter still finds the historical Tick and ticker remains restricted
	deleted, err := b.Topics.Delete(ctx, "CAFÉ")
	if err != nil || !deleted {
		t.Fatalf("delete CAFÉ: deleted=%v err=%v", deleted, err)
	}
	page, err := b.Feed.List(ctx, entities.FeedParams{Limit: 30, Topics: []string{"café"}}, "UTC")
	if err != nil || len(page.Items) != 1 || page.Items[0].Title != "Brew" || len(page.Items[0].Topics) != 1 || page.Items[0].Topics[0] != "Café" {
		t.Fatalf("unicode feed filter for deleted topic failed: items=%+v err=%v", page.Items, err)
	}
	tickers, err := b.Tickers.List(ctx)
	if err != nil || len(tickers) != 1 || !tickers[0].TopicsRestricted || len(tickers[0].AllowedTopics) != 1 || tickers[0].AllowedTopics[0] != "ci,build" {
		t.Fatalf("expected ci,build remaining on restricted ticker: %+v err=%v", tickers, err)
	}
}
