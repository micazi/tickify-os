package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func parseLogRecords(t *testing.T, raw string) []map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	out := make([]map[string]any, 0, len(lines))
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d invalid JSON: %v\n%s", i, err, line)
		}
		out = append(out, rec)
	}
	return out
}

func TestServerLoggingSecurityHTTPAndNoSecrets(t *testing.T) {
	var buf lockedBuffer
	logger := logging.New(logging.Config{
		Level:  logging.LevelDebug,
		Format: logging.FormatJSON,
		Output: &buf,
	})
	ts := newUnitServer(t, func(cfg *Config) {
		cfg.Logger = logger
	})
	const (
		notifyKey   = "tk_live_notify_secret_value"
		badSession  = "invalid-session-cookie-secret"
		badBearer   = "tk_live_unknown_secret_value"
		validCookie = "valid-nonce"
	)
	ts.store.addTicker(notifyKey, entities.Ticker{
		ID:           "t-notify",
		Name:         "Backups",
		AllowedTypes: []entities.TickType{entities.TickNotification},
	})
	session := ts.validSession(validCookie)

	// 1. Origin rejection -> security WARN
	res := ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"App"}`,
		withHeader("Host", "localhost:8080"),
		withHeader("Origin", "https://evil.example"),
		withCookie(session),
	)
	if res.Code != http.StatusForbidden {
		t.Fatalf("origin reject status = %d, want 403", res.Code)
	}

	// 2. Invalid admin session -> security WARN (cookie value must not leak)
	res = ts.do(http.MethodGet, "/api/v1/tickers", "", withCookie(badSession))
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("invalid session status = %d, want 401", res.Code)
	}

	// 3. Invalid Bearer key -> security WARN (raw key must not leak)
	res = ts.do(http.MethodPost, "/api/v1/notify", `{"title":"Hi"}`, withHeader("Authorization", "Bearer "+badBearer))
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("invalid bearer status = %d, want 401", res.Code)
	}

	// 4. Ticker creation -> security INFO with ticker_id + key_prefix, never full key
	res = ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"Deployments"}`, withCookie(session))
	if res.Code != http.StatusCreated {
		t.Fatalf("create ticker status = %d, want 201: %s", res.Code, res.Body.String())
	}
	var created CreatedTickerResponse
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// 5. Unhandled 500 error -> http ERROR
	ts.store.tickerErr = errors.New("sqlite disk I/O error")
	res = ts.do(http.MethodPost, "/api/v1/notify", `{"title":"Hi"}`, withHeader("Authorization", "Bearer "+notifyKey))
	if res.Code != http.StatusInternalServerError {
		t.Fatalf("lookup error status = %d, want 500", res.Code)
	}

	rawLogs := buf.String()
	for _, secret := range []string{badSession, badBearer, session, notifyKey, created.Key} {
		if secret != "" && strings.Contains(rawLogs, secret) {
			t.Fatalf("server logs leaked secret %q:\n%s", secret, rawLogs)
		}
	}

	records := parseLogRecords(t, rawLogs)
	var sawOriginWarn, sawSessionWarn, sawBearerWarn, sawTickerCreate, sawHTTPError bool
	for _, rec := range records {
		cat, _ := rec["category"].(string)
		lvl, _ := rec["level"].(string)
		msg, _ := rec["msg"].(string)
		switch {
		case cat == "security" && lvl == "WARN" && strings.Contains(msg, "origin"):
			sawOriginWarn = true
		case cat == "security" && lvl == "WARN" && strings.Contains(msg, "session"):
			sawSessionWarn = true
		case cat == "security" && lvl == "WARN" && strings.Contains(msg, "ticker"):
			sawBearerWarn = true
		case cat == "security" && lvl == "INFO" && strings.Contains(msg, "ticker created"):
			if rec["key_prefix"] != created.KeyPrefix {
				t.Fatalf("ticker created key_prefix = %v, want %q", rec["key_prefix"], created.KeyPrefix)
			}
			sawTickerCreate = true
		case cat == "http" && lvl == "ERROR":
			sawHTTPError = true
		}
	}
	if !sawOriginWarn || !sawSessionWarn || !sawBearerWarn || !sawTickerCreate || !sawHTTPError {
		t.Fatalf("missing expected log events (origin=%v session=%v bearer=%v create=%v httpErr=%v):\n%s",
			sawOriginWarn, sawSessionWarn, sawBearerWarn, sawTickerCreate, sawHTTPError, rawLogs)
	}
}

func TestServerStreamLogging(t *testing.T) {
	var buf lockedBuffer
	logger := logging.New(logging.Config{
		Level:  logging.LevelDebug,
		Format: logging.FormatJSON,
		Output: &buf,
	})
	ts := newUnitServer(t, func(cfg *Config) {
		cfg.Logger = logger
	})
	session := ts.validSession("sse-nonce")

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: session})
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		ts.Handler().ServeHTTP(w, req)
	}()

	cancel()
	<-done

	records := parseLogRecords(t, buf.String())
	var sawConnect, sawDisconnect bool
	for _, rec := range records {
		if rec["category"] == "http" && rec["level"] == "DEBUG" {
			if msg, _ := rec["msg"].(string); strings.Contains(msg, "sse stream connected") {
				sawConnect = true
			} else if strings.Contains(msg, "sse stream disconnected") {
				sawDisconnect = true
			}
		}
	}
	if !sawConnect || !sawDisconnect {
		t.Fatalf("expected sse connect and disconnect debug logs, got:\n%s", buf.String())
	}
}
