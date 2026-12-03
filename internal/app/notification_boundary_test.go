package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/data/sqlite"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func TestNotificationPublishesOnlyAfterCommit(t *testing.T) {
	s := newTestServer(t, t.TempDir())
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)
	if w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": "reject"}, cookie, ""); w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": "committed"}, cookie, ""); w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	updates, unsub := s.hub.Subscribe()
	defer unsub()
	if _, err := s.store.DB().Exec(`CREATE TABLE notification_test_commit (
		tick_id TEXT REFERENCES ticks(id) DEFERRABLE INITIALLY DEFERRED
	); CREATE TRIGGER notification_test_commit_failure AFTER INSERT ON tick_events
	BEGIN INSERT INTO notification_test_commit(tick_id) VALUES ('missing'); END`); err != nil {
		t.Fatal(err)
	}

	w := request(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Reject", "topics": []string{"reject"}}, nil, key)
	if w.Code != 500 {
		t.Fatalf("expected commit rejection, got %d: %s", w.Code, w.Body.String())
	}
	select {
	case event := <-updates:
		t.Fatalf("published an uncommitted Notification: %+v", event)
	default:
	}
	feed := readFeedPage(t, s, cookie, nil)
	if len(feed.Items) != 0 || feed.EventSequence != 0 {
		t.Fatalf("uncommitted Notification reached feed: %+v", feed)
	}

	if _, err := s.store.DB().Exec("DROP TRIGGER notification_test_commit_failure"); err != nil {
		t.Fatal(err)
	}
	w = request(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Commit", "topics": []string{"committed"}}, nil, key)
	if w.Code != 201 {
		t.Fatalf("expected committed Notification, got %d: %s", w.Code, w.Body.String())
	}
	created := decode[Tick](t, w)
	select {
	case event := <-updates:
		if event.Tick.ID != created.ID || event.Tick.EventSequence != created.EventSequence || event.Refresh {
			t.Fatalf("wrong live event: %+v", event)
		}
	default:
		t.Fatal("missing live event after commit")
	}
	feed = readFeedPage(t, s, cookie, nil)
	if len(feed.Items) != 1 || feed.Items[0].ID != created.ID || feed.EventSequence != created.EventSequence {
		t.Fatalf("wrong committed feed: %+v", feed)
	}
}

func TestNotificationConcurrentDatabaseHandles(t *testing.T) {
	dir := t.TempDir()
	s := newTestServer(t, dir)
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)
	secondStore, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer secondStore.Close()
	firstCore := usecases.New(s.store)
	secondCore := usecases.New(secondStore)
	start := make(chan struct{})
	results := make(chan error, 2)
	for i, bundle := range []*usecases.Bundle{firstCore, secondCore} {
		go func() {
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for tick := range 12 {
				if _, err := bundle.Notifications.Create(ctx, key, entities.Content{Title: fmt.Sprintf("Writer %d item %d", i, tick)}); err != nil {
					results <- err
					return
				}
			}
			results <- nil
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	feed := readFeedPage(t, s, cookie, nil)
	if len(feed.Items) != 24 || feed.EventSequence != 24 {
		t.Fatalf("want 24 committed notifications, got %d items at sequence %d", len(feed.Items), feed.EventSequence)
	}
}
