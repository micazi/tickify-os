package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func TestBearerKey(t *testing.T) {
	for _, tc := range []struct {
		header string
		key    string
		ok     bool
	}{
		{"Bearer tk_live_abc", "tk_live_abc", true},
		{"", "", false},
		{"Bearer ", "", false},
		{"bearer tk_live_abc", "", false},
		{"Basic dXNlcjpwYXNz", "", false},
		{"tk_live_abc", "", false},
	} {
		key, err := bearerKey(tc.header)
		if tc.ok != (err == nil) || key != tc.key {
			t.Errorf("bearerKey(%q) = %q, %v", tc.header, key, err)
		}
		if err != nil && !errors.Is(err, entities.ErrTickerKeyRequired) {
			t.Errorf("bearerKey(%q) error %v is not ErrTickerKeyRequired", tc.header, err)
		}
	}
}

func TestTickerGuardOnPublicRoutes(t *testing.T) {
	const (
		notifyKey   = "tk_live_notify"
		progressKey = "tk_live_progress_only"
		revokedKey  = "tk_live_revoked"
	)
	setup := func(t *testing.T) *testServer {
		ts := newUnitServer(t, nil)
		ts.store.addTicker(notifyKey, entities.Ticker{ID: "t-notify", Name: "Backups", AllowedTypes: []entities.TickType{entities.TickNotification}})
		ts.store.addTicker(progressKey, entities.Ticker{ID: "t-progress", Name: "Jobs", AllowedTypes: []entities.TickType{entities.TickProgress}})
		ts.store.addTicker(revokedKey, entities.Ticker{ID: "t-revoked", Name: "Old", RevokedAt: testNow.Add(-time.Hour).Format(time.RFC3339Nano), AllowedTypes: entities.TickerTypes()})
		return ts
	}
	body := `{"title":"Backup finished"}`

	for _, tc := range []struct {
		name   string
		opts   func(ts *testServer) []requestOption
		setup  func(ts *testServer)
		want   int
		detail string
	}{
		{"missing key", func(*testServer) []requestOption { return nil }, nil, http.StatusUnauthorized, "Ticker Key required"},
		{"non-bearer scheme", func(*testServer) []requestOption { return []requestOption{withHeader("Authorization", "Basic abc")} }, nil, http.StatusUnauthorized, "Ticker Key required"},
		{"unknown key", func(*testServer) []requestOption {
			return []requestOption{withHeader("Authorization", "Bearer tk_live_unknown")}
		}, nil, http.StatusUnauthorized, "invalid Ticker Key"},
		{"revoked key", func(*testServer) []requestOption {
			return []requestOption{withHeader("Authorization", "Bearer "+revokedKey)}
		}, nil, http.StatusUnauthorized, "invalid Ticker Key"},
		{"disallowed Tick type", func(*testServer) []requestOption {
			return []requestOption{withHeader("Authorization", "Bearer "+progressKey)}
		}, nil, http.StatusForbidden, "does not allow"},
		{"admin session is not a Ticker credential", func(ts *testServer) []requestOption { return []requestOption{withCookie(ts.validSession("cookie"))} }, nil, http.StatusUnauthorized, "Ticker Key required"},
		{"key lookup failure is retryable 500", func(*testServer) []requestOption {
			return []requestOption{withHeader("Authorization", "Bearer "+notifyKey)}
		},
			func(ts *testServer) { ts.store.tickerErr = errors.New("database is locked") }, http.StatusInternalServerError, "could not verify Ticker Key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := setup(t)
			if tc.setup != nil {
				tc.setup(ts)
			}
			w := ts.do(http.MethodPost, "/api/v1/notify", body, tc.opts(ts)...)
			if w.Code != tc.want || !strings.Contains(w.Body.String(), tc.detail) {
				t.Fatalf("status = %d, want %d with %q: %s", w.Code, tc.want, tc.detail, w.Body)
			}
			if strings.Contains(w.Body.String(), "database is locked") {
				t.Fatalf("storage detail leaked: %s", w.Body)
			}
			if len(ts.store.notifications) != 0 {
				t.Fatal("a rejected request persisted a notification")
			}
		})
	}

	t.Run("authorized key creates and publishes the Tick", func(t *testing.T) {
		ts := setup(t)
		ts.store.topics["backup"] = entities.Topic{Name: "backup"}
		events, unsubscribe := ts.hub.Subscribe()
		defer unsubscribe()
		w := ts.do(http.MethodPost, "/api/v1/notify", `{"title":"  Backup finished  ","topics":["backup"]}`, withHeader("Authorization", "Bearer "+notifyKey))
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
		var got TickResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.TickerID != "t-notify" || got.TickerName != "Backups" || got.Type != "notification" || got.Title != "Backup finished" || got.Priority != "normal" || got.Progress != nil || got.Decision != nil {
			t.Fatalf("unexpected Tick: %+v", got)
		}
		select {
		case event := <-events:
			if event.Refresh || event.Tick.ID != got.ID {
				t.Fatalf("unexpected published event: %+v", event)
			}
		case <-time.After(time.Second):
			t.Fatal("notification was not published")
		}
	})

	t.Run("validation failure maps to 400", func(t *testing.T) {
		ts := setup(t)
		w := ts.do(http.MethodPost, "/api/v1/notify", `{"title":"Ok","priority":"low"}`, withHeader("Authorization", "Bearer "+notifyKey))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "priority must be normal, high, or urgent") {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
	})
}
