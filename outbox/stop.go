package outbox

import (
	"context"
	"errors"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// untilStopped is ctx for work on a server's database, which ends when the
// group stops too: a server may be silent, or somebody have a row, and the
// group waits for its work. SQLite's work ends by itself.
func (box *Box) untilStopped(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	if box.on == dialect.SQLite || box.group == nil {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	forget := context.AfterFunc(
		running{context.Background(), box.group.Done()}, cancel)
	return ctx, func() {
		forget()
		cancel()
	}
}

// endedByStop is whether err is only that the group stopped, which ends work
// but not ctx. Anything else that went wrong just then is still to be told.
func endedByStop(ctx, work context.Context, err error) bool {
	return ctx.Err() == nil && work.Err() != nil && onlyCancelled(err)
}

// onlyCancelled is whether err is only of work that was cancelled. A claim
// that is not settled is more than that.
func onlyCancelled(err error) bool {
	return !errors.As(err, new(unsettled)) && wholetx.OnlyCancelled(err)
}

// untold is whether err is to be logged, when work was all there was to end
// it. On SQLite nothing is once work has ended.
func (box *Box) untold(work context.Context, err error) bool {
	return err != nil && (work.Err() == nil ||
		box.on != dialect.SQLite && !onlyCancelled(err))
}

// running is a context that lasts until its group stops.
type running struct {
	context.Context
	stopped <-chan struct{}
}

func (group running) Done() <-chan struct{} { return group.stopped }

func (group running) Err() error {
	select {
	case <-group.stopped:
		return context.Canceled
	default:
		return nil
	}
}

// outlive is ctx for what is done although ctx has ended, or the group has
// stopped: for wholetx.Patience since then, and never for longer than a
// claim's margin. A commit that has begun by the end of that has Patience of
// its own, and so has making a MySQL connection fit for others.
func (box *Box) outlive(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	if box.on == dialect.SQLite {
		return context.WithoutCancel(ctx), func() {}
	}
	work, stop := box.untilStopped(ctx)
	longer, end := wholetx.Outlive(work)
	limited, cancel := context.WithTimeout(longer, leaseMargin)
	return limited, func() {
		cancel()
		end()
		stop()
	}
}
