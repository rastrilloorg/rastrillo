package background

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// blocker is work that holds until released, with methods named so
// Running's output can be checked against them.
type blocker struct {
	started chan string
	release chan struct{}
}

func newBlocker() *blocker {
	return &blocker{
		started: make(chan string, 8),
		release: make(chan struct{}),
	}
}

func (work *blocker) sendTheEmail() {
	work.started <- "go"
	<-work.release
}

func (work *blocker) fireTheFuse() {
	work.started <- "after"
	<-work.release
}

func (work *blocker) sweepTheTable() {
	work.started <- "loop"
	<-work.release
}

func (work *blocker) waitForStarts(t *testing.T, count int) {
	t.Helper()
	for range count {
		select {
		case <-work.started:
		case <-time.After(5 * time.Second):
			t.Fatal("background work did not start")
		}
	}
}

// shutdownIn runs Shutdown on its own goroutine, so a Shutdown that
// never returns fails the test at once instead of at the package's
// timeout.
func shutdownIn(group *Group, ctx context.Context) <-chan error {
	result := make(chan error, 1)
	go func() { result <- group.Shutdown(ctx) }()
	return result
}

func receiveWithin(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown did not return within 2s")
		return nil
	}
}

// A restarting process has a budget: in Tito an instance waited 71 s
// on a pass after its listener had closed, while the router gave up
// at 20 s. Shutdown has to come back when its context ends.
func TestShutdownGivesUpOnWorkStillRunning(t *testing.T) {
	var group Group
	work := newBlocker()
	defer close(work.release)
	group.Go(work.sendTheEmail)
	work.waitForStarts(t, 1)

	ctx, cancel := context.WithTimeout(context.Background(),
		50*time.Millisecond)
	defer cancel()
	err := receiveWithin(t, shutdownIn(&group, ctx))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v, want context.DeadlineExceeded", err)
	}
	if group.Go(func() {}) {
		t.Error("Go started work after Shutdown gave up")
	}
}

// Shutdown must outlast the work, as Stop does, when the work finishes
// in time: returning early would let the caller close the database
// under it.
func TestShutdownWaitsForWorkThenReturnsNil(t *testing.T) {
	var group Group
	work := newBlocker()
	var finished atomic.Bool
	group.Go(func() {
		work.sendTheEmail()
		finished.Store(true)
	})
	work.waitForStarts(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(),
		5*time.Second)
	defer cancel()
	result := shutdownIn(&group, ctx)
	select {
	case <-group.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown did not close Done")
	}
	select {
	case err := <-result:
		t.Fatalf("Shutdown returned %v while work was running", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(work.release)
	if err := receiveWithin(t, result); err != nil {
		t.Fatalf("Shutdown = %v, want nil", err)
	}
	if !finished.Load() {
		t.Fatal("Shutdown returned before the work finished")
	}
}

// Nothing running means nothing to wait for, whatever state ctx is in:
// an idle Group must not report a timeout because a waiter was slow.
func TestShutdownOnAnIdleGroupIgnoresAnEndedContext(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for attempt := range 200 {
		var group Group
		if attempt%2 == 1 {
			group.Stop()
		}
		if err := group.Shutdown(ended); err != nil {
			t.Fatalf("attempt %d: Shutdown = %v on an idle Group",
				attempt, err)
		}
	}
}

// synctest.Wait lets the test see both callers blocked on the work
// before releasing it, so a caller that returned early fails here.
func TestStopAndShutdownTogetherBothWaitForTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var group Group
		release := make(chan struct{})
		// Released on the way out too, so a failure below leaves no
		// goroutine blocked for the bubble to panic about.
		releaseWork := sync.OnceFunc(func() { close(release) })
		defer releaseWork()
		group.Go(func() { <-release })
		stopped := make(chan struct{})
		go func() {
			group.Stop()
			close(stopped)
		}()
		result := shutdownIn(&group, context.Background())
		synctest.Wait()
		select {
		case <-stopped:
			t.Fatal("Stop returned while the work was running")
		case err := <-result:
			t.Fatalf("Shutdown returned %v while the work was running",
				err)
		default:
		}
		releaseWork()
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("Stop did not return once the work finished")
		}
		if err := <-result; err != nil {
			t.Fatalf("Shutdown = %v, want nil", err)
		}
	})
}

// A pass that spans a tick leaves the tick waiting beside Done, and
// select picks either. After Shutdown gives up, a new pass would be
// work the caller has stopped waiting for, so none may start.
func TestALoopStartsNoPassOnceShutdownGivesUp(t *testing.T) {
	for attempt := range 20 {
		var group Group
		var passes atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		group.Loop(context.Background(), time.Millisecond, func() {
			if passes.Add(1) == 1 {
				close(entered)
				<-release
			}
		})
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("the loop's first pass did not start")
		}
		time.Sleep(5 * time.Millisecond) // a tick is now waiting
		ctx, cancel := context.WithTimeout(context.Background(),
			5*time.Millisecond)
		err := receiveWithin(t, shutdownIn(&group, ctx))
		cancel()
		close(release)
		group.Stop()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("attempt %d: Shutdown = %v, want "+
				"context.DeadlineExceeded", attempt, err)
		}
		if count := passes.Load(); count != 1 {
			t.Fatalf("attempt %d: %d passes, want 1", attempt, count)
		}
	}
}

// A Loop admitted before Stop has always run its first pass: Stop
// waits for it. Checking for a stop before every pass must not skip it.
func TestALoopRunsItsFirstPassEvenIfStopFollowsAtOnce(t *testing.T) {
	for attempt := range 200 {
		var group Group
		var passes atomic.Int32
		group.Loop(context.Background(), time.Hour, func() {
			passes.Add(1)
		})
		group.Stop()
		if count := passes.Load(); count != 1 {
			t.Fatalf("attempt %d: %d passes before Stop returned, "+
				"want 1", attempt, count)
		}
	}
}

// What overran is the question the 71 s left unanswered: Running
// names the functions the caller handed in, never the Group's own
// wrappers.
func TestRunningNamesTheWorkStillInFlight(t *testing.T) {
	var group Group
	work := newBlocker()
	group.Go(work.sendTheEmail)
	group.After(time.Millisecond, work.fireTheFuse)
	group.Loop(context.Background(), time.Hour, work.sweepTheTable)
	group.Go(func() {
		work.started <- "closure"
		<-work.release
	})
	work.waitForStarts(t, 4)

	running := group.Running()
	close(work.release)
	group.Stop()
	want := []string{
		"amadan.net/rastrillo/rastrillo/background." +
			"(*blocker).fireTheFuse",
		"amadan.net/rastrillo/rastrillo/background." +
			"(*blocker).sendTheEmail",
		"amadan.net/rastrillo/rastrillo/background." +
			"(*blocker).sweepTheTable",
		"amadan.net/rastrillo/rastrillo/background." +
			"TestRunningNamesTheWorkStillInFlight.func1 " +
			"(shutdown_test.go:",
	}
	if len(running) != len(want) {
		t.Fatalf("Running = %q, want %d entries", running, len(want))
	}
	for index, name := range want[:3] {
		if running[index] != name {
			t.Errorf("Running[%d] = %q, want %q",
				index, running[index], name)
		}
	}
	closure := running[3]
	if !strings.HasPrefix(closure, want[3]) ||
		!strings.HasSuffix(closure, ")") {
		t.Errorf("Running[3] = %q, want %q, a line and a )",
			closure, want[3])
	}
}

// A loop waiting out its interval is not what a stop is waiting for,
// so only a pass that is executing counts.
func TestALoopBetweenPassesIsNotRunning(t *testing.T) {
	var group Group
	defer group.Stop()
	passed := make(chan struct{}, 1)
	group.Loop(context.Background(), time.Hour, func() {
		passed <- struct{}{}
	})
	select {
	case <-passed:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop's first pass did not run")
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(group.Running()) > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if running := group.Running(); len(running) > 0 {
		t.Fatalf("Running = %q between passes, want nothing", running)
	}
}

func TestRunningIsEmptyOnceEverythingFinishes(t *testing.T) {
	var group Group
	work := newBlocker()
	group.Go(work.sendTheEmail)
	work.waitForStarts(t, 1)
	close(work.release)
	group.Stop()
	if running := group.Running(); len(running) > 0 {
		t.Fatalf("Running = %q after Stop returned, want nothing",
			running)
	}
}

// Two runs of one function are two entries, and each leaves as it
// finishes, so a count in the log means what it says.
func TestRunningCountsEachRunOfTheSameFunction(t *testing.T) {
	var group Group
	defer group.Stop()
	work := newBlocker()
	// Runs before the deferred Stop, so a failed count releases both
	// runs instead of leaving Stop to wait for them.
	defer close(work.release)
	group.Go(work.sendTheEmail)
	group.Go(work.sendTheEmail)
	work.waitForStarts(t, 2)
	for _, want := range []int{2, 1, 0} {
		deadline := time.Now().Add(2 * time.Second)
		for len(group.Running()) != want &&
			time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if running := group.Running(); len(running) != want {
			t.Fatalf("Running = %q, want %d entries", running, want)
		}
		if want > 0 {
			work.release <- struct{}{}
		}
	}
}
