package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"bytes"
	"encoding/json"
)

const (
	testIdle = 10 * time.Second
	// Long enough for a connection last used now to have been closed.
	pastIdle = testIdle + 2*time.Second
)

// An instance with nothing pending runs no periodic queries. The pool is
// set to drop idle connections here, which makes any later query visible.
func TestIdleInstanceRunsNoQueries(t *testing.T) {
	cases := map[string]func(t *testing.T, relay *memRelay, a *App){
		"new": func(*testing.T, *memRelay, *App) {},
		"nothing that can expire": func(t *testing.T, _ *memRelay, a *App) {
			_, key := createTicker(t, a, loginWith(t, a, firstPassword))
			progress(t, a, key, "forever", newProgress(0))
			progress(t, a, key, "done", newProgress(3600))
			progress(t, a, key, "done", map[string]any{"sequence": 2, "status": "completed"})
		},
		"child left ongoing under a failed parent": func(t *testing.T, _ *memRelay, a *App) {
			_, key := createTicker(t, a, loginWith(t, a, firstPassword))
			progress(t, a, key, "job", newProgress(3600))
			progress(t, a, key, "job.part", map[string]any{"title": "Part", "sequence": 1, "allocation": 50, "inactivity_timeout_seconds": 5})
			progress(t, a, key, "job", map[string]any{"sequence": 2, "status": "failed"})
		},
		"after every deadline has fired": func(t *testing.T, _ *memRelay, a *App) {
			_, key := createTicker(t, a, loginWith(t, a, firstPassword))
			progress(t, a, key, "job", newProgress(30))
			decide(t, a, key, "one", time.Minute)
			advance(2 * time.Minute)
		},
		"relay key and nothing to send": func(t *testing.T, _ *memRelay, a *App) {
			setUpPush(t, a)
		},
		"after delivery": func(t *testing.T, _ *memRelay, a *App) {
			notifyOK(t, a, setUpPush(t, a), "one")
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				relay := useMemRelay(t)
				a := mustOpen(t, New, timerConfig(t))
				prepare(t, relay, a)
				a.store.DB().SetConnMaxIdleTime(testIdle)
				advance(time.Minute)
				noQueries(t, a, time.Hour)
			})
		})
	}
}

// A rejected relay key is not tried again and again.
func TestRejectedRelayKeyDoesNotSpin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a := mustOpen(t, New, timerConfig(t))
		key := setUpPush(t, a)
		relay.setReply(rejectEvery)
		for range 5 {
			notifyOK(t, a, key, "rejected")
		}
		a.store.DB().SetConnMaxIdleTime(testIdle)
		advance(time.Minute)
		sent := len(relay.pushTimes())
		if sent == 0 || sent > 5 {
			t.Fatalf("pushes with a rejected key = %d, want 1 to 5, one per alert at most", sent)
		}
		noQueries(t, a, time.Hour)
		wantPushes(t, relay, sent, "an hour later")
	})
}

// A queued alert that cannot be sent is tried at most once a second.
func TestUnsendableAlertCannotSpin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useMemRelay(t)
		tries := &logTimes{match: "push relay delivery problem"}
		cfg := timerConfig(t)
		cfg.Logger = tries.logger()
		a := mustOpen(t, New, cfg)
		setUpPush(t, a)
		cookie := loginWith(t, a, firstPassword)
		device := queryString(t, a, `SELECT id FROM connected_devices`)
		execDB(t, a, `UPDATE push_settings SET relay_key_enc='unreadable'`)
		// The test push queues an alert and wakes the worker.
		mustStatus(t, request(t, a, http.MethodPost, "/api/v1/admin/devices/"+device+"/test-push", nil, cookie, ""), http.StatusAccepted)
		advance(time.Minute)
		if n := len(tries.all()); n < 2 || n > 61 {
			t.Errorf("attempts in a minute = %d, want at least a retry and at most one a second", n)
		}
	})
}

// Idle close is off unless configured: the connection stays open as before.
func TestIdleCloseIsOffByDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := mustOpen(t, New, timerConfig(t))
		loginWith(t, a, firstPassword)
		advance(time.Hour)
		stats := a.store.DB().Stats()
		if stats.OpenConnections != 1 || stats.MaxIdleTimeClosed != 0 || stats.MaxLifetimeClosed != 0 {
			t.Errorf("default pool after an idle hour: %+v", stats)
		}
	})
}

// With a timeout set, an idle instance holds no database connection, and
// the next request reopens one with the same settings, data and credentials.
func TestIdleCloseReopensWithDataAndSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useMemRelay(t)
		a := mustOpen(t, New, withDBIdle(t, timerConfig(t), testIdle))
		cookie := loginWith(t, a, firstPassword)
		_, code := createDevicePairing(t, a, cookie, firstPassword)
		_, token := pairEncryptedDevice(t, a, code)
		mustStatus(t, request(t, a, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, cookie, ""), http.StatusOK)
		_, key := createTicker(t, a, cookie)
		notifyOK(t, a, key, "kept")
		// Only the items: the page also carries a cutoff that moves with time.
		items := func() string {
			w := mustStatus(t, request(t, a, http.MethodGet, "/api/v1/feed", nil, cookie, ""), http.StatusOK)
			return string(decode[struct {
				Items json.RawMessage `json:"items"`
			}](t, w).Items)
		}
		feed := items()

		for round := range 3 {
			advance(time.Hour)
			if n := a.store.DB().Stats().OpenConnections; n != 0 {
				t.Fatalf("round %d: open database connections after an idle hour = %d", round, n)
			}
			if after := items(); after != feed {
				t.Fatalf("round %d: feed items changed\nbefore: %s\nafter:  %s", round, feed, after)
			}
			mustStatus(t, request(t, a, http.MethodGet, "/api/v1/devices/me", nil, nil, token), http.StatusOK)
			for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "synchronous": "2", "busy_timeout": "5000"} {
				if got := queryString(t, a, "PRAGMA "+pragma); got != want {
					t.Errorf("round %d: %s on the reopened connection = %s, want %s", round, pragma, got, want)
				}
			}
		}
		notifyOK(t, a, key, "written after reopening")
		if got := queryString(t, a, `SELECT COUNT(*) FROM ticks`); got != "2" {
			t.Errorf("ticks = %s, want 2", got)
		}
	})
}

// A timeout set in the config leaves an idle instance with relay keys
// free of both connections and queries.
func TestConfiguredIdleInstanceHoldsNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useMemRelay(t)
		a := mustOpen(t, New, withDBIdle(t, timerConfig(t), testIdle))
		setUpPush(t, a)
		advance(pastIdle)
		noQueries(t, a, time.Hour)
	})
}

// Live streams and awaited Decisions outlast an idle close.
func TestLiveStreamAndAwaitSurviveIdleClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := mustOpen(t, New, withDBIdle(t, timerConfig(t), testIdle))
		cookie := loginWith(t, a, firstPassword)
		_, key := createTicker(t, a, cookie)
		stream := openStream(t, a, cookie)

		body, _ := json.Marshal(map[string]any{
			"request_id": "held", "title": "held", "timeout_seconds": 86400,
			"options": []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
		})
		r := httptest.NewRequest(http.MethodPost, "/api/v1/decide?await=true", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		awaited := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.Handler().ServeHTTP(awaited, r)
		}()

		// The stream checks its session now and then; look for a closed moment
		// between those checks.
		advance(5 * time.Minute)
		closedBefore := a.store.DB().Stats().MaxIdleTimeClosed
		advance(5 * time.Minute)
		if a.store.DB().Stats().MaxIdleTimeClosed == closedBefore {
			t.Error("the connection was never closed while a stream and an await were open")
		}
		if stream.closed() {
			t.Fatal("the stream ended during the idle close")
		}
		id := queryString(t, a, `SELECT tick_id FROM decisions WHERE request_id='held'`)
		notifyOK(t, a, key, "after the idle close")
		mustStatus(t, request(t, a, http.MethodPost, "/api/v1/decisions/"+id+"/respond", map[string]string{"option_id": "yes"}, cookie, ""), http.StatusOK)
		advance(time.Second)
		select {
		case <-done:
		default:
			t.Fatal("the await did not return after the answer")
		}
		if awaited.Code/100 != 2 || !strings.Contains(awaited.Body.String(), `"selected_option":"yes"`) {
			t.Errorf("await answer = %d %s", awaited.Code, awaited.Body.String())
		}
		if !stream.contains("after the idle close") || stream.closed() {
			t.Error("the stream did not carry an event after the idle close")
		}
	})
}
