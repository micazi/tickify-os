package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"encoding/json"
)

// The tests that use these run inside testing/synctest: the clock is fake, so
// hours pass at once and "within one second" is exact.

// neverRefresh keeps the periodic relay status check out of a test.
const neverRefresh = 1_000_000 * time.Hour

// advance lets d pass and waits until everything it woke has settled.
func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// memRelay is an in-process push relay. The relay client uses the default
// transport, so replacing that keeps the test free of network I/O.
type memRelay struct {
	mu     sync.Mutex
	pushes []time.Time
	pings  int
	// reply chooses the answer to the n-th push, counted from 1.
	reply func(n int) (status int, header http.Header, result map[string]any)
}

func useMemRelay(t *testing.T) *memRelay {
	t.Helper()
	m := &memRelay{}
	previous := http.DefaultTransport
	http.DefaultTransport = m
	t.Cleanup(func() { http.DefaultTransport = previous })
	return m
}

func (m *memRelay) RoundTrip(r *http.Request) (*http.Response, error) {
	var body struct {
		Targets []json.RawMessage `json:"targets"`
	}
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		_ = json.Unmarshal(raw, &body)
	}
	answer := func(status int, header http.Header, v any) (*http.Response, error) {
		raw, _ := json.Marshal(v)
		if header == nil {
			header = http.Header{}
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(string(raw))), Request: r}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.URL.Path == "/v1/ping" {
		m.pings++
		return answer(http.StatusOK, nil, map[string]any{"ok": true, "key": map[string]any{"id": "k", "name": "Test"}, "platforms": []string{"android"}})
	}
	m.pushes = append(m.pushes, time.Now())
	status, header, result := http.StatusOK, http.Header(nil), map[string]any{"status": "sent"}
	if m.reply != nil {
		status, header, result = m.reply(len(m.pushes))
	}
	results := make([]map[string]any, len(body.Targets))
	for i := range results {
		results[i] = result
	}
	return answer(status, header, map[string]any{"results": results})
}

func (m *memRelay) setReply(fn func(int) (int, http.Header, map[string]any)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reply = fn
}

func (m *memRelay) pushTimes() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]time.Time(nil), m.pushes...)
}

func rejectEvery(int) (int, http.Header, map[string]any) {
	return http.StatusUnauthorized, nil, map[string]any{}
}

func retryFirst(seconds int) func(int) (int, http.Header, map[string]any) {
	return func(n int) (int, http.Header, map[string]any) {
		if n == 1 {
			return http.StatusTooManyRequests, http.Header{"Retry-After": {strconv.Itoa(seconds)}}, map[string]any{}
		}
		return http.StatusOK, nil, map[string]any{"status": "sent"}
	}
}

func timerConfig(t *testing.T) Config {
	t.Helper()
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", "")
	cfg.RelayRefreshEvery = neverRefresh
	return cfg
}

// withDBIdle sets Config.DBIdleTimeout by name, so that the other tests still
// build while the field does not exist.
func withDBIdle(t *testing.T, cfg Config, d time.Duration) Config {
	t.Helper()
	field := reflect.ValueOf(&cfg).Elem().FieldByName("DBIdleTimeout")
	if !field.IsValid() || field.Type() != reflect.TypeFor[time.Duration]() {
		t.Fatal("app.Config has no DBIdleTimeout time.Duration field")
	}
	field.SetInt(int64(d))
	return cfg
}

func queryString(t *testing.T, a *App, query string, args ...any) string {
	t.Helper()
	var s string
	if err := a.store.DB().QueryRow(query, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

func execDB(t *testing.T, a *App, query string, args ...any) {
	t.Helper()
	if _, err := a.store.DB().Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// decide creates a Decision that nothing but its deadline resolves.
func decide(t *testing.T, a *App, key, requestID string, in time.Duration) string {
	t.Helper()
	w := mustStatus(t, request(t, a, http.MethodPost, "/api/v1/decide", map[string]any{
		"request_id": requestID, "title": requestID,
		"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
		"deadline_at": time.Now().Add(in).UTC().Format(time.RFC3339Nano),
	}, nil, key), http.StatusCreated)
	return decode[struct {
		ID string `json:"id"`
	}](t, w).ID
}

func decisionStatus(t *testing.T, a *App, id string) string {
	t.Helper()
	return queryString(t, a, `SELECT status FROM decisions WHERE tick_id=?`, id)
}

// progress creates or updates the Progress Tick with the given external ID.
func progress(t *testing.T, a *App, key, externalID string, body map[string]any) string {
	t.Helper()
	w := request(t, a, http.MethodPut, "/api/v1/progress/"+externalID, body, nil, key)
	if w.Code != http.StatusOK && w.Code != http.StatusCreated {
		t.Fatalf("progress %s status=%d: %s", externalID, w.Code, w.Body.String())
	}
	return decode[struct {
		ID string `json:"id"`
	}](t, w).ID
}

func newProgress(timeoutSeconds int) map[string]any {
	return map[string]any{"title": "Job", "progress_type": "percentage", "sequence": 1, "inactivity_timeout_seconds": timeoutSeconds}
}

func progressStatus(t *testing.T, a *App, externalID string) string {
	t.Helper()
	return queryString(t, a, `SELECT status FROM progress_ticks WHERE external_id=?`, externalID)
}

// firesAt checks that a stored state holds until just before the deadline and
// has changed one second after it.
func firesAt(t *testing.T, what string, deadline time.Time, state func() string, before, after string) {
	t.Helper()
	if wait := time.Until(deadline) - 100*time.Millisecond; wait > 0 {
		advance(wait)
		if got := state(); got != before {
			t.Fatalf("%s: %q before its deadline, want %q", what, got, before)
		}
	}
	advance(time.Until(deadline) + time.Second)
	if got := state(); got != after {
		t.Errorf("%s: %q one second after its deadline, want %q", what, got, after)
	}
}

func decisionTimesOut(t *testing.T, a *App, id string, deadline time.Time) {
	t.Helper()
	firesAt(t, "Decision", deadline, func() string { return decisionStatus(t, a, id) }, "awaiting_decision", "timed_out")
}

func progressFails(t *testing.T, a *App, externalID string, deadline time.Time) {
	t.Helper()
	firesAt(t, "Progress "+externalID, deadline, func() string { return progressStatus(t, a, externalID) }, "ongoing", "failed")
}

// noQueries fails if anything uses the database during d. A query leaves a
// connection that is either still open or counted as closed for being idle.
func noQueries(t *testing.T, a *App, d time.Duration) {
	t.Helper()
	before := a.store.DB().Stats()
	if before.OpenConnections != 0 {
		t.Fatalf("open database connections while idle = %d, want 0", before.OpenConnections)
	}
	advance(d)
	after := a.store.DB().Stats()
	if opened := after.MaxIdleTimeClosed - before.MaxIdleTimeClosed; opened != 0 || after.OpenConnections != 0 {
		t.Errorf("an idle instance used the database during %v: connections closed again=%d, open=%d", d, opened, after.OpenConnections)
	}
}

// liveStream reads GET /api/v1/stream without a network.
type liveStream struct {
	mu     sync.Mutex
	body   strings.Builder
	header http.Header
	done   chan struct{}
}

func (s *liveStream) Header() http.Header { return s.header }
func (s *liveStream) WriteHeader(int)     {}
func (s *liveStream) Flush()              {}
func (s *liveStream) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body.Write(b)
}

func (s *liveStream) contains(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Contains(s.body.String(), text)
}

func (s *liveStream) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func openStream(t *testing.T, a *App, cookie *http.Cookie) *liveStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &liveStream{header: http.Header{}, done: make(chan struct{})}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil).WithContext(ctx)
	r.AddCookie(cookie)
	go func() {
		defer close(s.done)
		a.Handler().ServeHTTP(s, r)
	}()
	t.Cleanup(func() { cancel(); <-s.done })
	synctest.Wait()
	if !s.contains(": connected") {
		t.Fatal("the stream did not connect")
	}
	return s
}
