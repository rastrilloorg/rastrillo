package walopen

import (
	"testing"
	"time"
)

// Patience and Pause are how long Ping goes on, and waits in between.
const (
	Patience = patience
	Pause    = pause
)

// Retry is Ping with the attempt replaced.
var Retry = retry

// BeforeEachRetry runs do after an attempt that found the database locked,
// where Ping sleeps.
func BeforeEachRetry(t *testing.T, do func()) {
	real := sleep
	sleep = func(time.Duration) { do() }
	t.Cleanup(func() { sleep = real })
}
