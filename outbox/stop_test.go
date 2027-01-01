package outbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
)

// Work that fails for its own reasons as the group stops says so.
func TestOnlyWhatStoppingEndsIsLeftOut(t *testing.T) {
	ctx := context.Background()
	work, cancel := context.WithCancel(ctx)
	during := fmt.Errorf("outbox: claim: %w", context.Canceled)
	if endedByStop(ctx, work, during) {
		t.Error("the group had not stopped")
	}
	cancel()
	for _, each := range []struct {
		err  error
		want bool
	}{
		{during, true},
		{fmt.Errorf("outbox: claim: %w", sql.ErrTxDone), true},
		{errors.New("outbox: claim: the disk is full"), false},
		{errors.Join(context.Canceled, unsettled{during}), false},
		{errors.Join(during, errors.New("the disk is full")), false},
		{fmt.Errorf("%w, after %w", during, errors.New("full")), false},
		{errors.Join(during, sql.ErrTxDone), true},
	} {
		if got := endedByStop(ctx, work, each.err); got != each.want {
			t.Errorf("%v: left out %v, want %v", each.err, got, each.want)
		}
	}
	if endedByStop(work, work, during) {
		t.Error("the caller ended it, and is to be told")
	}
}
