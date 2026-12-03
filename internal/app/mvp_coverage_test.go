package app

// Gap tests from the Task 1.4 MVP coverage audit. Each test names the PROJECT.md rule it closes.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// BR-002: common Tick field limits at their upper bounds, for every Tick type.
func TestMVPCommonFieldLimits(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := contractTicker(t, s, entities.TickerTypes())
	longURL := func(n int) string { return "https://example.com/" + strings.Repeat("a", n-len("https://example.com/")) }
	topics := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "topic-" + strconv.Itoa(i)
		}
		return out
	}
	for _, name := range append(topics(20), strings.Repeat("t", 64)) {
		if w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": name}, cookie, ""); w.Code != 201 {
			t.Fatalf("seed topic %q: %d %s", name, w.Code, w.Body)
		}
	}

	accepted := []map[string]any{
		{"title": strings.Repeat("a", 200), "message": strings.Repeat("m", 4000)},
		{"title": "Topics", "topics": topics(20)},
		{"title": "Topic length", "topics": []string{strings.Repeat("t", 64)}},
		{"title": "URLs", "url": longURL(2048), "image_url": longURL(2048)},
		{"title": "Plain HTTP", "url": "http://example.com/path", "image_url": "http://example.com/a.png"},
	}
	for _, body := range accepted {
		contractCall(t, s, "POST", "/api/v1/notify", body, key, http.StatusCreated)
	}

	for name, body := range map[string]map[string]any{
		"blank title":            {"title": "   "},
		"message over 4000":      {"title": "Ok", "message": strings.Repeat("m", 4001)},
		"more than 20 topics":    {"title": "Ok", "topics": topics(21)},
		"topic over 64":          {"title": "Ok", "topics": []string{strings.Repeat("t", 65)}},
		"url over 2048":          {"title": "Ok", "url": longURL(2049)},
		"image_url over 2048":    {"title": "Ok", "image_url": longURL(2049)},
		"ftp url":                {"title": "Ok", "url": "ftp://example.com/file"},
		"file image_url":         {"title": "Ok", "image_url": "file:///etc/passwd"},
		"relative url":           {"title": "Ok", "url": "/local/path"},
		"credential-bearing url": {"title": "Ok", "url": "https://user:pass@example.com"},
	} {
		t.Run("notification "+name, func(t *testing.T) {
			contractCall(t, s, "POST", "/api/v1/notify", body, key, http.StatusBadRequest)
		})
	}

	t.Run("progress and decision share the limits", func(t *testing.T) {
		contractCall(t, s, "PUT", "/api/v1/progress/limits", map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1, "topics": topics(21)}, key, http.StatusBadRequest)
		contractCall(t, s, "PUT", "/api/v1/progress/limits", map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1, "url": "ftp://example.com"}, key, http.StatusBadRequest)
		body := decisionBody("limits")
		body["image_url"] = longURL(2049)
		contractCall(t, s, "POST", "/api/v1/decide", body, key, http.StatusBadRequest)
		body["image_url"] = "https://example.com/ok.png"
		body["message"] = strings.Repeat("m", 4001)
		contractCall(t, s, "POST", "/api/v1/decide", body, key, http.StatusBadRequest)
	})
}

// BR-002 and DEC-005: the server stores Tick URLs but never fetches them or calls out.
func TestMVPServerNeverFetchesTickURLs(t *testing.T) {
	var hits atomic.Int64
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer external.Close()

	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, entities.TickerTypes())
	cookie := login(t, s)
	link, image := external.URL+"/open", external.URL+"/image.png"

	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Linked", "url": link, "image_url": image}, key, http.StatusCreated)
	contractCall(t, s, "PUT", "/api/v1/progress/linked", map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1, "url": link, "image_url": image}, key, http.StatusCreated)
	contractCall(t, s, "PUT", "/api/v1/progress/linked", map[string]any{"sequence": 2, "status": "completed"}, key, http.StatusOK)
	decision := decisionBody("linked")
	decision["url"], decision["image_url"] = link, image
	created := contractCall(t, s, "POST", "/api/v1/decide", decision, key, http.StatusCreated)
	if w := accountRequest(t, s, http.MethodPost, "/api/v1/decisions/"+created["id"].(string)+"/respond", map[string]string{"option_id": "deploy"}, cookie); w.Code != http.StatusOK {
		t.Fatalf("respond: %d %s", w.Code, w.Body)
	}
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, cookie); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), external.URL) {
		t.Fatalf("feed: %d %s", w.Code, w.Body)
	}

	// Allow any asynchronous fetch or callback to land before asserting.
	time.Sleep(200 * time.Millisecond)
	if got := hits.Load(); got != 0 {
		t.Fatalf("server made %d outbound request(s) to Tick URLs", got)
	}
}

// BR-003: Notification Ticks are immutable; the API exposes no mutation route for them.
func TestMVPNotificationsHaveNoMutationRoute(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"notification"})
	created := contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Immutable"}, key, http.StatusCreated)
	id := created["id"].(string)
	if _, ok := created["progress"]; ok {
		t.Fatalf("notification carries progress details: %v", created)
	}
	if _, ok := created["decision"]; ok {
		t.Fatalf("notification carries decision details: %v", created)
	}
	for _, tc := range []struct{ method, path string }{
		{"PUT", "/api/v1/notify"}, {"PATCH", "/api/v1/notify"}, {"DELETE", "/api/v1/notify"},
		{"PUT", "/api/v1/notify/" + id}, {"PATCH", "/api/v1/notify/" + id}, {"DELETE", "/api/v1/notify/" + id},
		// The Ticker lacks the progress type, so this only proves the request is refused (403), not ID isolation.
		{"PUT", "/api/v1/progress/" + id},
	} {
		w := request(t, s, tc.method, tc.path, map[string]any{"title": "Changed", "sequence": 2}, nil, key)
		if tc.path == "/api/v1/progress/"+id {
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s = %d, want 403 for a notification-only Ticker", tc.method, tc.path, w.Code)
			}
			continue
		}
		if w.Code != http.StatusMethodNotAllowed && w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 405 or 404", tc.method, tc.path, w.Code)
		}
	}
	feed := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, login(t, s))
	if !strings.Contains(feed.Body.String(), `"title":"Immutable"`) || strings.Contains(feed.Body.String(), "Changed") {
		t.Fatalf("notification changed: %s", feed.Body)
	}
}

// BR-004: Progress external_id format and BR-001 cross-Ticker isolation for Progress reads.
func TestMVPProgressExternalIDRulesAndIsolation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	body := func() map[string]any {
		return map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1}
	}
	contractCall(t, s, "PUT", "/api/v1/progress/"+strings.Repeat("a", 64), body(), key, http.StatusCreated)
	contractCall(t, s, "PUT", "/api/v1/progress/Mixed_Case-09", body(), key, http.StatusCreated)
	contractCall(t, s, "PUT", "/api/v1/progress/"+strings.Repeat("b", 64)+"."+strings.Repeat("c", 64), map[string]any{"title": "Missing parent", "sequence": 1}, key, http.StatusNotFound)
	for _, id := range []string{
		strings.Repeat("a", 65),
		"root." + strings.Repeat("c", 65),
		"has%20space",
		"bad!id",
		"caf%C3%A9",
		".leading",
		"trailing.",
		"a..b",
	} {
		t.Run(id, func(t *testing.T) {
			contractCall(t, s, "PUT", "/api/v1/progress/"+id, body(), key, http.StatusBadRequest)
		})
	}

	_, other := contractTicker(t, s, []string{"progress"})
	contractCall(t, s, "GET", "/api/v1/progress/Mixed_Case-09", nil, other, http.StatusNotFound)
}

// BR-007: a parent holds at most 50 one-level children, added individually or bundled at creation.
func TestMVPProgressFiftyChildLimit(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})

	contractCall(t, s, "PUT", "/api/v1/progress/individual", map[string]any{"title": "Parent", "progress_type": "percentage", "sequence": 1}, key, http.StatusCreated)
	for i := range 50 {
		contractCall(t, s, "PUT", "/api/v1/progress/individual.c"+strconv.Itoa(i), map[string]any{"title": "Child", "sequence": 1, "allocation": 1}, key, http.StatusCreated)
	}
	w := request(t, s, "PUT", "/api/v1/progress/individual.c50", map[string]any{"title": "Child", "sequence": 1, "allocation": 1}, nil, key)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "at most 50 children") {
		t.Fatalf("51st child: %d %s", w.Code, w.Body)
	}

	children := func(n int) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = map[string]any{"id": "c" + strconv.Itoa(i), "title": "Child", "allocation": 1}
		}
		return out
	}
	contractCall(t, s, "PUT", "/api/v1/progress/bundled", map[string]any{"title": "Parent", "progress_type": "percentage", "sequence": 1, "children": children(50)}, key, http.StatusCreated)
	contractCall(t, s, "PUT", "/api/v1/progress/overfull", map[string]any{"title": "Parent", "progress_type": "percentage", "sequence": 1, "children": children(51)}, key, http.StatusBadRequest)
	contractCall(t, s, "GET", "/api/v1/progress/overfull", nil, key, http.StatusNotFound)
}

// BR-009: the inactivity watchdog defaults to 600 seconds when omitted.
func TestMVPProgressDefaultInactivityTimeout(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	tick := contractCall(t, s, "PUT", "/api/v1/progress/defaulted", map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1}, key, http.StatusCreated)
	if got := details(t, tick, "progress")["inactivity_timeout_seconds"]; got != float64(600) {
		t.Fatalf("inactivity_timeout_seconds = %v, want 600", got)
	}
	tick = contractCall(t, s, "PUT", "/api/v1/progress/defaulted", map[string]any{"sequence": 2, "percentage": 5}, key, http.StatusOK)
	if got := details(t, tick, "progress")["inactivity_timeout_seconds"]; got != float64(600) {
		t.Fatalf("an update changed the default timeout to %v", got)
	}
}

// BR-010: await mode requires timeout_seconds in 1–86400 and rejects deadline_at;
// non-await deadlines must be UTC.
func TestMVPDecisionAwaitTimeoutRules(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	for name, change := range map[string]func(map[string]any){
		"await without timeout":       func(b map[string]any) { delete(b, "deadline_at") },
		"await timeout zero":          func(b map[string]any) { delete(b, "deadline_at"); b["timeout_seconds"] = 0 },
		"await timeout above a day":   func(b map[string]any) { delete(b, "deadline_at"); b["timeout_seconds"] = 86401 },
		"await timeout negative":      func(b map[string]any) { delete(b, "deadline_at"); b["timeout_seconds"] = -1 },
		"await timeout and deadline":  func(b map[string]any) { b["timeout_seconds"] = 60 },
		"await with only deadline_at": func(map[string]any) {},
	} {
		t.Run(name, func(t *testing.T) {
			body := decisionBody("await-" + strings.ReplaceAll(name, " ", "-"))
			change(body)
			contractCall(t, s, "POST", "/api/v1/decide?await=true", body, key, http.StatusBadRequest)
		})
	}
	t.Run("non-await deadline must be UTC", func(t *testing.T) {
		body := decisionBody("non-utc")
		body["deadline_at"] = time.Now().Add(time.Hour).In(time.FixedZone("UTC+2", 2*3600)).Format(time.RFC3339)
		contractCall(t, s, "POST", "/api/v1/decide", body, key, http.StatusBadRequest)
	})
}

// BR-011: Decisions require 2–10 unique options with nonempty IDs and labels.
func TestMVPDecisionOptionBounds(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	options := func(n int) []map[string]string {
		out := make([]map[string]string, n)
		for i := range out {
			out[i] = map[string]string{"id": "o" + strconv.Itoa(i), "label": "Option " + strconv.Itoa(i)}
		}
		return out
	}
	body := decisionBody("ten")
	body["options"] = options(10)
	body["default_option"] = "o9"
	created := contractCall(t, s, "POST", "/api/v1/decide", body, key, http.StatusCreated)
	if got := details(t, created, "decision")["options"].([]any); len(got) != 10 {
		t.Fatalf("stored %d options", len(got))
	}
	for name, opts := range map[string][]map[string]string{
		"one option":    options(1),
		"no options":    {},
		"eleven":        options(11),
		"empty id":      {{"id": "", "label": "A"}, {"id": "b", "label": "B"}},
		"empty label":   {{"id": "a", "label": ""}, {"id": "b", "label": "B"}},
		"duplicate ids": {{"id": "a", "label": "A"}, {"id": "a", "label": "B"}},
	} {
		t.Run(name, func(t *testing.T) {
			b := decisionBody("bounds-" + strings.ReplaceAll(name, " ", "-"))
			b["options"] = opts
			contractCall(t, s, "POST", "/api/v1/decide", b, key, http.StatusBadRequest)
		})
	}
}

// BR-012: in await mode the server computes the deadline from timeout_seconds, so an identical
// retry after time has passed must return the same Decision without moving its deadline.
func TestMVPAwaitDecisionRetryKeepsDeadline(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	now := time.Now().UTC().Truncate(time.Second)
	input := entities.DecisionInput{
		RequestID: "await-retry", Title: "Deploy?", TimeoutSeconds: ptr(int64(600)),
		Options: []entities.DecisionOption{{ID: "deploy", Label: "Deploy"}, {ID: "abort", Label: "Abort"}},
	}
	ctx := context.Background()
	first, created, err := s.useCasesAt(now).Decisions.Create(ctx, key, input, true)
	if err != nil || !created {
		t.Fatalf("create: created=%t err=%v", created, err)
	}
	if want := now.Add(600 * time.Second); first.Decision.DeadlineAt != stamp(want) {
		t.Fatalf("deadline = %s, want %s", first.Decision.DeadlineAt, stamp(want))
	}

	later := s.useCasesAt(now.Add(5 * time.Minute))
	retry, created, err := later.Decisions.Create(ctx, key, input, true)
	if err != nil || created {
		t.Fatalf("retry: created=%t err=%v", created, err)
	}
	if retry.ID != first.ID || retry.Decision.DeadlineAt != first.Decision.DeadlineAt || retry.EventSequence != first.EventSequence {
		t.Fatalf("retry changed the Decision: first=%+v retry=%+v", first.Decision, retry.Decision)
	}

	changed := input
	changed.Title = "Deploy now?"
	if _, _, err := later.Decisions.Create(ctx, key, changed, true); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("changed content: err=%v, want ErrConflict", err)
	}
	longer := input
	longer.TimeoutSeconds = ptr(int64(900))
	if _, _, err := later.Decisions.Create(ctx, key, longer, true); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("changed timeout: err=%v, want ErrConflict", err)
	}
	stored := contractCall(t, s, "GET", "/api/v1/decisions/"+first.ID, nil, key, http.StatusOK)
	if details(t, stored, "decision")["deadline_at"] != first.Decision.DeadlineAt {
		t.Fatalf("stored deadline moved: %v", stored)
	}
}
