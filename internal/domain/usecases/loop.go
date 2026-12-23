package usecases

import (
	"fmt"
	"runtime/debug"
	"time"
)

const maxPanicDelay = time.Minute

// Recover runs one step of a background loop and returns a panic as an error, so
// that one failure does not end the process.
func Recover(step func()) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("recovered panic: %v\n%s", p, debug.Stack())
		}
	}()
	step()
	return nil
}

// PanicDelay is how long a loop step waits after its n-th failure in a row.
func PanicDelay(n int) time.Duration {
	return min(time.Second<<min(n-1, 6), maxPanicDelay)
}

// Backoff holds back one step of a background loop after it fails, so that one
// failing step does not delay the others. The loop waits it out in its select.
type Backoff struct {
	failures int
	until    time.Time
}

// Record notes how the step's latest run went.
func (b *Backoff) Record(failed bool) {
	if !failed {
		*b = Backoff{}
		return
	}
	b.failures++
	b.until = time.Now().Add(PanicDelay(b.failures))
}

// Wait is how long until the step may run again; zero means now.
func (b *Backoff) Wait() time.Duration {
	return max(time.Until(b.until), 0)
}
