package usecases

import (
	"testing"
	"time"
)

// Repeated panics in a background loop wait longer each time, up to a minute.
func TestPanicDelayGrowsAndIsCapped(t *testing.T) {
	previous := time.Duration(0)
	for n := 1; n <= 100; n++ {
		delay := PanicDelay(n)
		if delay <= 0 || delay < previous || delay > time.Minute {
			t.Fatalf("PanicDelay(%d)=%v after %v", n, delay, previous)
		}
		if n <= 3 && delay <= previous {
			t.Fatalf("PanicDelay(%d)=%v does not grow past %v", n, delay, previous)
		}
		previous = delay
	}
}
