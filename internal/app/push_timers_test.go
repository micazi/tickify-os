package app

import (
	"net/http"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// pushInstance is an idle instance with one push-ready device and a relay key.
func pushInstance(t *testing.T, cfg Config) (a *App, key string) {
	t.Helper()
	a = mustOpen(t, New, cfg)
	key = setUpPush(t, a)
	advance(10 * time.Minute)
	return a, key
}

func wantPushes(t *testing.T, relay *memRelay, n int, when string) {
	t.Helper()
	if got := len(relay.pushTimes()); got != n {
		t.Fatalf("pushes %s = %d, want %d", when, got, n)
	}
}

func insertDue(t *testing.T, a *App, id string, at time.Time) {
	t.Helper()
	execDB(t, a, `INSERT INTO push_outbox (tick_id, event, device_id, payload, urgent, created_at, next_attempt_at)
		SELECT ?, 'notification.new', id, '{}', 1, ?, ? FROM connected_devices`, id, time.Now().Unix(), at.Unix())
}

func nextAttempt(t *testing.T, a *App) time.Time {
	t.Helper()
	unix, err := strconv.ParseInt(queryString(t, a, `SELECT next_attempt_at FROM push_outbox`), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return time.Unix(unix, 0)
}

// An outbox row and a test push are sent within a second.
func TestNewAlertsAreSentWithinASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, key := pushInstance(t, timerConfig(t))
		notifyOK(t, a, key, "one")
		advance(time.Second)
		wantPushes(t, relay, 1, "a second after a notification")

		advance(10 * time.Minute)
		device := queryString(t, a, `SELECT id FROM connected_devices`)
		mustStatus(t, request(t, a, http.MethodPost, "/api/v1/admin/devices/"+device+"/test-push", nil, loginWith(t, a, firstPassword), ""), http.StatusAccepted)
		advance(time.Second)
		wantPushes(t, relay, 2, "a second after a test push")
	})
}

// Saving the relay key sends what is waiting within a second.
func TestSavingTheRelayKeySendsWaitingAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, _ := pushInstance(t, timerConfig(t))
		cookie := loginWith(t, a, firstPassword)
		execDB(t, a, `UPDATE push_settings SET relay_key_enc=''`)
		insertDue(t, a, "waiting", time.Now())
		advance(time.Minute)
		wantPushes(t, relay, 0, "without a relay key")

		mustStatus(t, request(t, a, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, cookie, ""), http.StatusOK)
		advance(time.Second)
		wantPushes(t, relay, 1, "a second after saving the key")
	})
}

// A delivery the relay asked to retry is sent again when it is due, with
// no other event to prompt it.
func TestDeliveryRetryFiresWhenDue(t *testing.T) {
	replies := map[string]func(int) (int, http.Header, map[string]any){
		"whole request": retryFirst(90),
		"one target": func(n int) (int, http.Header, map[string]any) {
			if n == 1 {
				return http.StatusOK, nil, map[string]any{"status": "retry", "retry_after": 90}
			}
			return http.StatusOK, nil, map[string]any{"status": "sent"}
		},
	}
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				relay := useMemRelay(t)
				a, key := pushInstance(t, timerConfig(t))
				relay.setReply(reply)
				notifyOK(t, a, key, "one")
				advance(time.Second)
				wantPushes(t, relay, 1, "at first")
				due := nextAttempt(t, a)
				advance(time.Until(due) - 100*time.Millisecond)
				wantPushes(t, relay, 1, "before the retry is due")
				advance(time.Until(due) + time.Second)
				wantPushes(t, relay, 2, "a second after the retry is due")
				advance(10 * time.Minute)
				wantPushes(t, relay, 2, "after delivery")
			})
		})
	}
}

// A retry stored before a restart is sent when due, and one already due
// is sent at once. No relay check runs at start to prompt either.
func TestStoredRetriesFireAfterRestart(t *testing.T) {
	t.Run("due later", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			relay := useMemRelay(t)
			cfg := timerConfig(t)
			a, key := pushInstance(t, cfg)
			relay.setReply(retryFirst(90))
			notifyOK(t, a, key, "one")
			advance(time.Second)
			due := nextAttempt(t, a)
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			advance(10 * time.Second)
			mustOpen(t, New, cfg)
			advance(time.Until(due) - 100*time.Millisecond)
			wantPushes(t, relay, 1, "before the retry is due")
			advance(time.Until(due) + time.Second)
			wantPushes(t, relay, 2, "a second after the retry is due")
		})
	})
	t.Run("already due", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			relay := useMemRelay(t)
			cfg := timerConfig(t)
			a, _ := pushInstance(t, cfg)
			insertDue(t, a, "overdue", time.Now().Add(-time.Minute))
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			before := len(relay.pushTimes())
			mustOpen(t, New, cfg)
			advance(time.Second)
			wantPushes(t, relay, before+1, "a second after start")
		})
	})
}

// A retry passed by a clock jump is sent within a minute.
func TestRetryPassedByAClockJumpIsSentWithinAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, key := pushInstance(t, timerConfig(t))
		relay.setReply(retryFirst(3600))
		notifyOK(t, a, key, "one")
		advance(10 * time.Second)
		execDB(t, a, `UPDATE push_outbox SET next_attempt_at=?`, time.Now().Add(-time.Minute).Unix())
		advance(time.Minute + 100*time.Millisecond)
		wantPushes(t, relay, 2, "a minute after the jump")
	})
}
