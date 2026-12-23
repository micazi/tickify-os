package app

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/data/sqlite"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

const (
	// maxSleep bounds a wait for a deadline, so that one passed by a clock jump
	// still fires.
	maxSleep = time.Minute
	// lookPace is the least time between two looks by a step, so that a stream of
	// changes does not keep the database busy reading deadlines.
	lookPace = 250 * time.Millisecond
	// recheckAfter is how soon a step looks again after expiring, so that a Tick
	// that stayed due is retried without spinning.
	recheckAfter = time.Second
	// unreadableEvery is how often a stored deadline that cannot be read is reported.
	unreadableEvery = time.Minute
)

// idle is the wait of a step with no deadline pending.
const idle = time.Duration(math.MaxInt64)

// afterNextDeadlineQuery lets tests commit between a look for the next deadline
// and the sleep that follows it.
var afterNextDeadlineQuery = func() {}

// deadlineStep expires one kind of Tick.
type deadlineStep struct {
	failure string
	look    func(context.Context, time.Time) (sqlite.Deadlines, error)
	expire  func(context.Context, []string) error
	backoff usecases.Backoff
	// at is when the step next has to look; zero when only a change can give it
	// something to do.
	at       time.Time
	looked   time.Time
	reported time.Time
}

// wait is how long until the step may look; idle when it has no reason to.
func (s *deadlineStep) wait() time.Duration {
	if s.at.IsZero() {
		return idle
	}
	return max(time.Until(s.at), time.Until(s.looked.Add(lookPace)), s.backoff.Wait(), 0)
}

// runScheduler expires Decisions and Progress as their deadlines pass. With none
// pending it sleeps until a change is committed.
func (a *App) runScheduler(ctx context.Context) {
	defer close(a.watchdogDone)
	steps := []*deadlineStep{
		{
			failure: "decision watchdog failed",
			look:    a.store.DecisionDeadlines,
			expire: func(ctx context.Context, _ []string) error {
				return a.useCases.Decisions.ExpirePending(ctx)
			},
		},
		{
			failure: "progress watchdog failed",
			look:    a.store.ProgressDeadlines,
			expire: func(ctx context.Context, due []string) error {
				expired, err := a.useCases.Progress.Expire(ctx, due)
				if len(expired) > 0 {
					a.logger.Debug(logging.CategoryWatchdog, "expired stale progress ticks", slog.Int("count", len(expired)))
				}
				return err
			},
		},
	}
	changed := func() {
		for _, step := range steps {
			step.at = time.Now()
		}
	}
	changed()
	for {
		for _, step := range steps {
			if step.wait() == 0 {
				a.runStep(ctx, step)
			}
		}
		// Only now, so that the time one step took is not added to another's wait.
		wait := idle
		for _, step := range steps {
			wait = min(wait, step.wait())
		}
		var timeout <-chan time.Time
		if wait < idle {
			timeout = time.After(wait)
		}
		// The signal is buffered and received before the next look, so a change
		// committed during a look is picked up by the one after.
		select {
		case <-ctx.Done():
			return
		case <-a.useCases.DeadlinesChanged:
			changed()
		case <-timeout:
		}
	}
}

// runStep looks at the deadlines, expires what is due and sets when to look next.
func (a *App) runStep(ctx context.Context, step *deadlineStep) {
	var failed error
	panicked := usecases.Recover(func() {
		failed = a.expireDue(ctx, step)
		if failed != nil && ctx.Err() == nil {
			a.logger.Error(logging.CategoryWatchdog, step.failure, slog.Any("error", failed))
		}
	})
	if panicked != nil {
		_ = usecases.Recover(func() {
			a.logger.Error(logging.CategoryWatchdog, "watchdog panicked", slog.Any("error", panicked))
		})
	}
	step.backoff.Record(panicked != nil || failed != nil)
	if panicked != nil || failed != nil {
		// Again as soon as the backoff allows.
		step.at = time.Now()
	}
}

func (a *App) expireDue(ctx context.Context, step *deadlineStep) error {
	step.looked = time.Now()
	found, err := step.look(ctx, step.looked)
	if err != nil {
		return err
	}
	afterNextDeadlineQuery()
	if found.Unreadable != nil && time.Since(step.reported) >= unreadableEvery {
		step.reported = time.Now()
		a.logger.Error(logging.CategoryWatchdog, step.failure, slog.Any("error", found.Unreadable))
	}
	step.at = time.Time{}
	if !found.Next.IsZero() {
		step.at = time.Now().Add(min(time.Until(found.Next), maxSleep))
	}
	if len(found.Due) == 0 {
		return nil
	}
	if recheck := time.Now().Add(recheckAfter); step.at.IsZero() || recheck.Before(step.at) {
		step.at = recheck
	}
	return step.expire(ctx, found.Due)
}
