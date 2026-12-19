// Package background tracks work an app starts and nobody waits for —
// the send after the request returned, the sweep on a ticker, the fuse
// armed a minute out — so that shutting down has exactly one thing to
// call before the database closes.
//
// In production the outliving is the point: the request returns, the
// email goes out after. At shutdown, and in every test, it is a bug
// with a disguise. The teardown closes the database under a goroutine
// still using it; the goroutine's error ("sql: database is closed")
// lands on a finished testing.T, and Go turns that into a panic naming
// whichever test owned the T — so a fuse armed by one test reads as the
// failure of whatever ran a minute later, and only sometimes. Tito Go
// met it as "Log in goroutine after TestScheduledMessageCanBeMovedAnd
// SentEarly has completed: messages: sweep: list due: sql: database is
// closed" (2026-08-11), after its outbox had already grown a WaitGroup
// of its own for the same reason. A WaitGroup cannot cover an armed
// time.AfterFunc, and waiting out a sixty-second fuse in teardown is
// not an option, so timers are held and STOPPED instead.
//
// The rule that makes it work is that background work starts through
// a Group — Go, After or Loop — and never with a bare go statement or
// time.AfterFunc. Untracked is the fence that holds a package to it.
package background

import (
	"context"
	"sync"
	"time"
)

// Group is one owner's background work: what is running, what is
// armed, and whether anything new may start. The zero value is ready
// to use. A Group must not be copied after first use.
type Group struct {
	mu      sync.Mutex
	stopped bool
	// done is closed by Stop, so a loop waiting out its interval
	// leaves on the Group's word alone, even when its own context is
	// never cancelled (a test teardown that forgot to).
	done   chan struct{}
	timers map[*Timer]struct{}
	// active counts the work admitted and not yet finished, and idle is
	// closed once the Group has stopped and active is zero. One signal
	// owned by the Group, rather than a WaitGroup, so a Shutdown that
	// gives up leaves no waiter behind and an idle Group answers at once.
	active int
	idle   chan struct{}
	// running counts the work executing now by its function's entry,
	// so Running can name what a Shutdown gave up waiting for.
	running map[uintptr]int
}

// Timer is an armed After. Cancel it with its own Stop, never the
// time.Timer's: that also drops it from the Group, where a timer
// cancelled behind the Group's back would sit until the Group stops,
// holding its callback and everything the callback captured. An app
// that re-arms a debounce on every request would otherwise grow the
// map by one entry a request.
type Timer struct {
	g *Group
	t *time.Timer
}

// Stop cancels the timer and reports whether that stopped it from
// firing, as time.Timer.Stop does. Stop on a nil Timer (what After
// returns on a stopped Group) is a no-op returning false, so a caller
// holding one need not nil-check it.
func (t *Timer) Stop() bool {
	if t == nil {
		return false
	}
	t.g.mu.Lock()
	delete(t.g.timers, t)
	t.g.mu.Unlock()
	return t.t.Stop()
}

// Done is closed when Stop is called. Created on first ask, so a Group
// nobody started anything on carries nothing.
func (g *Group) Done() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.doneLocked()
}

func (g *Group) doneLocked() chan struct{} {
	if g.done == nil {
		g.done = make(chan struct{})
	}
	return g.done
}

// Go runs fn on a goroutine Stop waits for, and reports whether it
// started one. After Stop it never does, which is what keeps a late
// request from reopening work the teardown has already accounted for.
//
// A caller holding a single-flight "running" flag must clear it when
// Go returns false, or a stopped Group looks permanently busy.
func (g *Group) Go(fn func()) bool {
	return g.start(entryOf(fn), fn)
}

// start is Go with the entry Running reports under; zero reports
// nothing, for Loop, whose passes are counted one by one instead.
func (group *Group) start(entry uintptr, fn func()) bool {
	group.mu.Lock()
	if group.stopped {
		group.mu.Unlock()
		return false
	}
	group.active++
	group.markLocked(entry)
	group.mu.Unlock()
	go func() {
		defer group.finish(entry)
		fn()
	}()
	return true
}

// After is time.AfterFunc with a way back: the timer is held so Stop
// can disarm it, and fn, once it fires, is waited for exactly as Go's
// work is. It returns nil after Stop, which simply means nothing is
// armed; Timer.Stop is safe to call on it.
func (g *Group) After(d time.Duration, fn func()) *Timer {
	entry := entryOf(fn)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return nil
	}
	if g.timers == nil {
		g.timers = map[*Timer]struct{}{}
	}
	t := &Timer{g: g}
	t.t = time.AfterFunc(d, func() {
		g.mu.Lock()
		delete(g.timers, t)
		if g.stopped {
			// Stop got here first: it stopped this timer and lost the
			// race with the runtime, or it is holding the lock right
			// now. Either way the database is on its way out; do
			// nothing.
			g.mu.Unlock()
			return
		}
		g.active++
		g.markLocked(entry)
		g.mu.Unlock()
		defer g.finish(entry)
		fn()
	})
	g.timers[t] = struct{}{}
	return t
}

// Loop runs pass once now — something that was down over a due moment
// catches up at start — and then once every interval, until ctx is
// cancelled or the Group stops.
//
// A pass runs to completion however the loop is ending: a sweep is a
// short read and half of one is worth nothing, so the checks are
// between passes, not inside them. Stop waits for the pass in flight,
// which is the point of it. The first pass runs even if Stop comes
// straight after Loop; no later pass starts once the Group has
// stopped, even when a tick is waiting alongside Done.
func (g *Group) Loop(ctx context.Context, every time.Duration, pass func()) {
	done := g.Done()
	entry := entryOf(pass)
	g.start(0, func() {
		t := time.NewTicker(every)
		defer t.Stop()
		// The first pass was admitted with the loop, so it runs even
		// when Stop came straight after, as it always has.
		g.runPass(entry, pass)
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
			}
			if !g.nextPass(entry, pass) {
				return
			}
		}
	})
}

// Stop disarms every pending timer, refuses any new work, and waits for
// what is already running to finish. Call it before closing whatever
// the work uses. Idempotent, and safe on a Group that never started
// anything.
//
// Waiting rather than abandoning is deliberate: the problem is not the
// log line, it is work racing a closing database, and it can fail the
// status write that records an email went out. An armed timer is
// stopped rather than waited for, which for a process that is going
// away is the same outcome a restart has always had.
func (g *Group) Stop() {
	<-g.halt()
}

// halt is the half of stopping that never waits: no new work, no
// armed timers, Done closed. It returns idle, which is closed already
// if nothing is running and otherwise by the last work to finish.
func (group *Group) halt() <-chan struct{} {
	group.mu.Lock()
	defer group.mu.Unlock()
	if group.stopped {
		return group.idle
	}
	group.stopped = true
	close(group.doneLocked())
	for timer := range group.timers {
		timer.t.Stop()
	}
	clear(group.timers)
	group.idle = make(chan struct{})
	if group.active == 0 {
		close(group.idle)
	}
	return group.idle
}

// finish ends one piece of admitted work. Nothing is admitted once the
// Group has stopped, so the finish that takes active to zero after a
// stop is the only one that closes idle.
func (group *Group) finish(entry uintptr) {
	group.mu.Lock()
	defer group.mu.Unlock()
	group.unmarkLocked(entry)
	group.active--
	if group.stopped && group.active == 0 {
		close(group.idle)
	}
}
