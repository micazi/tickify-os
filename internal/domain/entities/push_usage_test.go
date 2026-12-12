package entities

import (
	"testing"
	"time"
)

func TestRelayCheckUsageAtRollsOverAfterReset(t *testing.T) {
	reset := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	c := RelayCheck{UsedInMonth: 42, ResetsAt: reset}
	if used, at := c.UsageAt(reset - 1); used != 42 || at != reset {
		t.Fatalf("before reset: used=%d at=%d", used, at)
	}
	used, at := c.UsageAt(time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC).Unix())
	if want := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC).Unix(); used != 0 || at != want {
		t.Fatalf("after reset: used=%d at=%d want %d", used, at, want)
	}
	if used, at := (RelayCheck{UsedInMonth: 7}).UsageAt(reset); used != 7 || at != 0 {
		t.Fatalf("unknown reset: used=%d at=%d", used, at)
	}
}
