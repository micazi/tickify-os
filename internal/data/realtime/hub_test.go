package realtime_test

import (
	"testing"

	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

func TestHubPublishesPrunesAndClosesCleanly(t *testing.T) {
	hub := realtime.NewHub()

	chA, unsubA := hub.Subscribe()
	chB, unsubB := hub.Subscribe()

	if count := hub.SubscriberCount(); count != 2 {
		t.Fatalf("unexpected subscriber count: %d", count)
	}

	hub.Publish(entities.Tick{ID: "tick-1"})
	for _, ch := range []<-chan realtime.Event{chA, chB} {
		select {
		case ev := <-ch:
			if ev.Tick.ID != "tick-1" || ev.Refresh {
				t.Fatalf("unexpected event: %+v", ev)
			}
		default:
			t.Fatal("missing published event")
		}
	}

	unsubA()
	if count := hub.SubscriberCount(); count != 1 {
		t.Fatalf("subscriber should be pruned after unsubscribe: %d", count)
	}

	// Overflow subscriber buffer (16) -> Refresh signal.
	for i := range 20 {
		hub.Publish(entities.Tick{ID: "t", EventSequence: int64(i)})
	}
	ev := <-chB
	if !ev.Refresh {
		t.Fatalf("expected Refresh after overflow, got %+v", ev)
	}

	hub.Close()
	select {
	case <-hub.Done():
	default:
		t.Fatal("expected Done channel to close")
	}
	for {
		if _, ok := <-chB; !ok {
			break
		}
	}
	unsubB()
}

func TestHubDecisionWaiterNotifiesMatchingDecision(t *testing.T) {
	hub := realtime.NewHub()
	waiter := hub.DecisionWaiter()

	ch1, unsub1 := waiter.Subscribe("dec-1")
	defer unsub1()
	ch2, unsub2 := waiter.Subscribe("dec-2")
	defer unsub2()

	waiter.Notify("dec-1")
	select {
	case <-ch1:
	default:
		t.Fatal("expected dec-1 wakeup")
	}
	select {
	case <-ch2:
		t.Fatal("dec-2 should not wake up")
	default:
	}
}

func TestHubSubscribeFilteredNoOverflowFromUnmatchedTicks(t *testing.T) {
	hub := realtime.NewHub()
	defer hub.Close()

	ch, unsub := hub.SubscribeFiltered([]string{"CAFÉ"})
	defer unsub()

	// Publish > 16 unmatched ticks; filtered subscriber buffer must not overflow.
	for i := range 25 {
		hub.Publish(entities.Tick{ID: "other", EventSequence: int64(i + 1), Topics: []string{"ops"}})
	}
	hub.Publish(entities.Tick{ID: "legacy-spaces", EventSequence: 26, Topics: []string{" Café "}})
	hub.Publish(entities.Tick{ID: "match", EventSequence: 27, Topics: []string{"café"}})

	select {
	case ev := <-ch:
		if ev.Refresh || ev.Tick.ID != "match" {
			t.Fatalf("expected matching tick without overflow refresh, got %+v", ev)
		}
	default:
		t.Fatal("missing matching filtered tick")
	}
}
