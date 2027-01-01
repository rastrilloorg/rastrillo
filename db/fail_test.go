package db

import (
	"errors"
	"sync"
	"testing"
)

// Two parts of an app's work may fail at the same time. Without the lock
// this fails under -race, with which the gate runs it.
func TestATransactionMayFailTwice(t *testing.T) {
	one, other := errors.New("one"), errors.New("other")
	failing := &begun{}
	var both sync.WaitGroup
	both.Go(func() { failing.Fail(one) })
	both.Go(func() { failing.Fail(other) })
	both.Go(func() { _ = failing.failure() })
	both.Wait()
	failing.Fail(errors.New("later"))
	if why := failing.failure(); why != one && why != other {
		t.Errorf("it failed for %v, want one of the first two", why)
	}
}
