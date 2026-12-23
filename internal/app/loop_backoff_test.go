package app

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
)

// logTimes records when a log message is written, and can panic each time, which
// injects a panic into whichever loop step wrote it. The report of a recovered
// panic is left alone.
type logTimes struct {
	mu     sync.Mutex
	match  string
	panics bool
	times  []time.Time
}

func (l *logTimes) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Contains(string(b), l.match) && !strings.Contains(string(b), "recovered panic") {
		l.times = append(l.times, time.Now())
		if l.panics {
			panic("injected")
		}
	}
	return len(b), nil
}

func (l *logTimes) logger() *logging.Logger {
	return logging.New(logging.Config{Level: logging.LevelDebug, Format: logging.FormatJSON, Output: l})
}

func (l *logTimes) all() []time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]time.Time(nil), l.times...)
}

// growing checks that the first retries wait at least 1s, 2s and 4s.
func growing(t *testing.T, times []time.Time) {
	t.Helper()
	if len(times) < 4 {
		t.Fatalf("failures recorded = %d, want at least 4", len(times))
	}
	for i, least := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if gap := times[i+1].Sub(times[i]); gap < least || gap > least+2*time.Second {
			t.Errorf("wait %d = %v, want about %v", i+1, gap, least)
		}
	}
}

// A delivery that keeps panicking backs off further each
// time, although alerts go on being queued successfully in between.
func TestPanickingDeliveryBacksOffUnderTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		failures := &logTimes{match: `"push-deliver"`, panics: true}
		cfg := timerConfig(t)
		cfg.Logger = failures.logger()
		a := mustOpen(t, New, cfg)
		key := setUpPush(t, a)
		relay.setReply(rejectEvery)
		for range 60 {
			notifyOK(t, a, key, "queued")
			advance(200 * time.Millisecond)
		}
		growing(t, failures.all())
		// Once it stops failing, delivery resumes.
		failures.mu.Lock()
		failures.panics = false
		failures.mu.Unlock()
		relay.setReply(nil)
		before := len(relay.pushTimes())
		notifyOK(t, a, key, "recovered")
		advance(time.Minute + time.Second)
		if len(relay.pushTimes()) <= before {
			t.Error("nothing was delivered after the failures stopped")
		}
	})
}

// The scheduler waits longer after each failure in a row, up to a minute, even
// while events keep waking it, and recovers once the fault is gone.
func TestFailingTimeoutStepBacksOff(t *testing.T) {
	for name, panics := range map[string]bool{"error": false, "panic": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				failures := &logTimes{match: "decision watchdog failed", panics: panics}
				cfg := timerConfig(t)
				cfg.Logger = failures.logger()
				a := mustOpen(t, New, cfg)
				_, key := createTicker(t, a, loginWith(t, a, firstPassword))
				id := decide(t, a, key, "one", 5*time.Second)
				advance(time.Second)
				execDB(t, a, `ALTER TABLE decisions RENAME TO decisions_hidden`)
				// Each of these is an event that wakes the scheduler.
				progress(t, a, key, "busy", newProgress(3600))
				for i := range 60 {
					progress(t, a, key, "busy", map[string]any{"sequence": i + 2, "percentage": i})
					advance(200 * time.Millisecond)
				}
				growing(t, failures.all())

				advance(10 * time.Minute)
				times := failures.all()
				if len(times) > 25 {
					t.Fatalf("failures in ten minutes = %d, the wait does not grow to a minute", len(times))
				}
				for i := 1; i < len(times); i++ {
					if gap := times[i].Sub(times[i-1]); gap > 61*time.Second {
						t.Errorf("wait %d = %v, want at most a minute", i, gap)
					}
				}

				execDB(t, a, `ALTER TABLE decisions_hidden RENAME TO decisions`)
				advance(61 * time.Second)
				if got := decisionStatus(t, a, id); got != "timed_out" {
					t.Errorf("Decision a minute after the fault was removed = %q", got)
				}
			})
		})
	}
}
