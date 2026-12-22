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

// PanicDelay is how long a loop waits after its n-th panic in a row.
func PanicDelay(n int) time.Duration {
	return min(time.Second<<min(n-1, 6), maxPanicDelay)
}
