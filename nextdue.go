package rastrillo

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/carlos"
)

// EarliestDue combines the next due times of several sources into one
// NextDue: the earliest non-zero time any of them returns, or zero when
// none has anything due.
//
//	opts.NextDue = rastrillo.EarliestDue(box.NextDue, reminders.Next)
//	opts.NextDueChanged = box.Changed()
func EarliestDue(dues ...func() time.Time) func() time.Time {
	return func() time.Time {
		var earliest time.Time
		for _, due := range dues {
			next := due()
			if next.IsZero() {
				continue
			}
			if earliest.IsZero() || next.Before(earliest) {
				earliest = next
			}
		}
		return earliest
	}
}

// pushNextDue is a variable so tests can push without a control socket.
var pushNextDue = carlos.PushNextDue

// finalPushTimeout bounds the push at shutdown, which closing the
// database waits behind.
const finalPushTimeout = 2 * time.Second

// errChangedWithoutNextDue refuses a signal with no answer to push.
var errChangedWithoutNextDue = errors.New(
	"a NextDueChanged without a NextDue has nothing to push")

// nextDuePusher keeps the platform's copy of Options.NextDue's answer
// current. One goroutine runs it, so one push is in flight at most, and
// it reads NextDue when it pushes, so the latest value is the one sent.
type nextDuePusher struct {
	nextDue func() time.Time
	logger  *slog.Logger
	last    time.Time
	pushed  bool
	// unsupported is set when the platform has no push verb.
	unsupported bool
}

// startNextDuePush starts the pusher when Serve runs on CARLOS with
// Options.NextDueChanged set. stop ends it, cancelling a push in
// flight, and waits for it. final stops it too, then pushes once more:
// call it after Background stops, so the answer includes what the last
// sends settled, and before the database closes, because NextDue may
// read it.
func startNextDuePush(
	opts Options, logger *slog.Logger,
) (stop, final func()) {
	if !carlos.Running() || opts.NextDueChanged == nil {
		return func() {}, func() {}
	}
	group, owned := opts.Background, false
	if group == nil {
		group, owned = new(background.Group), true
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	pusher := &nextDuePusher{nextDue: opts.NextDue, logger: logger}
	started := group.Go(func() {
		defer close(finished)
		pusher.run(ctx, opts.NextDueChanged, group.Done())
	})
	if !started {
		close(finished)
	}
	stop = sync.OnceFunc(func() {
		cancel()
		<-finished
		if owned {
			group.Stop()
		}
	})
	final = sync.OnceFunc(func() {
		stop()
		if started && !pusher.unsupported {
			pusher.pushFinal()
		}
	})
	return stop, final
}

// run pushes once at start and then on each signal, until ctx is
// cancelled or the group stops. A platform without the push verb ends
// it at once, for good. A closed changed would be always ready, so it
// is dropped rather than spun on.
func (pusher *nextDuePusher) run(
	ctx context.Context, changed, done <-chan struct{},
) {
	if !pusher.push(ctx) {
		return
	}
	for {
		select {
		case _, open := <-changed:
			if !open {
				changed = nil
			} else if !pusher.push(ctx) {
				return
			}
		case <-ctx.Done():
			return
		case <-done:
			return
		}
	}
}

func (pusher *nextDuePusher) pushFinal() {
	ctx, cancel := context.WithTimeout(
		context.Background(), finalPushTimeout)
	defer cancel()
	pusher.push(ctx)
}

// push sends NextDue's answer unless the platform already has it. It
// reports false when the platform has no push verb. A failed push is
// tried again on the next signal, because last still differs.
func (pusher *nextDuePusher) push(ctx context.Context) bool {
	next := pusher.nextDue()
	if pusher.pushed && next.Equal(pusher.last) {
		return true
	}
	err := pushNextDue(ctx, next)
	switch {
	case err == nil:
		pusher.last, pusher.pushed = next, true
	case errors.Is(err, carlos.ErrNoNextDuePush):
		pusher.logger.Info("rastrillo: the platform takes no next-due " +
			"push; relying on its poll")
		pusher.unsupported = true
		return false
	case !errors.Is(ctx.Err(), context.Canceled):
		pusher.logger.Warn("rastrillo: push next due", "err", err)
	}
	return true
}
