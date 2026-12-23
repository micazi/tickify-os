package app

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// Every change that creates, moves or removes a deadline is noticed, and
// each deadline fires within one second.
func TestDeadlinesFireWithinASecond(t *testing.T) {
	cases := map[string]func(t *testing.T, a *App, cookie *http.Cookie, key string){
		"Decision created": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			id := decide(t, a, key, "one", 90*time.Second)
			decisionTimesOut(t, a, id, time.Now().Add(90*time.Second))
		},
		"await Decision left without its caller": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			tick, _, err := a.useCases.Decisions.Create(context.Background(), key, entities.DecisionInput{
				RequestID: "one", Title: "one", TimeoutSeconds: ptr(int64(90)),
				Options: []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
			}, true)
			if err != nil {
				t.Fatal(err)
			}
			decisionTimesOut(t, a, tick.ID, time.Now().Add(90*time.Second))
		},
		"Decision created before the one being waited for": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			late := decide(t, a, key, "late", time.Hour)
			lateAt := time.Now().Add(time.Hour)
			advance(10 * time.Second)
			early := decide(t, a, key, "early", 2*time.Second)
			decisionTimesOut(t, a, early, time.Now().Add(2*time.Second))
			decisionTimesOut(t, a, late, lateAt)
		},
		"earliest Decision resolved": func(t *testing.T, a *App, cookie *http.Cookie, key string) {
			first := decide(t, a, key, "first", 30*time.Second)
			second := decide(t, a, key, "second", 90*time.Second)
			secondAt := time.Now().Add(90 * time.Second)
			mustStatus(t, request(t, a, http.MethodPost, "/api/v1/decisions/"+first+"/respond", map[string]string{"option_id": "yes"}, cookie, ""), http.StatusOK)
			decisionTimesOut(t, a, second, secondAt)
			if got := decisionStatus(t, a, first); got != "chosen" {
				t.Errorf("resolved Decision = %q", got)
			}
		},
		"earliest Decision cancelled": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			first := decide(t, a, key, "first", 30*time.Second)
			second := decide(t, a, key, "second", 90*time.Second)
			secondAt := time.Now().Add(90 * time.Second)
			if _, err := a.useCases.Decisions.Cancel(context.Background(), key, first); err != nil {
				t.Fatal(err)
			}
			decisionTimesOut(t, a, second, secondAt)
			if got := decisionStatus(t, a, first); got != "cancelled" {
				t.Errorf("cancelled Decision = %q", got)
			}
		},
		"Progress created": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(20))
			progressFails(t, a, "job", time.Now().Add(20*time.Second))
		},
		"Progress update shortens the timeout": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(3600))
			advance(10 * time.Second)
			progress(t, a, key, "job", map[string]any{"sequence": 2, "inactivity_timeout_seconds": 2})
			progressFails(t, a, "job", time.Now().Add(2*time.Second))
		},
		"Progress update moves the deadline on": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(30))
			advance(25 * time.Second)
			progress(t, a, key, "job", map[string]any{"sequence": 2, "percentage": 50})
			progressFails(t, a, "job", time.Now().Add(30*time.Second))
		},
		"earliest Progress finished": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "first", newProgress(20))
			progress(t, a, key, "second", newProgress(50))
			secondAt := time.Now().Add(50 * time.Second)
			progress(t, a, key, "first", map[string]any{"sequence": 2, "status": "completed"})
			progressFails(t, a, "second", secondAt)
			if got := progressStatus(t, a, "first"); got != "completed" {
				t.Errorf("finished Progress = %q", got)
			}
		},
		"child Progress created under a slower parent": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(3600))
			advance(10 * time.Second)
			progress(t, a, key, "job.part", map[string]any{"title": "Part", "sequence": 1, "allocation": 50, "inactivity_timeout_seconds": 20})
			progressFails(t, a, "job.part", time.Now().Add(20*time.Second))
			if got := progressStatus(t, a, "job"); got != "ongoing" {
				t.Errorf("parent = %q", got)
			}
		},
		"child activity moves the parent's deadline": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(30))
			progress(t, a, key, "job.part", map[string]any{"title": "Part", "sequence": 1, "allocation": 50, "inactivity_timeout_seconds": 0})
			advance(25 * time.Second)
			progress(t, a, key, "job.part", map[string]any{"sequence": 2, "percentage": 50})
			progressFails(t, a, "job", time.Now().Add(30*time.Second))
		},
		"Decision and Progress together": func(t *testing.T, a *App, _ *http.Cookie, key string) {
			progress(t, a, key, "job", newProgress(20))
			jobAt := time.Now().Add(20 * time.Second)
			id := decide(t, a, key, "one", 40*time.Second)
			decisionAt := time.Now().Add(40 * time.Second)
			progressFails(t, a, "job", jobAt)
			decisionTimesOut(t, a, id, decisionAt)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := mustOpen(t, New, timerConfig(t))
				cookie := loginWith(t, a, firstPassword)
				_, key := createTicker(t, a, cookie)
				// With nothing pending, the scheduler has gone to sleep.
				advance(10 * time.Minute)
				run(t, a, cookie, key)
			})
		})
	}
}

// An expiry reaches live subscribers, not only the database.
func TestExpiryReachesLiveStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := mustOpen(t, New, timerConfig(t))
		cookie := loginWith(t, a, firstPassword)
		_, key := createTicker(t, a, cookie)
		progress(t, a, key, "job", newProgress(30))
		stream := openStream(t, a, cookie)
		advance(31 * time.Second)
		if !stream.contains(`"status":"failed"`) {
			t.Error("no live event for the failed Progress within a second of its deadline")
		}
	})
}

// A deadline stored before a restart fires on time.
func TestStoredDeadlinesFireAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := timerConfig(t)
		a := mustOpen(t, New, cfg)
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		progress(t, a, key, "job", newProgress(60))
		jobAt := time.Now().Add(60 * time.Second)
		id := decide(t, a, key, "one", 90*time.Second)
		decisionAt := time.Now().Add(90 * time.Second)
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		advance(10 * time.Second)

		a = mustOpen(t, New, cfg)
		progressFails(t, a, "job", jobAt)
		decisionTimesOut(t, a, id, decisionAt)
	})
}

// A deadline that passed while the instance was stopped fires at once.
func TestOverdueDeadlinesFireAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := timerConfig(t)
		a := mustOpen(t, New, cfg)
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		progress(t, a, key, "job", newProgress(60))
		id := decide(t, a, key, "one", 60*time.Second)
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		advance(time.Hour)

		a = mustOpen(t, New, cfg)
		advance(time.Second)
		if got := decisionStatus(t, a, id); got != "timed_out" {
			t.Errorf("overdue Decision one second after start = %q", got)
		}
		if got := progressStatus(t, a, "job"); got != "failed" {
			t.Errorf("overdue Progress one second after start = %q", got)
		}
	})
}

// A deadline passed by a clock jump fires within 60s. For a sleeping
// timer a jump looks like a deadline that is suddenly in the past with nothing
// to announce it, so the stored time is moved back behind the app's back.
func TestDeadlinesPassedByAClockJumpFireWithinAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := mustOpen(t, New, timerConfig(t))
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		id := decide(t, a, key, "one", 24*time.Hour)
		progress(t, a, key, "job", newProgress(86400))
		advance(10 * time.Minute)
		past := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
		execDB(t, a, `UPDATE decisions SET deadline_at=?`, past)
		execDB(t, a, `UPDATE progress_ticks SET last_activity_at=?`, past)
		advance(time.Minute + 100*time.Millisecond)
		if got := decisionStatus(t, a, id); got != "timed_out" {
			t.Errorf("Decision a minute after the jump = %q", got)
		}
		if got := progressStatus(t, a, "job"); got != "failed" {
			t.Errorf("Progress a minute after the jump = %q", got)
		}
	})
}
