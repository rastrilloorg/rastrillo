package wholetx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
)

func TestStoppedIsOnlyOfTheContext(t *testing.T) {
	live, cancelled := context.Background(), context.Background()
	cancelled, cancel := context.WithCancel(cancelled)
	cancel()
	late, cancel := context.WithTimeout(live, 0)
	defer cancel()
	for name, test := range map[string]struct {
		ctx       context.Context
		err, want error
	}{
		"cancelled":    {cancelled, context.Canceled, context.Canceled},
		"already over": {cancelled, sql.ErrTxDone, context.Canceled},
		"wrapped": {cancelled, fmt.Errorf("a: %w", context.Canceled),
			context.Canceled},
		"too late":         {late, sql.ErrTxDone, context.DeadlineExceeded},
		"the database too": {cancelled, errors.New("no savepoint"), nil},
		"both": {cancelled, errors.Join(sql.ErrTxDone,
			errors.New("no savepoint")), nil},
		"the two of the context": {cancelled, errors.Join(sql.ErrTxDone,
			context.Canceled), context.Canceled},
		"only over":    {live, sql.ErrTxDone, nil},
		"nothing":      {live, nil, nil},
		"done by then": {cancelled, nil, nil},
	} {
		if got := stopped(test.ctx, test.err); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}
