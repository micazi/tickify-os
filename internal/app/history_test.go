package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type historySelectionResponse struct {
	Count           int64  `json:"count"`
	Confirmation    string `json:"confirmation"`
	HistoryRevision int64  `json:"history_revision"`
}

func TestHistorySelectionAcrossPages(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, _ := createTicker(t, s, cookie)
	stamp := time.Now().UTC()
	for i := range 135 {
		insertFeedNotification(t, s, ticker, fmt.Sprintf("match-%03d", i), stamp.Add(time.Duration(i)*time.Second), "Café")
	}
	insertFeedNotification(t, s, ticker, "keep", stamp, "other")
	params := url.Values{"topics": {`["CAFÉ"]`}, "limit": {"2"}}
	page := readFeedPage(t, s, cookie, params)
	if len(page.Items) != 2 || page.NextCursor == "" || page.FilterKey == "" {
		t.Fatalf("expected scoped first page, got %+v", page)
	}
	selection := map[string]any{"all": true, "topics": []string{"CAFÉ"}, "filter_key": page.FilterKey}
	w := request(t, s, "POST", "/api/v1/feed/history/preview", selection, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", w.Code, w.Body)
	}
	preview := decode[historySelectionResponse](t, w)
	if preview.Count != 135 || preview.Confirmation == "" {
		t.Fatalf("preview = %+v", preview)
	}
	insertFeedNotification(t, s, ticker, "late-match", stamp.Add(time.Minute), "Café")
	selection["confirmation"] = preview.Confirmation + "X"
	if w := request(t, s, "POST", "/api/v1/feed/history/delete", selection, cookie, ""); w.Code == http.StatusOK {
		t.Fatal("tampered confirmation accepted")
	}
	selection["confirmation"] = preview.Confirmation
	w = request(t, s, "POST", "/api/v1/feed/history/delete", selection, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", w.Code, w.Body)
	}
	deleted := decode[historySelectionResponse](t, w)
	if deleted.Count != preview.Count || deleted.HistoryRevision != 1 {
		t.Fatalf("delete = %+v", deleted)
	}
	if remaining := readFeedPage(t, s, cookie, nil); remaining.HistoryRevision != 1 ||
		!reflect.DeepEqual(feedIDs(remaining.Items), []string{"late-match", "keep"}) ||
		remaining.EventSequence <= page.EventSequence {
		t.Fatalf("remaining = %+v", remaining)
	}
	var retained int
	if err := s.store.DB().QueryRowContext(context.Background(), "SELECT count(*) FROM ticks").Scan(&retained); err != nil || retained != 137 {
		t.Fatalf("stored ticks = %d, %v", retained, err)
	}
	if w := request(t, s, "POST", "/api/v1/feed/history/delete", selection, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("repeated delete = %d: %s", w.Code, w.Body)
	}
}

func TestHistorySelectionProtectsOperationalTicks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	admin, second := login(t, s), login(t, s)
	_, key := contractTicker(t, s, []string{"progress", "decision"})
	root := contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{
		"title": "Job", "progress_type": "percentage", "sequence": 1,
		"children": []any{map[string]any{"id": "step", "title": "Step", "allocation": 100}},
	}, key, 201)
	rootID := root["id"].(string)
	childID := root["progress"].(map[string]any)["children"].([]any)[0].(map[string]any)["id"].(string)
	ongoing := contractCall(t, s, "PUT", "/api/v1/progress/working", map[string]any{
		"title": "Working", "progress_type": "percentage", "sequence": 1, "percentage": 100,
	}, key, 201)["id"].(string)
	decisionPayload := decisionBody("chosen")
	chosen := contractCall(t, s, "POST", "/api/v1/decide", decisionPayload, key, 201)["id"].(string)
	pending := contractCall(t, s, "POST", "/api/v1/decide", decisionBody("pending"), key, 201)["id"].(string)
	if w := request(t, s, "POST", "/api/v1/decisions/"+chosen+"/respond", map[string]string{"option_id": "deploy"}, admin, ""); w.Code != 200 {
		t.Fatalf("decision response: %d %s", w.Code, w.Body)
	}
	replay := map[string]any{"sequence": 2, "status": "failed"}
	contractCall(t, s, "PUT", "/api/v1/progress/job", replay, key, 200)
	previewURL, deleteURL := "/api/v1/feed/history/preview", "/api/v1/feed/history/delete"
	for _, id := range []string{rootID, childID, ongoing, pending, "missing"} {
		if w := request(t, s, "POST", previewURL, map[string]any{"ids": []string{chosen, id}}, admin, ""); w.Code != http.StatusConflict {
			t.Fatalf("mixed selection including %q = %d: %s", id, w.Code, w.Body)
		}
	}
	if _, err := s.store.DB().Exec(`UPDATE ticks SET updated_at=? WHERE id=?`, time.Now().Add(-2*time.Hour).UTC().Format(time.RFC3339Nano), rootID); err != nil {
		t.Fatal(err)
	}

	subscriber, unsubscribe := s.hub.SubscribeFiltered([]string{"unrelated"})
	defer unsubscribe()
	selection := map[string]any{"ids": []string{rootID, chosen, chosen}}
	w := request(t, s, "POST", previewURL, selection, admin, "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", w.Code, w.Body)
	}
	preview := decode[historySelectionResponse](t, w)
	if preview.Count != 2 {
		t.Fatalf("preview = %+v", preview)
	}
	if w := request(t, s, "POST", previewURL, selection, nil, key); w.Code != http.StatusUnauthorized {
		t.Fatalf("Ticker-only preview = %d: %s", w.Code, w.Body)
	}
	selection["confirmation"] = preview.Confirmation
	w = request(t, s, "POST", deleteURL, selection, admin, "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", w.Code, w.Body)
	}
	select {
	case event := <-subscriber:
		if !event.Refresh || event.HistoryRevision != 1 {
			t.Fatalf("refresh = %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("History refresh missing")
	}
	if w := request(t, s, "POST", "/api/v1/progress/"+rootID+"/ack", nil, second, ""); w.Code != http.StatusNotFound {
		t.Fatalf("hidden root acknowledged: %d, %s", w.Code, w.Body)
	}
	if page := readFeedPage(t, s, second, nil); len(page.Items) != 0 ||
		!reflect.DeepEqual(feedIDs(page.Active), []string{ongoing}) || !reflect.DeepEqual(feedIDs(page.Decisions), []string{pending}) {
		t.Fatalf("second session feed = %+v", page)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = newTestServer(t, dir)
	if page := readFeedPage(t, s, login(t, s), nil); len(page.Items) != 0 || page.HistoryRevision != 1 {
		t.Fatalf("restarted feed = %+v", page)
	}
	result := contractCall(t, s, "PUT", "/api/v1/progress/job", replay, key, 200)
	if result["id"] != rootID || result["progress"].(map[string]any)["children"].([]any)[0].(map[string]any)["id"] != childID {
		t.Fatalf("progress replay = %+v", result)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"sequence": 3}, key, 409)
	decision := contractCall(t, s, "GET", "/api/v1/decisions/"+chosen, nil, key, 200)
	if len(decision["decision"].(map[string]any)["audit"].([]any)) != 2 {
		t.Fatalf("decision audit = %+v", decision)
	}
}

func TestHistoryPreviewRejectsStaleCalendarScope(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, _ := createTicker(t, s, cookie)
	day := time.Date(2026, 6, 5, 0, 0, 0, 0, time.UTC)
	insertFeedNotification(t, s, ticker, "utc", day.Add(time.Hour))
	insertFeedNotification(t, s, ticker, "ny", day.Add(25*time.Hour))
	params := url.Values{"from": {"2026-06-05"}, "to": {"2026-06-05"}}
	first := readFeedPage(t, s, cookie, params)
	if !reflect.DeepEqual(feedIDs(first.Items), []string{"utc"}) {
		t.Fatalf("UTC items = %+v", first.Items)
	}
	if _, err := s.useCases.Admin.UpdatePreferences(context.Background(), "en", "system", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	selection := map[string]any{"all": true, "from": "2026-06-05", "to": "2026-06-05", "filter_key": first.FilterKey}
	if w := request(t, s, "POST", "/api/v1/feed/history/preview", selection, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("stale scope preview: %d %s", w.Code, w.Body)
	}
	next := readFeedPage(t, s, cookie, params)
	if !reflect.DeepEqual(feedIDs(next.Items), []string{"ny"}) || first.FilterKey == next.FilterKey {
		t.Fatalf("new scope = %+v", next)
	}
	selection["filter_key"] = next.FilterKey
	w := request(t, s, "POST", "/api/v1/feed/history/preview", selection, cookie, "")
	if w.Code != http.StatusOK || decode[historySelectionResponse](t, w).Count != 1 {
		t.Fatalf("new scope preview: %d %s", w.Code, w.Body)
	}
	selection["confirmation"] = decode[historySelectionResponse](t, w).Confirmation
	if _, err := s.useCases.Admin.UpdatePreferences(context.Background(), "en", "system", "UTC"); err != nil {
		t.Fatal(err)
	}
	if w := request(t, s, "POST", "/api/v1/feed/history/delete", selection, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("stale scope delete: %d %s", w.Code, w.Body)
	}
}

func TestHistoryDeletionIsAtomicAndSessionOnly(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, key := createTicker(t, s, cookie)
	for _, id := range []string{"first", "second"} {
		insertFeedNotification(t, s, ticker, id, time.Now())
	}
	previewURL, deleteURL := "/api/v1/feed/history/preview", "/api/v1/feed/history/delete"
	ids := map[string]any{"ids": []string{"first", "second"}}
	w := request(t, s, "POST", previewURL, ids, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", w.Code, w.Body)
	}
	ids["confirmation"] = decode[historySelectionResponse](t, w).Confirmation
	if w := request(t, s, "POST", deleteURL, ids, nil, key); w.Code != http.StatusUnauthorized {
		t.Fatalf("Ticker-only deletion = %d: %s", w.Code, w.Body)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		t.Fatal(err)
	}
	crossOrigin := httptest.NewRequest("POST", deleteURL, bytes.NewReader(raw))
	crossOrigin.AddCookie(cookie)
	crossOrigin.Header.Set("Content-Type", "application/json")
	crossOrigin.Header.Set("Origin", "https://foreign.example")
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, crossOrigin)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin deletion = %d: %s", w.Code, w.Body)
	}
	if _, err := s.store.DB().Exec(`CREATE TRIGGER fail_history_write
		BEFORE UPDATE OF history_hidden_revision ON ticks WHEN OLD.id='second'
		BEGIN SELECT RAISE(FAIL, 'fixture rejects second update'); END`); err != nil {
		t.Fatal(err)
	}
	if w := request(t, s, "POST", deleteURL, ids, cookie, ""); w.Code != http.StatusInternalServerError {
		t.Fatalf("failed write = %d: %s", w.Code, w.Body)
	}
	if page := readFeedPage(t, s, cookie, nil); page.HistoryRevision != 0 || len(page.Items) != 2 {
		t.Fatalf("failed write partially mutated History: %+v", page)
	}
	if _, err := s.store.DB().Exec("DROP TRIGGER fail_history_write"); err != nil {
		t.Fatal(err)
	}
	statuses := make(chan int, 2)
	for range 2 {
		go func() {
			req := httptest.NewRequest("POST", deleteURL, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(cookie)
			result := httptest.NewRecorder()
			s.Handler().ServeHTTP(result, req)
			statuses <- result.Code
		}()
	}
	got := []int{<-statuses, <-statuses}
	if !(got[0] == http.StatusOK && got[1] == http.StatusConflict || got[0] == http.StatusConflict && got[1] == http.StatusOK) {
		t.Fatalf("concurrent deletion status codes = %v", got)
	}
	if page := readFeedPage(t, s, cookie, nil); page.HistoryRevision != 1 || len(page.Items) != 0 {
		t.Fatalf("concurrent writes: %+v", page)
	}
}

func TestHistorySelectAllWithExclusions(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, _ := createTicker(t, s, cookie)
	stamp := time.Now().UTC()
	for i := range 5 {
		insertFeedNotification(t, s, ticker, fmt.Sprintf("n-%d", i), stamp.Add(time.Duration(i)*time.Second), "ops")
	}
	page := readFeedPage(t, s, cookie, nil)
	previewURL, deleteURL := "/api/v1/feed/history/preview", "/api/v1/feed/history/delete"
	selection := map[string]any{"all": true, "filter_key": page.FilterKey, "exclude_ids": []string{"n-1", "n-3", "n-3"}}
	w := request(t, s, "POST", previewURL, selection, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", w.Code, w.Body)
	}
	preview := decode[historySelectionResponse](t, w)
	if preview.Count != 3 {
		t.Fatalf("preview = %+v", preview)
	}
	// A confirmation for one exclusion list does not cover another.
	selection["confirmation"] = preview.Confirmation
	selection["exclude_ids"] = []string{"n-1"}
	if w := request(t, s, "POST", deleteURL, selection, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("changed exclusions = %d: %s", w.Code, w.Body)
	}
	selection["exclude_ids"] = []string{"n-3", "n-1"}
	if w := request(t, s, "POST", deleteURL, selection, cookie, ""); w.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", w.Code, w.Body)
	}
	if remaining := readFeedPage(t, s, cookie, nil); !reflect.DeepEqual(feedIDs(remaining.Items), []string{"n-3", "n-1"}) {
		t.Fatalf("remaining = %v", feedIDs(remaining.Items))
	}
	if w := request(t, s, "POST", previewURL, map[string]any{"ids": []string{"n-0"}, "exclude_ids": []string{"n-1"}}, cookie, ""); w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
		t.Fatalf("exclusions without all = %d: %s", w.Code, w.Body)
	}
}
