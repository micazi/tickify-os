package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/data/sqlite"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

// warnings records every record at warning level or above.
func warnings() (*logTimes, *logging.Logger) {
	l := &logTimes{}
	return l, logging.New(logging.Config{Level: logging.LevelWarn, Format: logging.FormatJSON, Output: l})
}

// countLooks counts the scheduler's looks for a next deadline. Call it before
// the app is opened.
func countLooks(t *testing.T) *atomic.Int64 {
	t.Helper()
	var looks atomic.Int64
	previous := afterNextDeadlineQuery
	afterNextDeadlineQuery = func() { looks.Add(1) }
	t.Cleanup(func() { afterNextDeadlineQuery = previous })
	return &looks
}

// One stored deadline that cannot be read is reported and passed over: the
// others still fire on time, without spinning or filling the log.
func TestUnreadableDeadlineDoesNotStopTheOthers(t *testing.T) {
	kinds := map[string]struct {
		corrupt string
		// add creates a Tick due after in, and returns a check that it fires.
		add func(t *testing.T, a *App, key, name string, in time.Duration) (id string, fires func())
	}{
		"Decision": {
			// Sorts before every real deadline, so that it is read first.
			corrupt: `UPDATE decisions SET deadline_at='0000' WHERE tick_id=?`,
			add: func(t *testing.T, a *App, key, name string, in time.Duration) (string, func()) {
				id := decide(t, a, key, name, in)
				deadline := time.Now().Add(in)
				return id, func() { decisionTimesOut(t, a, id, deadline) }
			},
		},
		"Progress": {
			corrupt: `UPDATE progress_ticks SET last_activity_at='not a time' WHERE tick_id=?`,
			add: func(t *testing.T, a *App, key, name string, in time.Duration) (string, func()) {
				id := progress(t, a, key, name, newProgress(int(in/time.Second)))
				deadline := time.Now().Add(in)
				return id, func() { progressFails(t, a, name, deadline) }
			},
		},
	}
	for name, kind := range kinds {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records, logger := warnings()
				cfg := timerConfig(t)
				cfg.Logger = logger
				a := mustOpen(t, New, cfg)
				_, key := createTicker(t, a, loginWith(t, a, firstPassword))
				bad, _ := kind.add(t, a, key, "bad", time.Hour)
				_, pending := kind.add(t, a, key, "pending", 90*time.Second)
				advance(time.Second)
				execDB(t, a, kind.corrupt, bad)
				start := time.Now()
				pending()
				_, later := kind.add(t, a, key, "later", 30*time.Second)
				later()

				// Commits that wake the scheduler must not repeat the report.
				progress(t, a, key, "busy", newProgress(0))
				for i := range 150 {
					progress(t, a, key, "busy", map[string]any{"sequence": i + 2, "percentage": i % 100})
					advance(2 * time.Second)
				}
				a.store.DB().SetConnMaxIdleTime(testIdle)
				advance(time.Minute)
				held := 0
				for range 600 {
					advance(time.Second)
					held += a.store.DB().Stats().OpenConnections
				}
				if held > 300 {
					t.Errorf("an idle instance held a connection in %d of 600 seconds, as if spinning", held)
				}
				n, most := len(records.all()), int(time.Since(start)/time.Minute)+1
				if n < 1 || n > most {
					t.Errorf("warnings in %v = %d, want 1 to %d, at most one a minute", time.Since(start), n, most)
				}
			})
		})
	}
}

// Failing one Progress does not load the others that are still running: one of
// them cannot be loaded here, though its deadline can be read.
func TestExpiringProgressLoadsOnlyWhatIsDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records, logger := warnings()
		cfg := timerConfig(t)
		cfg.Logger = logger
		a := mustOpen(t, New, cfg)
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		running := progress(t, a, key, "running", newProgress(3600))
		execDB(t, a, `UPDATE ticks SET topics_json='not a list' WHERE id=?`, running)
		progress(t, a, key, "due", newProgress(30))
		progressFails(t, a, "due", time.Now().Add(30*time.Second))
		if n := len(records.all()); n != 0 {
			t.Errorf("warnings = %d, want none: the running Progress was not due", n)
		}
	})
}

// A burst of updates costs a few looks for the next deadline, not one each, and
// a deadline created during it still fires within a second.
func TestBurstOfUpdatesDoesNotLookEveryTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		looks := countLooks(t)
		a := mustOpen(t, New, timerConfig(t))
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		progress(t, a, key, "busy", newProgress(3600))
		advance(time.Minute)
		sequence := 1
		update := func() {
			sequence++
			progress(t, a, key, "busy", map[string]any{"sequence": sequence, "percentage": sequence % 100})
			advance(25 * time.Millisecond)
		}
		before, start := looks.Load(), time.Now()
		for range 80 {
			update()
		}
		id := decide(t, a, key, "during", 500*time.Millisecond)
		due := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(due.Add(time.Second)) {
			update()
		}
		if got := decisionStatus(t, a, id); got != "timed_out" {
			t.Errorf("Decision created during the burst, a second after its deadline = %q", got)
		}
		for time.Since(start) < 5*time.Second {
			update()
		}
		// Two steps, each at most every 250ms, and a few more around the expiry.
		most := 2*int64(time.Since(start)/(250*time.Millisecond)+1) + 6
		if got := looks.Load() - before; got > most {
			t.Errorf("looks during %v of updates = %d, want at most %d", time.Since(start), got, most)
		}
		// The last commit of a burst is not lost to the pause between looks.
		progress(t, a, key, "last", newProgress(5))
		progressFails(t, a, "last", time.Now().Add(5*time.Second))
	})
}

// A step that is slow does not push back a Decision deadline that falls after it
// has finished. One look for a next deadline is made slow: the first after a
// commit in one run and the second in the other, so that whichever order the
// steps run in, one run slows a step that follows the Decision one.
func TestSlowStepDoesNotDelayADecision(t *testing.T) {
	for name, slow := range map[string]int64{"first look": 1, "second look": 2} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var countdown atomic.Int64
				previous := afterNextDeadlineQuery
				afterNextDeadlineQuery = func() {
					if countdown.Add(-1) == 0 {
						time.Sleep(15 * time.Second)
					}
				}
				t.Cleanup(func() { afterNextDeadlineQuery = previous })

				a := mustOpen(t, New, timerConfig(t))
				_, key := createTicker(t, a, loginWith(t, a, firstPassword))
				id := decide(t, a, key, "one", 30*time.Second)
				deadline := time.Now().Add(30 * time.Second)
				advance(5 * time.Second)
				countdown.Store(slow)
				progress(t, a, key, "job", newProgress(3600))
				synctest.Wait()
				if countdown.Load() > 0 {
					t.Fatal("the slow look did not happen")
				}
				decisionTimesOut(t, a, id, deadline)
			})
		})
	}
}

// A deadline that is still due straight after expiring, here because the write
// is silently dropped, is tried again at most once a second.
func TestDeadlineThatStaysDueIsRetriedOnceASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			faulty atomic.Pointer[App]
			looks  atomic.Int64
			spun   atomic.Bool
			at     time.Time
			same   int
		)
		previous := afterNextDeadlineQuery
		// Looks that happen without time passing would never let this test go on,
		// so end the fault when that is seen.
		afterNextDeadlineQuery = func() {
			a := faulty.Load()
			if a == nil || spun.Load() {
				return
			}
			looks.Add(1)
			if now := time.Now(); !now.Equal(at) {
				at, same = now, 0
			}
			if same++; same > 20 {
				spun.Store(true)
				if _, err := a.store.DB().Exec(`DROP TRIGGER keep_due`); err != nil {
					t.Error(err)
				}
			}
		}
		t.Cleanup(func() { afterNextDeadlineQuery = previous })

		a := mustOpen(t, New, timerConfig(t))
		_, key := createTicker(t, a, loginWith(t, a, firstPassword))
		id := decide(t, a, key, "stuck", 5*time.Second)
		execDB(t, a, `CREATE TRIGGER keep_due BEFORE UPDATE ON decisions BEGIN SELECT RAISE(IGNORE); END`)
		synctest.Wait()
		faulty.Store(a)
		advance(10 * time.Second)
		looks.Store(0)
		advance(10 * time.Second)
		n := looks.Load()
		if spun.Load() {
			t.Fatal("the scheduler spun on a deadline that stayed due")
		}
		if got := decisionStatus(t, a, id); got != "awaiting_decision" {
			t.Fatalf("Decision = %q, the fault did not hold", got)
		}
		// A try takes at most a look before and after expiring, and one by the
		// other step.
		if n < 1 || n > 35 {
			t.Errorf("looks in 10s = %d, want one try a second", n)
		}
	})
}

// An alert that can never be built is reported and dropped; the next one is not
// held back.
func TestAlertTooLargeToBuildDoesNotDelayTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		records, logger := warnings()
		cfg := timerConfig(t)
		cfg.Logger = logger
		a, key := pushInstance(t, cfg)
		// Characters that take six bytes each once encoded.
		wide := strings.Repeat("<", 200)
		w := mustStatus(t, request(t, a, http.MethodPost, "/api/v1/tickers", map[string]string{"name": wide}, loginWith(t, a, firstPassword), ""), http.StatusCreated)
		wideKey := decode[struct {
			Key string `json:"key"`
		}](t, w).Key
		reported := len(records.all())
		for range 5 {
			notifyOK(t, a, wideKey, wide)
		}
		synctest.Wait()
		wantPushes(t, relay, 0, "for alerts too large to build")
		if len(records.all()) == reported {
			t.Error("the alerts that were dropped were not reported")
		}
		notifyOK(t, a, key, "next")
		advance(time.Second)
		wantPushes(t, relay, 1, "a second after the next alert")
	})
}

// While the outbox cannot be written, alerts wait; all of them go out once it
// can.
func TestAlertsSurviveAnOutboxThatCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, key := pushInstance(t, timerConfig(t))
		execDB(t, a, `CREATE TRIGGER outbox_down BEFORE INSERT ON push_outbox BEGIN SELECT RAISE(ABORT, 'down'); END`)
		for i := range 5 {
			notifyOK(t, a, key, fmt.Sprintf("held-%d", i))
		}
		advance(10 * time.Second)
		execDB(t, a, `DROP TRIGGER outbox_down`)
		advance(2 * time.Minute)
		wantPushes(t, relay, 5, "after the outbox could be written again")
	})
}

// An alert the outbox could not take is written when the app stops, with those
// behind it, and sent after the restart.
func TestHeldAlertIsKeptAcrossARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		cfg := timerConfig(t)
		a, key := pushInstance(t, cfg)
		execDB(t, a, `CREATE TRIGGER outbox_down BEFORE INSERT ON push_outbox BEGIN SELECT RAISE(ABORT, 'down'); END`)
		notifyOK(t, a, key, "held")
		notifyOK(t, a, key, "behind it")
		synctest.Wait()
		// No time passes from here to the stop, so only the stop can write them.
		execDB(t, a, `DROP TRIGGER outbox_down`)
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		wantPushes(t, relay, 0, "before the restart")

		mustOpen(t, New, cfg)
		advance(time.Second)
		wantPushes(t, relay, 2, "a second after the restart")
	})
}

// Alerts that stay due after a rejected key are still at least a second apart.
func TestSendsFromTheOutboxAreASecondApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, _ := pushInstance(t, timerConfig(t))
		relay.setReply(rejectEvery)
		for i := range 4 {
			insertDue(t, a, fmt.Sprintf("due-%d", i), time.Now())
		}
		// Saving the key wakes the worker once.
		mustStatus(t, request(t, a, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, loginWith(t, a, firstPassword), ""), http.StatusOK)
		advance(time.Minute)
		times := relay.pushTimes()
		if len(times) == 0 {
			t.Fatal("nothing was sent")
		}
		for i := 1; i < len(times); i++ {
			if gap := times[i].Sub(times[i-1]); gap < time.Second {
				t.Errorf("sends %d and %d are %v apart, want at least 1s", i, i+1, gap)
			}
		}
	})
}

// A rejected key does not hold back the alerts sent with the key that replaces
// it.
func TestRejectedKeyDoesNotDelayTheNextSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		relay := useMemRelay(t)
		a, key := pushInstance(t, timerConfig(t))
		relay.setReply(rejectEvery)
		// Close enough together that alerts are queued during any wait.
		for i := range 20 {
			notifyOK(t, a, key, fmt.Sprintf("rejected-%d", i))
			advance(200 * time.Millisecond)
		}
		relay.setReply(nil)
		mustStatus(t, request(t, a, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, loginWith(t, a, firstPassword), ""), http.StatusOK)
		before := len(relay.pushTimes())
		notifyOK(t, a, key, "new key")
		advance(100 * time.Millisecond)
		if len(relay.pushTimes()) <= before {
			t.Error("nothing was sent just after an alert under the new key")
		}
	})
}

// A failing look for the next delivery is retried with growing waits, which new
// alerts do not cut short, and succeeds once the fault is gone.
func TestFailingDeliveryScheduleBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useMemRelay(t)
		records, logger := warnings()
		cfg := timerConfig(t)
		cfg.Logger = logger
		a, key := pushInstance(t, cfg)
		// Never due, never expired, and not a time that can be read.
		insertDue(t, a, "unreadable", time.Now())
		execDB(t, a, `UPDATE push_outbox SET next_attempt_at='soon', created_at=?`, time.Now().Add(time.Hour).Unix())
		failures := func() []time.Time { return records.all() }
		notifyOK(t, a, key, "wake")
		advance(10 * time.Second)
		growing(t, failures())

		before := len(failures())
		for range 25 {
			notifyOK(t, a, key, "traffic")
			advance(200 * time.Millisecond)
		}
		if n := len(failures()) - before; n > 1 {
			t.Errorf("failures during 5s of alerts = %d, want the wait to go on", n)
		}
		execDB(t, a, `DELETE FROM push_outbox WHERE tick_id='unreadable'`)
		advance(2 * time.Minute)
		before = len(failures())
		advance(5 * time.Minute)
		if n := len(failures()) - before; n != 0 {
			t.Errorf("failures after the fault was removed = %d", n)
		}
	})
}

// sentGateway is a push gateway that counts sends.
type sentGateway struct{ sends atomic.Int64 }

func (g *sentGateway) Ping(context.Context, ports.RelayConfig) (entities.RelayPingResult, error) {
	return entities.RelayPingResult{Platforms: []string{"android"}}, nil
}

func (g *sentGateway) Push(_ context.Context, _ ports.RelayConfig, req entities.RelayPushRequest) (entities.RelayPushResult, error) {
	g.sends.Add(1)
	result := entities.RelayPushResult{Targets: make([]entities.RelayTargetResult, len(req.Targets))}
	for i := range result.Targets {
		result.Targets[i].Status = entities.RelayTargetSent
	}
	return result, nil
}

// afterRead runs a hook after a read transaction has ended and before its
// caller carries on.
type afterRead struct {
	ports.TransactionRunner
	hook func()
}

func (r *afterRead) Read(ctx context.Context, fn func(ports.ReadTx) error) error {
	err := r.TransactionRunner.Read(ctx, fn)
	r.hook()
	return err
}

// An alert queued between the push worker's look at the outbox and its going to
// sleep is sent at once.
func TestAlertQueuedWhileTheWorkerSchedulesIsNotMissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useMemRelay(t)
		cfg := timerConfig(t)
		a := mustOpen(t, New, cfg)
		setUpPush(t, a)
		device := queryString(t, a, `SELECT id FROM connected_devices`)
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		store, err := sqlite.Open(cfg.DataDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })

		gateway := &sentGateway{}
		runner := &afterRead{TransactionRunner: store}
		bundle := usecases.New(runner, usecases.WithPushGateway(gateway), usecases.WithSecretKey(instanceSecret))
		queue := func() {
			if err := bundle.Push.SendTestPush(context.Background(), device); err != nil {
				t.Error(err)
			}
		}
		var queued atomic.Bool
		runner.hook = func() {
			// The first read after the first send is the look for the next one.
			if gateway.sends.Load() == 1 && queued.CompareAndSwap(false, true) {
				queue()
			}
		}
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			bundle.Push.Run(ctx, context.Background(), neverRefresh)
		}()
		t.Cleanup(func() { stop(); <-done })
		synctest.Wait()

		queue()
		advance(time.Minute)
		if n := gateway.sends.Load(); n != 2 {
			t.Errorf("sends = %d, want 2: the alert queued during the look was missed", n)
		}
	})
}
