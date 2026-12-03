package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// streamWriter is a flushable ResponseWriter whose Flush blocks until the gate opens.
// Holding the first Flush keeps the handler subscribed but not consuming, which makes
// hub overflow deterministic.
type streamWriter struct {
	mu        sync.Mutex
	header    http.Header
	status    int
	body      bytes.Buffer
	gate      chan struct{}
	firstOnce sync.Once
	first     chan struct{}
}

func newStreamWriter(open bool) *streamWriter {
	w := &streamWriter{header: http.Header{}, gate: make(chan struct{}), first: make(chan struct{})}
	if open {
		close(w.gate)
	}
	return w
}

func (w *streamWriter) Header() http.Header { return w.header }

func (w *streamWriter) WriteHeader(status int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = status
	}
}

func (w *streamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}

func (w *streamWriter) Flush() {
	w.firstOnce.Do(func() { close(w.first) })
	<-w.gate
}

func (w *streamWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.String()
}

type runningStream struct {
	w      *streamWriter
	cancel context.CancelFunc
	done   chan struct{}
}

func startStream(t *testing.T, ts *testServer, cookie string, open bool) *runningStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil).WithContext(ctx)
	r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookie})
	s := &runningStream{w: newStreamWriter(open), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ts.Handler().ServeHTTP(s.w, r)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
			t.Error("stream handler did not exit")
		}
	})
	select {
	case <-s.w.first:
	case <-s.done:
		t.Fatalf("stream ended before subscribing: %d %s", s.w.status, s.w.String())
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not start")
	}
	return s
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *runningStream) waitExit(t *testing.T, why string) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("stream did not end after %s", why)
	}
}

func TestStreamRequiresSession(t *testing.T) {
	ts := newUnitServer(t, nil)
	for name, opts := range map[string][]requestOption{
		"missing cookie":    nil,
		"unsigned cookie":   {withCookie("forged")},
		"untracked session": {withCookie(signSession(testSecret, testNow.Add(time.Hour), 1, "untracked"))},
	} {
		t.Run(name, func(t *testing.T) {
			w := ts.do(http.MethodGet, "/api/v1/stream", "", opts...)
			if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Type") == "text/event-stream" {
				t.Fatalf("status = %d, content type %q", w.Code, w.Header().Get("Content-Type"))
			}
			if ts.hub.SubscriberCount() != 0 {
				t.Fatal("an unauthorized request subscribed to the hub")
			}
		})
	}
}

func TestStreamDeliversTickSnapshots(t *testing.T) {
	ts := newUnitServer(t, nil)
	s := startStream(t, ts, ts.validSession("deliver"), true)
	if got := s.w.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := s.w.Header().Get("Cache-Control"); got != "no-cache, no-transform" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := s.w.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q", got)
	}
	waitFor(t, "connected comment", func() bool { return strings.Contains(s.w.String(), ": connected\n\n") })
	ts.hub.Publish(entities.Tick{ID: "tick-1", EventSequence: 42, Type: entities.TickNotification, Title: "Hello", Priority: entities.PriorityNormal})
	waitFor(t, "data event", func() bool { return strings.Count(s.w.String(), "\n\n") == 2 })

	frames := strings.Split(strings.TrimSuffix(s.w.String(), "\n\n"), "\n\n")
	if len(frames) != 2 || frames[0] != ": connected" {
		t.Fatalf("unexpected SSE frames %q", s.w.String())
	}
	payload, ok := strings.CutPrefix(frames[1], "data: ")
	if !ok {
		t.Fatalf("unexpected SSE data frame %q", frames[1])
	}
	var tick TickResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(payload)), &tick); err != nil {
		t.Fatal(err)
	}
	if tick.ID != "tick-1" || tick.EventSequence != 42 || tick.Title != "Hello" {
		t.Fatalf("unexpected snapshot %+v", tick)
	}
}

func TestStreamOverflowSendsRefresh(t *testing.T) {
	ts := newUnitServer(t, nil)
	s := startStream(t, ts, ts.validSession("overflow"), false)
	// The handler is subscribed but blocked in its first Flush, so the 16-slot queue overflows.
	for i := range 20 {
		ts.hub.Publish(entities.Tick{ID: "tick-" + strconv.Itoa(i), Type: entities.TickNotification})
	}
	close(s.w.gate)
	// Ticks 0–15 filled the queue; tick 16 overflowed it, so the queue was drained and replaced
	// by one refresh signal. Ticks 17–19 arrived afterwards and must still be delivered (F-005).
	waitFor(t, "refresh and newer events", func() bool { return strings.Count(s.w.String(), "\n\n") == 5 })
	frames := strings.Split(strings.TrimSuffix(s.w.String(), "\n\n"), "\n\n")
	if frames[0] != ": connected" || frames[1] != "event: refresh\ndata: {}" {
		t.Fatalf("first frames = %q, want connected + refresh", frames[:2])
	}
	for i, frame := range frames[2:] {
		if want := `"id":"tick-` + strconv.Itoa(17+i) + `"`; !strings.Contains(frame, want) {
			t.Fatalf("frame %d = %q, want %s", i+2, frame, want)
		}
	}
	if strings.Contains(s.w.String(), `"id":"tick-0"`) || strings.Contains(s.w.String(), `"id":"tick-16"`) {
		t.Fatalf("dropped snapshots were delivered: %q", s.w.String())
	}
}

func TestStreamEndsOnShutdownDisconnectAndRevocation(t *testing.T) {
	t.Run("server shutdown closes the stream", func(t *testing.T) {
		ts := newUnitServer(t, nil)
		s := startStream(t, ts, ts.validSession("shutdown"), true)
		ts.BeginShutdown()
		s.waitExit(t, "shutdown")
		select {
		case <-ts.ShutdownChannel():
		default:
			t.Fatal("shutdown channel is still open")
		}
	})

	t.Run("client disconnect unsubscribes", func(t *testing.T) {
		ts := newUnitServer(t, nil)
		s := startStream(t, ts, ts.validSession("disconnect"), true)
		if ts.hub.SubscriberCount() != 1 {
			t.Fatalf("subscribers = %d, want 1", ts.hub.SubscriberCount())
		}
		s.cancel()
		s.waitExit(t, "client disconnect")
		if ts.hub.SubscriberCount() != 0 {
			t.Fatalf("subscribers = %d after disconnect", ts.hub.SubscriberCount())
		}
	})

	t.Run("revoked session receives no further events", func(t *testing.T) {
		ts := newUnitServer(t, nil)
		cookie := ts.validSession("revoked")
		s := startStream(t, ts, cookie, true)
		ts.store.revokeSession(cookie)
		ts.hub.Publish(entities.Tick{ID: "secret-tick", Type: entities.TickNotification, Title: "Private"})
		s.waitExit(t, "session revocation")
		if strings.Contains(s.w.String(), "secret-tick") {
			t.Fatalf("a revoked session received an event: %q", s.w.String())
		}
		if ts.hub.SubscriberCount() != 0 {
			t.Fatal("revoked stream stayed subscribed")
		}
	})
}

func TestStreamKeepaliveStopsWhenSessionRevoked(t *testing.T) {
	ts := newUnitServer(t, nil)
	ts.Server.streamKeepaliveInterval = 15 * time.Millisecond
	cookie := ts.validSession("keepalive")
	s := startStream(t, ts, cookie, true)
	waitFor(t, "keepalive frame", func() bool { return strings.Contains(s.w.String(), ": keepalive\n\n") })
	ts.store.revokeSession(cookie)
	s.waitExit(t, "keepalive auth check after revocation")
}

func TestStreamRequiresFlusher(t *testing.T) {
	ts := newUnitServer(t, nil)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil)
	r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: ts.validSession("noflush")})
	w := &plainWriter{header: http.Header{}}
	ts.Handler().ServeHTTP(w, r)
	if w.status != http.StatusInternalServerError || !strings.Contains(w.body.String(), "streaming unavailable") {
		t.Fatalf("status = %d: %s", w.status, w.body.String())
	}
	if ts.hub.SubscriberCount() != 0 {
		t.Fatal("non-flushing writer subscribed to the hub")
	}
}

func TestStreamTopicFilteringValidationAndDelivery(t *testing.T) {
	ts := newUnitServer(t, nil)
	cookie := ts.validSession("topic-filter")

	for _, bad := range []string{`?topics=`, `?topics=%ZZ`, `?topics=[];`, `?topics=ops`, `?topics=null`, `?topics=%5B%22%22%5D`, `?topics=%5B%22%20%20%20%22%5D`} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/stream"+bad, nil)
		r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookie})
		w := &plainWriter{header: http.Header{}}
		ts.Handler().ServeHTTP(w, r)
		if w.status != http.StatusBadRequest || w.Header().Get("Content-Type") == "text/event-stream" {
			t.Fatalf("%s status = %d, want 400 before SSE", bad, w.status)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodGet, `/api/v1/stream?topics=%5B%22caf%C3%A9%22%5D`, nil).WithContext(ctx)
	r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookie})
	w := newStreamWriter(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ts.Handler().ServeHTTP(w, r)
	}()
	deadline := time.Now().Add(time.Second)
	for ts.hub.SubscriberCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	ts.hub.Publish(entities.Tick{ID: "skip-tick", EventSequence: 1, Type: entities.TickNotification, Title: "Skip", Topics: []string{"ops"}})
	ts.hub.Publish(entities.Tick{ID: "want-tick", EventSequence: 2, Type: entities.TickNotification, Title: "Want", Topics: []string{"Café"}})
	deadline = time.Now().Add(time.Second)
	for !strings.Contains(w.String(), "want-tick") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if strings.Contains(w.String(), "skip-tick") || !strings.Contains(w.String(), "want-tick") {
		t.Fatalf("unexpected filtered stream output: %q", w.String())
	}
}

type plainWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *plainWriter) Header() http.Header { return w.header }
func (w *plainWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *plainWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(p)
}
