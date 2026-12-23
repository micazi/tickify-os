package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
)

// recordingRelay is a push relay that counts what it receives. It can hold
// pushes back or reject the next ones.
type recordingRelay struct {
	srv    *httptest.Server
	mu     sync.Mutex
	pings  int
	keys   []string // one collapse key per delivered target
	gate   chan struct{}
	reject int
}

func newRecordingRelay(t *testing.T) *recordingRelay {
	t.Helper()
	r := &recordingRelay{}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(func() { r.release(); r.srv.Close() })
	return r
}

func (f *recordingRelay) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/v1/ping" {
		f.mu.Lock()
		f.pings++
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true,"key":{"id":"k","name":"Test"},"platforms":["android"]}`)
		return
	}
	var body struct {
		CollapseKey string            `json:"collapse_key"`
		Targets     []json.RawMessage `json:"targets"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	if f.reject > 0 {
		f.reject--
		f.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_key"}`)
		return
	}
	for range body.Targets {
		f.keys = append(f.keys, body.CollapseKey)
	}
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	results := make([]map[string]any, len(body.Targets))
	for i := range results {
		results[i] = map[string]any{"index": i, "status": "sent"}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

func (f *recordingRelay) hold() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gate = make(chan struct{})
}

func (f *recordingRelay) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gate != nil {
		close(f.gate)
		f.gate = nil
	}
}

func (f *recordingRelay) rejectNext(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reject = n
}

func (f *recordingRelay) counts() (total, unique, pings int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]bool{}
	for _, k := range f.keys {
		seen[k] = true
	}
	return len(f.keys), len(seen), f.pings
}

func waitFor(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *recordingRelay) expectExactlyOnce(t *testing.T, want int) {
	t.Helper()
	waitFor(t, 10*time.Second, fmt.Sprintf("%d pushes", want), func() bool { _, u, _ := f.counts(); return u >= want })
	// Longer than the one-second delivery tick, to catch a repeat.
	time.Sleep(1300 * time.Millisecond)
	if total, unique, _ := f.counts(); total != want || unique != want {
		t.Fatalf("pushes=%d distinct=%d, want %d of each", total, unique, want)
	}
}

// setUpPush pairs one push-ready device and saves the relay key. It returns a Ticker Key.
func setUpPush(t *testing.T, s *Server) string {
	t.Helper()
	cookie := loginWith(t, s, firstPassword)
	_, code := createDevicePairing(t, s, cookie, firstPassword)
	_, token := pairEncryptedDevice(t, s, code)
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/devices/me/push", map[string]string{"env": "fcm", "token": "device-push-token"}, nil, token), http.StatusOK)
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, cookie, ""), http.StatusOK)
	_, key := createTicker(t, s, cookie)
	return key
}

func notifyOK(t *testing.T, s *Server, key, title string) {
	t.Helper()
	mustStatus(t, request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": title}, nil, key), http.StatusCreated)
}

// A notification accepted after the stop began, but before Close, is
// pushed exactly once.
func TestNotificationsAcceptedWhileStoppingArePushedOnce(t *testing.T) {
	relay := newRecordingRelay(t)
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", relay.srv.URL)
	s := mustOpen(t, New, cfg)
	key := setUpPush(t, s)

	s.BeginShutdown()
	for i := range 5 {
		notifyOK(t, s, key, fmt.Sprintf("late-%d", i))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	mustOpen(t, New, cfg)
	relay.expectExactlyOnce(t, 5)
}

// Close lets the send in flight finish, starts no other, and keeps the
// queued alerts for the next start.
func TestCloseFinishesTheSendInFlightAndKeepsTheRest(t *testing.T) {
	relay := newRecordingRelay(t)
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", relay.srv.URL)
	s := mustOpen(t, New, cfg)
	key := setUpPush(t, s)

	relay.hold()
	notifyOK(t, s, key, "in-flight")
	waitFor(t, 5*time.Second, "the first send", func() bool { total, _, _ := relay.counts(); return total == 1 })
	for i := range 10 {
		notifyOK(t, s, key, fmt.Sprintf("queued-%d", i))
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned while a send was in flight: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	relay.release()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the send finished")
	}
	if total, _, _ := relay.counts(); total != 1 {
		t.Fatalf("sends after stop began=%d, want none beyond the one in flight", total-1)
	}
	mustOpen(t, New, cfg)
	relay.expectExactlyOnce(t, 11)
}

// With several alerts due at once, the stop lets the current send finish
// and starts none of the others.
func TestCloseStartsNoFurtherSendFromADueBatch(t *testing.T) {
	const due = 5
	relay := newRecordingRelay(t)
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", relay.srv.URL)
	s := mustOpen(t, New, cfg)
	setUpPush(t, s)

	// Saved in one transaction, so that one delivery pass picks up all of them.
	relay.hold()
	tx, err := openSideDatabase(t, s.dataDir).Begin()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	for i := range due {
		if _, err := tx.Exec(`INSERT INTO push_outbox (tick_id, event, device_id, payload, urgent, created_at, next_attempt_at)
			SELECT ?, 'notification.new', id, '{}', 1, ?, ? FROM connected_devices`, fmt.Sprintf("due-%d", i), now, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// Rows written behind the app's back are announced by saving the key again.
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, loginWith(t, s, firstPassword), ""), http.StatusOK)
	waitFor(t, 5*time.Second, "the first send", func() bool { total, _, _ := relay.counts(); return total == 1 })

	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	// Give the stop time to reach the push worker before the send finishes.
	time.Sleep(200 * time.Millisecond)
	relay.release()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the send finished")
	}
	if total, _, _ := relay.counts(); total != 1 {
		t.Fatalf("sends=%d, want only the one in flight when the stop began", total)
	}
	mustOpen(t, New, cfg)
	relay.expectExactlyOnce(t, due)
}

// A caller that goes away mid-write never leaves a saved notification
// unpublished or unpushed.
func TestCallerDisconnectingNeverLosesASavedPush(t *testing.T) {
	relay := newRecordingRelay(t)
	s := mustOpen(t, New, instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", relay.srv.URL))
	key := setUpPush(t, s)
	db := openSideDatabase(t, s.dataDir)

	send := func(ctx context.Context, title string) {
		body := fmt.Sprintf(`{"title":%q}`, title)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/notify", strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		s.Handler().ServeHTTP(httptest.NewRecorder(), r)
	}
	saved := func(title string) bool {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ticks WHERE title=?`, title).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	pushed := func(n int) {
		waitFor(t, 5*time.Second, fmt.Sprintf("push %d: a saved notification was never pushed", n), func() bool {
			total, _, _ := relay.counts()
			return total >= n
		})
	}

	// Aim the disconnect around the time a whole request takes.
	var whole time.Duration
	count := 0
	for i := range 20 {
		start := time.Now()
		send(context.Background(), fmt.Sprintf("measure-%d", i))
		whole += time.Since(start)
		count++
		pushed(count)
	}
	whole /= 20
	kept, lost := 0, 0
	for i := 0; i < 1500 && (i < 600 || kept == 0 || lost == 0); i++ {
		title := fmt.Sprintf("cancelled-%d", i)
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(time.Duration(float64(whole)*(0.2+1.1*rand.Float64())), cancel)
		send(ctx, title)
		timer.Stop()
		cancel()
		if saved(title) {
			kept++
			count++
			pushed(count)
		} else {
			lost++
		}
	}
	if kept == 0 || lost == 0 {
		t.Fatalf("disconnects did not straddle the write: saved=%d not saved=%d", kept, lost)
	}
	if total, unique, _ := relay.counts(); total != count || unique != count {
		t.Fatalf("pushes=%d distinct=%d, saved=%d", total, unique, count)
	}
}

// Opening an existing data directory hashes no password. One argon2id
// hash with the product's parameters allocates 19 MiB, far above what the rest
// of an open needs.
func TestSecondOpenHashesNoPassword(t *testing.T) {
	const oneHash = 19 << 20
	open, _ := prebuiltServer(t)
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", "")
	allocated := func() (*App, uint64) {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		a := mustOpen(t, open, cfg)
		runtime.ReadMemStats(&after)
		return a, after.TotalAlloc - before.TotalAlloc
	}
	a, firstBytes := allocated()
	if firstBytes < oneHash {
		t.Fatalf("first open allocated %d bytes; the probe cannot see a password hash", firstBytes)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.AdminPassword = "a-different-password"
	a, secondBytes := allocated()
	if secondBytes >= oneHash/2 {
		t.Fatalf("second open allocated %d bytes, so it hashed a password", secondBytes)
	}
	// The stored password still wins over the configured one, as before.
	loginWith(t, a, firstPassword)
}

// panicOnce panics the first time a log record containing trigger is written,
// which injects a panic into whichever loop wrote it.
type panicOnce struct {
	mu      sync.Mutex
	trigger string
	fired   bool
}

func (p *panicOnce) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.fired && strings.Contains(string(b), p.trigger) {
		p.fired = true
		panic("injected")
	}
	return len(b), nil
}

func (p *panicOnce) hasFired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fired
}

// inChild runs the rest of the calling test in its own process, so that an
// unrecovered panic fails this test alone.
func inChild(t *testing.T) bool {
	t.Helper()
	const marker = "TICKIFY_TEST_CHILD"
	if os.Getenv(marker) == t.Name() {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), marker+"="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child process: %v\n%s", err, out)
	}
	return false
}

// A panic in one instance's push loop is contained, and the loop goes on.
func TestPanicInThePushLoopIsContained(t *testing.T) {
	if !inChild(t) {
		return
	}
	relay, otherRelay := newRecordingRelay(t), newRecordingRelay(t)
	inject := &panicOnce{trigger: "push relay delivery problem"}
	cfg := instanceConfig(filepath.Join(t.TempDir(), "a"), firstPassword, "", relay.srv.URL)
	cfg.Logger = logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: inject})
	first := mustOpen(t, New, cfg)
	second := mustOpen(t, New, instanceConfig(filepath.Join(t.TempDir(), "b"), firstPassword, "", otherRelay.srv.URL))
	firstKey, secondKey := setUpPush(t, first), setUpPush(t, second)

	relay.rejectNext(1)
	notifyOK(t, first, firstKey, "rejected")
	waitFor(t, 5*time.Second, "the injected panic", inject.hasFired)

	// Sent at once, while the loop should still be backing off.
	since := time.Now()
	notifyOK(t, first, firstKey, "after the panic")
	waitFor(t, 20*time.Second, "the push loop to deliver again", func() bool { total, _, _ := relay.counts(); return total == 1 })
	// The first backoff is one second; without it delivery is immediate.
	if waited := time.Since(since); waited < 500*time.Millisecond {
		t.Errorf("delivered %v after a panic, want the loop to back off first", waited)
	}
	notifyOK(t, second, secondKey, "other instance")
	otherRelay.expectExactlyOnce(t, 1)
}

// A panic in one instance's watchdog is contained, and the loop goes on.
func TestPanicInTheWatchdogIsContained(t *testing.T) {
	if !inChild(t) {
		return
	}
	inject := &panicOnce{trigger: "decision watchdog failed"}
	firstDir, secondDir := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	cfg := instanceConfig(firstDir, firstPassword, "", "")
	cfg.Logger = logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: inject})
	first := mustOpen(t, New, cfg)
	second := mustOpen(t, New, instanceConfig(secondDir, firstPassword, "", ""))
	_, firstKey := createTicker(t, first, loginWith(t, first, firstPassword))
	_, secondKey := createTicker(t, second, loginWith(t, second, firstPassword))

	// Break the watchdog's query until it has reported the error once. A pending
	// deadline is what makes it run.
	mustStatus(t, request(t, first, http.MethodPost, "/api/v1/decide", map[string]any{
		"request_id": "due", "title": "due",
		"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
		"deadline_at": time.Now().Add(1500 * time.Millisecond).UTC().Format(time.RFC3339Nano),
	}, nil, firstKey), http.StatusCreated)
	db := openSideDatabase(t, firstDir)
	if _, err := db.Exec(`ALTER TABLE decisions RENAME TO decisions_hidden`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the injected panic", inject.hasFired)
	if _, err := db.Exec(`ALTER TABLE decisions_hidden RENAME TO decisions`); err != nil {
		t.Fatal(err)
	}

	// Only the watchdog can expire these: nothing reads them through the API.
	expires := func(s *Server, dir, key string) {
		w := mustStatus(t, request(t, s, http.MethodPost, "/api/v1/decide", map[string]any{
			"request_id": "expiring", "title": "expiring",
			"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
			"deadline_at": time.Now().Add(1500 * time.Millisecond).UTC().Format(time.RFC3339Nano),
		}, nil, key), http.StatusCreated)
		id := decode[struct {
			ID string `json:"id"`
		}](t, w).ID
		side := openSideDatabase(t, dir)
		waitFor(t, 20*time.Second, "the watchdog to expire a Decision", func() bool {
			var status string
			if err := side.QueryRow(`SELECT status FROM decisions WHERE tick_id=?`, id).Scan(&status); err != nil {
				t.Fatal(err)
			}
			return status == "timed_out"
		})
	}
	expires(second, secondDir, secondKey)
	expires(first, firstDir, firstKey)
}

// RelayRefreshEvery: zero checks at start (today's behaviour); a short value
// repeats; a long value delays the first check.
func TestRelayRefreshInterval(t *testing.T) {
	relay := newRecordingRelay(t)
	cfg := instanceConfig(filepath.Join(t.TempDir(), "data"), firstPassword, "", relay.srv.URL)
	s := mustOpen(t, New, cfg)
	setUpPush(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	pings := func() int { _, _, n := relay.counts(); return n }
	reopen := func(every time.Duration) (*App, int) {
		c := cfg
		c.RelayRefreshEvery = every
		before := pings()
		return mustOpen(t, New, c), before
	}

	s, before := reopen(0)
	waitFor(t, 5*time.Second, "the check at start", func() bool { return pings() == before+1 })
	_ = s.Close()

	s, before = reopen(200 * time.Millisecond)
	waitFor(t, 5*time.Second, "repeated checks", func() bool { return pings() >= before+3 })
	_ = s.Close()

	s, before = reopen(24 * time.Hour)
	time.Sleep(1500 * time.Millisecond)
	if n := pings(); n != before {
		t.Errorf("checks within 1.5s of opening with a 24h interval=%d, want 0", n-before)
	}
	_ = s.Close()
}
