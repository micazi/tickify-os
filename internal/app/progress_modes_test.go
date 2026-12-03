package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func TestProgressTypeValidationAndImmutableTotals(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	for _, body := range []map[string]any{
		{"title": "Bad", "sequence": 1, "progress_type": "raw"},
		{"title": "Bad", "sequence": 1, "progress_type": "raw", "raw_total": 0},
		{"title": "Bad", "sequence": 1, "progress_type": "raw", "raw_total": 4, "percentage": 1},
		{"title": "Bad", "sequence": 1, "progress_type": "percentage", "raw_current": 0},
		{"title": "Bad", "sequence": 1, "progress_type": "percentage", "percentage": 101},
		{"title": "Bad", "sequence": 1, "progress_type": "counter"},
		{"title": "Bad", "sequence": 0, "progress_type": "percentage"},
	} {
		contractCall(t, s, "PUT", "/api/v1/progress/bad", body, key, 400)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/raw", map[string]any{"title": "Raw", "sequence": 1, "progress_type": "raw", "raw_total": 100}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/raw", map[string]any{"sequence": 2, "raw_total": 200}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/raw", map[string]any{"sequence": 2, "progress_type": "percentage"}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/raw", map[string]any{"sequence": 2, "raw_current": 1}, key, 200)
	contractCall(t, s, "PUT", "/api/v1/progress/raw.a", map[string]any{"sequence": 1, "title": "Too late", "raw_total": 50}, key, 409)
}
func TestProgressChildFailureParentCompletionAndAtomicRollback(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	contractCall(t, s, "PUT", "/api/v1/progress/root", map[string]any{"title": "Root", "progress_type": "percentage", "sequence": 1, "children": []map[string]any{{"id": "a", "title": "A", "allocation": 60}}}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/root.b", map[string]any{"title": "Over capacity", "sequence": 1, "allocation": 50}, key, 400)
	contractCall(t, s, "GET", "/api/v1/progress/root.b", nil, key, 404)
	contractCall(t, s, "PUT", "/api/v1/progress/root.b", map[string]any{"title": "B", "sequence": 1, "allocation": 40}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/root.a", map[string]any{"sequence": 1, "status": "failed"}, key, 200)
	parent := contractCall(t, s, "GET", "/api/v1/progress/root", nil, key, 200)
	if details(t, parent, "progress")["status"] != "ongoing" {
		t.Fatal(parent)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/root", map[string]any{"sequence": 2, "status": "completed"}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/root", map[string]any{"sequence": 2, "status": "failed"}, key, 200)
	contractCall(t, s, "PUT", "/api/v1/progress/root.b", map[string]any{"sequence": 2, "percentage": 70}, key, 409)
}
func TestChildActivityKeepsParentAliveAndFailurePinExpires(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	now := time.Now()
	uc := s.useCasesAt(now)
	r := entities.ProgressInput{Title: ptr("Root"), Sequence: 1, ProgressType: "raw", RawTotal: ptr(int64(10)), InactivityTimeoutSeconds: ptr(int64(10))}
	_, _, e := uc.Progress.Upsert(context.Background(), key, "root", r)
	if e != nil {
		t.Fatal(e)
	}
	_, _, e = s.useCasesAt(now.Add(8*time.Second)).Progress.Upsert(context.Background(), key, "root.a", entities.ProgressInput{Title: ptr("Child"), RawTotal: ptr(int64(10)), Sequence: 1})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.expireStaleJobs(context.Background(), now.Add(12*time.Second)); e != nil {
		t.Fatal(e)
	}
	parent, e := uc.Progress.Get(context.Background(), key, "root")
	if e != nil || parent.Progress.Status != "ongoing" {
		t.Fatal(parent, e)
	}
	if e = s.expireStaleJobs(context.Background(), now.Add(20*time.Second)); e != nil {
		t.Fatal(e)
	}
	feed, e := s.useCasesAt(now.Add(2*time.Hour)).Feed.List(context.Background(), entities.FeedParams{Limit: 30}, "UTC")
	if e != nil || len(feed.Active) != 0 {
		t.Fatal(feed, e)
	}
}

func TestLongInactivityFailurePinsFromFailureTime(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	now := time.Now()
	_, _, e := s.useCasesAt(now.Add(-3*time.Hour)).Progress.Upsert(context.Background(), key, "long-job", entities.ProgressInput{Title: ptr("Long job"), Sequence: 1, ProgressType: "percentage", InactivityTimeoutSeconds: ptr(int64(7200))})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.expireStaleJobs(context.Background(), now); e != nil {
		t.Fatal(e)
	}
	feed, e := s.useCasesAt(now).Feed.List(context.Background(), entities.FeedParams{Limit: 30}, "UTC")
	if e != nil || len(feed.Active) != 1 || feed.Active[0].Progress.Status != "failed" {
		t.Fatal(feed, e)
	}
}
