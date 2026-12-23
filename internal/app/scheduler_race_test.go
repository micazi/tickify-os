package app

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// A deadline committed between the scheduler's look for the next one and
// its going to sleep is not missed. The commit is made from that very gap,
// through afterNextDeadlineQuery, which the scheduler calls after each such
// look, with no transaction open.
func TestDeadlineCommittedWhileSchedulingIsNotMissed(t *testing.T) {
	cases := map[string]bool{"nothing else pending": false, "a later deadline pending": true}
	for name, laterPending := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var (
					inGap atomic.Pointer[func()]
					early string
				)
				previous := afterNextDeadlineQuery
				afterNextDeadlineQuery = func() {
					if commit := inGap.Swap(nil); commit != nil {
						(*commit)()
					}
				}
				// Runs after the app is closed, when nothing reads it any more.
				t.Cleanup(func() { afterNextDeadlineQuery = previous })

				a := mustOpen(t, New, timerConfig(t))
				_, key := createTicker(t, a, loginWith(t, a, firstPassword))
				create := func(id string, seconds int64) string {
					tick, _, err := a.useCases.Decisions.Create(context.Background(), key, entities.DecisionInput{
						RequestID: id, Title: id, TimeoutSeconds: &seconds,
						Options: []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
					}, true)
					if err != nil {
						t.Error(err)
					}
					return tick.ID
				}
				if laterPending {
					create("pending", 86400)
				}
				advance(10 * time.Minute)

				commit := func() { early = create("early", 2) }
				inGap.Store(&commit)
				// Makes the scheduler look again.
				create("wake", 86400)
				advance(time.Second)
				if inGap.Load() != nil {
					t.Fatal("the scheduler did not look for the next deadline after a commit")
				}
				decisionTimesOut(t, a, early, time.Now().Add(time.Second))
			})
		})
	}
}
