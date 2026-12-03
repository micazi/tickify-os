package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/server"
)

func progressFeed(t *testing.T, s *Server, cookie *http.Cookie) server.FeedPageResponse {
	t.Helper()
	w := accountRequest(t, s, "GET", "/api/v1/feed", nil, cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	return decode[server.FeedPageResponse](t, w)
}
func TestProgressLifecycleRestartAndMetadata(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	_, key := contractTicker(t, s, []string{"progress"})
	cookie := login(t, s)
	first := contractCall(t, s, "PUT", "/api/v1/progress/backup", map[string]any{"title": "Backup", "progress_type": "percentage", "percentage": 10.5, "sequence": 1, "message": "Copying", "image_url": "https://example.com/a.png", "priority": "urgent"}, key, 201)
	second := contractCall(t, s, "PUT", "/api/v1/progress/backup", map[string]any{"sequence": 2, "percentage": 50}, key, 200)
	if first["id"] != second["id"] || second["message"] != "Copying" || second["priority"] != "urgent" {
		t.Fatal(second)
	}
	feed := progressFeed(t, s, cookie)
	if len(feed.Items) != 0 || len(feed.Active) != 1 || feed.Active[0].EventSequence != int64(second["event_sequence"].(float64)) {
		t.Fatal(feed)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = newTestServer(t, dir)
	cookie = login(t, s)
	feed = progressFeed(t, s, cookie)
	if feed.Active[0].Progress.Percentage != 50 {
		t.Fatal(feed)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/backup", map[string]any{"sequence": 3, "percentage": 100, "message": "", "image_url": ""}, key, 200)
	feed = progressFeed(t, s, cookie)
	if feed.Active[0].Progress.Status != "ongoing" || feed.Active[0].Message != "" || feed.Active[0].ImageURL != "" {
		t.Fatal(feed)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/backup", map[string]any{"sequence": 4, "status": "completed"}, key, 200)
	feed = progressFeed(t, s, cookie)
	if len(feed.Active) != 0 || len(feed.Items) != 1 || feed.Items[0].Progress.Status != "completed" {
		t.Fatal(feed)
	}
}
func TestProgressTimeoutAcknowledgementAndDisabledTimeout(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	cookie := login(t, s)
	first := contractCall(t, s, "PUT", "/api/v1/progress/stale", map[string]any{"title": "Stale", "progress_type": "percentage", "sequence": 1, "inactivity_timeout_seconds": 1}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/forever", map[string]any{"title": "No timeout", "progress_type": "percentage", "sequence": 1, "inactivity_timeout_seconds": 0}, key, 201)
	if e := s.expireStaleJobs(context.Background(), time.Now().Add(2*time.Second)); e != nil {
		t.Fatal(e)
	}
	feed := progressFeed(t, s, cookie)
	if len(feed.Active) != 2 {
		t.Fatal(feed)
	}
	w := accountRequest(t, s, "POST", "/api/v1/progress/"+first["id"].(string)+"/ack", nil, cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	feed = progressFeed(t, s, cookie)
	if len(feed.Active) != 1 || feed.Active[0].Progress.ExternalID != "forever" {
		t.Fatal(feed)
	}
}
func TestConcurrentProgressUpdatesRejectStaleState(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1}, key, 201)
	var group sync.WaitGroup
	for sequence := int64(2); sequence <= 30; sequence++ {
		group.Add(1)
		go func(sequence int64) {
			defer group.Done()
			_, _, _ = s.useCases.Progress.Upsert(context.Background(), key, "job", entities.ProgressInput{Sequence: sequence, Percentage: ptr(float64(sequence))})
		}(sequence)
	}
	group.Wait()
	tick, e := s.useCases.Progress.Get(context.Background(), key, "job")
	if e != nil {
		t.Fatal(e)
	}
	if tick.Progress.Sequence != 30 || tick.Progress.Percentage != 30 {
		t.Fatal(tick)
	}
	feed := progressFeed(t, s, login(t, s))
	if len(feed.Items) != 0 || len(feed.Active) != 1 {
		t.Fatal(feed)
	}
}
func TestProgressLiveChildUpdatesRootCard(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	cookie := login(t, s)
	parent := contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"title": "Parent", "progress_type": "raw", "raw_total": 100, "sequence": 1, "children": []map[string]any{{"id": "a", "title": "Child", "raw_total": 100}}}, key, 201)
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	r, e := http.NewRequest("GET", server.URL+"/api/v1/stream", nil)
	if e != nil {
		t.Fatal(e)
	}
	r.AddCookie(cookie)
	response, e := (&http.Client{Timeout: 3 * time.Second}).Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	contractCall(t, s, "PUT", "/api/v1/progress/job.a", map[string]any{"sequence": 1, "raw_current": 40}, key, 200)
	line, e := readFirstSSEDataLine(response.Body)
	if e != nil {
		t.Fatal(e)
	}
	var live Tick
	if e = json.Unmarshal([]byte(line[6:]), &live); e != nil {
		t.Fatal(e)
	}
	if live.ID != parent["id"] || live.Progress.Percentage != 40 || len(live.Progress.Children) != 1 {
		t.Fatal(live)
	}
}
func TestBoundedFeedDoesNotLoseActiveRootsOrDecisions(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, entities.TickerTypes())
	cookie := login(t, s)
	contractCall(t, s, "PUT", "/api/v1/progress/old-job", map[string]any{"title": "Old job", "progress_type": "percentage", "sequence": 1}, key, 201)
	contractCall(t, s, "POST", "/api/v1/decide", decisionBody("old-decision"), key, 201)
	for i := 0; i < 105; i++ {
		contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "New alert"}, key, 201)
	}
	feed := progressFeed(t, s, cookie)
	if len(feed.Items) != 30 || feed.NextCursor == "" || len(feed.Active) != 1 || len(feed.Decisions) != 1 {
		t.Fatal(len(feed.Items), len(feed.Active), len(feed.Decisions))
	}
	for _, tick := range append(feed.Items, feed.Active...) {
		if tick.EventSequence > feed.EventSequence {
			t.Fatal("snapshot exceeds watermark")
		}
	}
}
