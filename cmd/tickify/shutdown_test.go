package main

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const stopRelayKey = "tkr_test_abcdefghijklmnop"

// slowRelay answers each push after delay and records its collapse keys.
type slowRelay struct {
	srv     *httptest.Server
	mu      sync.Mutex
	delay   time.Duration
	keys    []string
	arrived chan struct{}
	done    chan struct{}
}

func newSlowRelay(t *testing.T) *slowRelay {
	t.Helper()
	f := &slowRelay{arrived: make(chan struct{}, 4096), done: make(chan struct{})}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() { close(f.done); f.srv.Close() })
	return f
}

func (f *slowRelay) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/v1/ping" {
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
	for range body.Targets {
		f.keys = append(f.keys, body.CollapseKey)
	}
	delay := f.delay
	f.mu.Unlock()
	select {
	case f.arrived <- struct{}{}:
	default:
	}
	select {
	case <-time.After(delay):
	case <-f.done:
	}
	results := make([]map[string]any, len(body.Targets))
	for i := range results {
		results[i] = map[string]any{"index": i, "status": "sent"}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

func (f *slowRelay) setDelay(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delay = d
}

func (f *slowRelay) counts() (total, unique int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]bool{}
	for _, k := range f.keys {
		seen[k] = true
	}
	return len(f.keys), len(seen)
}

func (f *slowRelay) drainArrivals() {
	for {
		select {
		case <-f.arrived:
		default:
			return
		}
	}
}

func (f *slowRelay) expectExactlyOnce(t *testing.T, accepted int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, unique := f.counts(); unique >= accepted {
			break
		}
		if time.Now().After(deadline) {
			total, unique := f.counts()
			t.Fatalf("accepted=%d, pushed=%d (distinct %d): notifications are missing", accepted, total, unique)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Longer than the one-second delivery tick, to catch a repeat.
	time.Sleep(1300 * time.Millisecond)
	if total, unique := f.counts(); total != accepted || unique != accepted {
		t.Fatalf("accepted=%d, pushed=%d, distinct=%d: want one push each", accepted, total, unique)
	}
}

type process struct {
	cmd    *exec.Cmd
	done   chan error
	output *bytes.Buffer
	addr   string
}

func startProcess(t *testing.T, binary, dataDir, relayURL string) *process {
	t.Helper()
	port := availablePort(t)
	p := &process{cmd: exec.Command(binary), done: make(chan error, 1), output: &bytes.Buffer{}, addr: fmt.Sprintf("127.0.0.1:%d", port)}
	p.cmd.Env = append(serverEnvironment(dataDir, port), "PUSH_RELAY_URL="+relayURL, "LOG_LEVEL=warn")
	// The listening line is logged at info, so health is polled instead.
	p.cmd.Stdout, p.cmd.Stderr = p.output, p.output
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() {
		if p.done != nil {
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := client.Get("http://" + p.addr + "/healthz")
		if err == nil {
			res.Body.Close()
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become healthy:\n%s", p.output)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *process) interrupt(t *testing.T) time.Time {
	t.Helper()
	at := time.Now()
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	return at
}

// waitExit requires a clean exit within ten seconds of the interrupt.
func (p *process) waitExit(t *testing.T, interrupted time.Time) {
	t.Helper()
	select {
	case err := <-p.done:
		p.done = nil
		if err != nil {
			t.Fatalf("server exit: %v\n%s", err, p.output)
		}
	case <-time.After(time.Until(interrupted.Add(10 * time.Second))):
		t.Fatalf("server still running 10s after the interrupt\n%s", p.output)
	}
}

// call sends one request and decodes a JSON answer into out when out is not nil.
func (p *process) call(t *testing.T, method, path, body string, cookie *http.Cookie, bearer string, want int, out any) []*http.Cookie {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+p.addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		t.Fatalf("%s %s status=%d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	return res.Cookies()
}

func (p *process) setUpPush(t *testing.T) string {
	t.Helper()
	cookie := p.call(t, http.MethodPost, "/api/v1/session", `{"username":"admin","password":"test-password"}`, nil, "", http.StatusOK, nil)[0]
	var pairing struct{ Code string }
	p.call(t, http.MethodPost, "/api/v1/admin/devices/pairings", `{"password":"test-password"}`, cookie, "", http.StatusCreated, &pairing)
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var paired struct{ Token string }
	p.call(t, http.MethodPost, "/api/v1/devices/pair", fmt.Sprintf(`{"code":%q,"platform":"android","enc_public_key":%q}`,
		pairing.Code, base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())), nil, "", http.StatusCreated, &paired)
	p.call(t, http.MethodPut, "/api/v1/devices/me/push", `{"env":"fcm","token":"device-push-token"}`, nil, paired.Token, http.StatusOK, nil)
	p.call(t, http.MethodPut, "/api/v1/admin/push-relay", fmt.Sprintf(`{"key":%q}`, stopRelayKey), cookie, "", http.StatusOK, nil)
	var ticker struct{ Key string }
	p.call(t, http.MethodPost, "/api/v1/tickers", `{"name":"Stops"}`, cookie, "", http.StatusCreated, &ticker)
	return ticker.Key
}

// lateRequest is a notification whose body is still arriving.
type lateRequest struct {
	conn net.Conn
	rest string
}

func (p *process) startLate(t *testing.T, key, title string) *lateRequest {
	t.Helper()
	conn, err := net.DialTimeout("tcp", p.addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	body := fmt.Sprintf(`{"title":%q}`, title)
	head := fmt.Sprintf("POST /api/v1/notify HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		p.addr, key, len(body))
	half := len(body) / 2
	if _, err := io.WriteString(conn, head+body[:half]); err != nil {
		t.Fatal(err)
	}
	return &lateRequest{conn: conn, rest: body[half:]}
}

func (r *lateRequest) finish(t *testing.T) int {
	t.Helper()
	_ = r.conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(r.conn, r.rest); err != nil {
		t.Fatalf("finish request: %v", err)
	}
	res, err := http.ReadResponse(bufio.NewReader(r.conn), nil)
	if err != nil {
		t.Fatalf("no answer to a request in progress at the interrupt: %v", err)
	}
	res.Body.Close()
	return res.StatusCode
}

// Through the real shutdown path, repeatedly, with a slow relay, a send in
// flight, and requests that finish after the interrupt: every accepted
// notification is pushed exactly once across restarts.
func TestInterruptLosesAndRepeatsNoPush(t *testing.T) {
	runs := 50
	if testing.Short() {
		runs = 5
	}
	binary := buildServerBinary(t)
	dataDir := t.TempDir()
	relay := newSlowRelay(t)
	p := startProcess(t, binary, dataDir, relay.srv.URL)
	key := p.setUpPush(t)

	accepted := 0
	for run := range runs {
		relay.setDelay(100 * time.Millisecond)
		for i := range 4 {
			p.call(t, http.MethodPost, "/api/v1/notify", fmt.Sprintf(`{"title":"run %d early %d"}`, run, i), nil, key, http.StatusCreated, nil)
			accepted++
		}
		late := []*lateRequest{
			p.startLate(t, key, fmt.Sprintf("run %d late 0", run)),
			p.startLate(t, key, fmt.Sprintf("run %d late 1", run)),
		}
		// Let the server read the headers of the late requests.
		time.Sleep(50 * time.Millisecond)
		relay.drainArrivals()
		select {
		case <-relay.arrived:
		case <-time.After(5 * time.Second):
			t.Fatalf("run %d: no send in flight\n%s", run, p.output)
		}
		at := p.interrupt(t)
		time.Sleep(30 * time.Millisecond)
		for _, r := range late {
			if status := r.finish(t); status != http.StatusCreated {
				t.Fatalf("run %d: request in progress answered %d", run, status)
			}
			accepted++
		}
		p.waitExit(t, at)
		if total, unique := relay.counts(); total != unique {
			t.Fatalf("run %d: %d repeated pushes", run, total-unique)
		}
		relay.setDelay(0)
		p = startProcess(t, binary, dataDir, relay.srv.URL)
	}
	relay.expectExactlyOnce(t, accepted)
	p.waitExit(t, p.interrupt(t))
}

// The database stays open until requests in progress are done, however
// long after the interrupt they finish within the stop budget.
func TestInterruptWaitsForARequestThatFinishesLate(t *testing.T) {
	binary := buildServerBinary(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	relay := newSlowRelay(t)
	p := startProcess(t, binary, dataDir, relay.srv.URL)
	key := p.setUpPush(t)

	late := p.startLate(t, key, "finished late")
	// Let the server read the headers of the request.
	time.Sleep(100 * time.Millisecond)
	at := p.interrupt(t)
	// Long enough for a server that does not wait to have closed everything.
	time.Sleep(2 * time.Second)
	if status := late.finish(t); status != http.StatusCreated {
		t.Fatalf("request in progress answered %d", status)
	}
	p.waitExit(t, at)
	p = startProcess(t, binary, dataDir, relay.srv.URL)
	relay.expectExactlyOnce(t, 1)
	p.waitExit(t, p.interrupt(t))
}

// A long queue behind a slow relay does not delay the stop.
func TestInterruptWithABacklogStopsInTime(t *testing.T) {
	binary := buildServerBinary(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	relay := newSlowRelay(t)
	p := startProcess(t, binary, dataDir, relay.srv.URL)
	key := p.setUpPush(t)

	// Sending all of these would take 18 seconds.
	relay.setDelay(1500 * time.Millisecond)
	for i := range 12 {
		p.call(t, http.MethodPost, "/api/v1/notify", fmt.Sprintf(`{"title":"backlog %d"}`, i), nil, key, http.StatusCreated, nil)
	}
	select {
	case <-relay.arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("no send in flight")
	}
	p.waitExit(t, p.interrupt(t))
	relay.setDelay(0)
	p = startProcess(t, binary, dataDir, relay.srv.URL)
	relay.expectExactlyOnce(t, 12)
	p.waitExit(t, p.interrupt(t))
}

// The whole stop stays within ten seconds even when a request never
// finishes and the relay never answers; the unsent alert survives.
func TestInterruptIsBoundedWhenNothingFinishes(t *testing.T) {
	binary := buildServerBinary(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	relay := newSlowRelay(t)
	p := startProcess(t, binary, dataDir, relay.srv.URL)
	key := p.setUpPush(t)

	relay.setDelay(time.Hour)
	p.call(t, http.MethodPost, "/api/v1/notify", `{"title":"unanswered"}`, nil, key, http.StatusCreated, nil)
	select {
	case <-relay.arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("no send in flight")
	}
	p.startLate(t, key, "never finished")
	p.waitExit(t, p.interrupt(t))
	relay.setDelay(0)
	p = startProcess(t, binary, dataDir, relay.srv.URL)
	// It may be sent again, but it must not be lost.
	deadline := time.Now().Add(20 * time.Second)
	for {
		total, unique := relay.counts()
		if total >= 2 && unique == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("unsent alert not retried: pushes=%d distinct=%d", total, unique)
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.waitExit(t, p.interrupt(t))
}
