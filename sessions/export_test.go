package sessions

import (
	"testing"
	"time"
)

// LookWithin sets how long the second look may take, for one test.
func LookWithin(t testing.TB, bound time.Duration) {
	was := lookWithin
	lookWithin = bound
	t.Cleanup(func() { lookWithin = was })
}
