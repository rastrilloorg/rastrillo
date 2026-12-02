package rastrillo

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/carlos"
)

func TestEarliestDue(t *testing.T) {
	soon := time.Now().Add(time.Minute).Truncate(time.Second)
	later := soon.Add(time.Hour)
	at := func(due time.Time) func() time.Time {
		return func() time.Time { return due }
	}
	cases := map[string]struct {
		dues []func() time.Time
		want time.Time
	}{
		"none":     {nil, time.Time{}},
		"one":      {[]func() time.Time{at(later)}, later},
		"one zero": {[]func() time.Time{at(time.Time{})}, time.Time{}},
		"three": {
			[]func() time.Time{at(later), at(time.Time{}), at(soon)},
			soon,
		},
		"three zero": {
			[]func() time.Time{
				at(time.Time{}), at(time.Time{}), at(time.Time{}),
			},
			time.Time{},
		},
	}
	for name, test := range cases {
		got := EarliestDue(test.dues...)()
		if !got.Equal(test.want) {
			t.Errorf("%s: EarliestDue() = %v, want %v", name, got, test.want)
		}
	}
}

func TestHandlerRefusesChangedWithoutNextDue(t *testing.T) {
	_, closeAll, err := Handler(Options{
		Mux:            http.NewServeMux(),
		NextDueChanged: make(chan struct{}),
	})
	defer closeAll()
	if err == nil || !strings.Contains(err.Error(), "NextDueChanged") {
		t.Fatalf("Handler = %v, want a refusal naming NextDueChanged", err)
	}
}

// fakePush stands in for the platform for one test and returns the
// times the pusher sends it. The seam is a package variable, so tests
// that use it must not run in parallel.
func fakePush(t *testing.T, answer error) <-chan time.Time {
	t.Helper()
	return fakePushWith(t, func(context.Context, time.Time) error {
		return answer
	})
}

// fakePushWith is fakePush whose platform answers each push with answer,
// which may block.
func fakePushWith(
	t *testing.T, answer func(context.Context, time.Time) error,
) <-chan time.Time {
	t.Helper()
	pushes := make(chan time.Time, 16)
	previous := pushNextDue
	pushNextDue = func(ctx context.Context, next time.Time) error {
		pushes <- next
		return answer(ctx, next)
	}
	t.Cleanup(func() { pushNextDue = previous })
	return pushes
}

// servePushing runs Serve with opts until the returned func stops it,
// which waits for Serve to return. Cleanup stops it too, before the
// push seam is restored.
func servePushing(t *testing.T, opts Options) (stop func()) {
	t.Helper()
	stopping := make(chan struct{})
	opts.Stop = stopping
	if opts.Mux == nil && opts.Router == nil {
		opts.Mux = http.NewServeMux()
	}
	_, served := serveOptionsOnSocket(t, opts)
	stop = sync.OnceFunc(func() {
		close(stopping)
		assertServeReturnedCleanly(t, served)
	})
	t.Cleanup(stop)
	return stop
}

// settableDue is a NextDue whose answer the test changes.
type settableDue struct{ unix atomic.Int64 }

func (due *settableDue) set(next time.Time) { due.unix.Store(next.Unix()) }

func (due *settableDue) get() time.Time {
	return time.Unix(due.unix.Load(), 0)
}

func awaitPush(t *testing.T, pushes <-chan time.Time, want time.Time) {
	t.Helper()
	select {
	case got := <-pushes:
		if !got.Equal(want) {
			t.Fatalf("pushed %v, want %v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no push of %v within 5s", want)
	}
}

func assertNoPush(t *testing.T, pushes <-chan time.Time) {
	t.Helper()
	select {
	case got := <-pushes:
		t.Fatalf("pushed %v, want no push", got)
	default:
	}
}

// sendChanged sends on an unbuffered changed, so it returns once the
// pusher has taken the signal, and the next send once it has handled it.
func sendChanged(t *testing.T, changed chan<- struct{}) {
	t.Helper()
	select {
	case changed <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatal("the pusher took no signal within 5s")
	}
}

func TestPusherPushesOnSignal(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	pushes := fakePush(t, nil)
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	second := first.Add(time.Hour)
	var due settableDue
	due.set(first)
	changed := make(chan struct{})
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: changed,
	})

	awaitPush(t, pushes, first)
	sendChanged(t, changed)
	sendChanged(t, changed)
	due.set(second)
	sendChanged(t, changed)
	awaitPush(t, pushes, second)
	stop()
	assertNoPush(t, pushes)
}

func TestPusherStopsOn404(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	pushes := fakePush(t, carlos.ErrNoNextDuePush)
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	var due settableDue
	due.set(first)
	changed := make(chan struct{}, 1)
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: changed,
	})

	awaitPush(t, pushes, first)
	due.set(first.Add(time.Hour))
	changed <- struct{}{}
	stop()
	assertNoPush(t, pushes)
}

func TestPusherNotStartedOffCarlos(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "")
	pushes := fakePush(t, nil)
	var due settableDue
	due.set(time.Now().Add(time.Hour))
	changed := make(chan struct{}, 1)
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: changed,
	})

	changed <- struct{}{}
	stop()
	assertNoPush(t, pushes)
}

// NextDue may read the database, so the push at shutdown must come
// before it closes, on the app's Background as on Serve's own group.
func TestPusherPushesAtShutdownBeforeDatabaseCloses(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	for name, group := range map[string]*background.Group{
		"own group":  nil,
		"Background": new(background.Group),
	} {
		t.Run(name, func(t *testing.T) {
			pushesAtShutdownBeforeDatabaseCloses(t, group)
		})
	}
}

func pushesAtShutdownBeforeDatabaseCloses(
	t *testing.T, group *background.Group,
) {
	pushes := fakePush(t, nil)
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	var due settableDue
	due.set(first)
	var database *sql.DB
	readErrors := make(chan error, 16)
	nextDue := func() time.Time {
		var one int
		if err := database.QueryRow("SELECT 1").Scan(&one); err != nil {
			readErrors <- err
		}
		return due.get()
	}
	stop := servePushing(t, Options{
		DBPath: filepath.Join(t.TempDir(), "app.db"),
		Router: func(db *sql.DB) (*http.ServeMux, error) {
			database = db
			return http.NewServeMux(), nil
		},
		NextDue:        nextDue,
		NextDueChanged: make(chan struct{}),
		Background:     group,
	})

	awaitPush(t, pushes, first)
	due.set(first.Add(time.Hour))
	stop()
	awaitPush(t, pushes, first.Add(time.Hour))
	select {
	case err := <-readErrors:
		t.Fatalf("NextDue could not read the database: %v", err)
	default:
	}
}

// A failed push leaves the platform's copy stale, so the next signal
// pushes the same value again rather than skipping it as already sent.
func TestPusherRetriesAfterFailure(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	var calls atomic.Int32
	pushes := fakePushWith(t, func(context.Context, time.Time) error {
		if calls.Add(1) == 1 {
			return errors.New("the platform is restarting")
		}
		return nil
	})
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	var due settableDue
	due.set(first)
	changed := make(chan struct{})
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: changed,
	})

	awaitPush(t, pushes, first)
	sendChanged(t, changed)
	awaitPush(t, pushes, first)
	sendChanged(t, changed)
	stop()
	assertNoPush(t, pushes)
}

// A change that arrives while a push is in flight waits in the buffered
// signal, so the platform ends with the latest value.
func TestPusherPushesChangeMadeDuringPush(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	release := make(chan struct{})
	var calls atomic.Int32
	pushes := fakePushWith(t, func(context.Context, time.Time) error {
		if calls.Add(1) == 1 {
			<-release
		}
		return nil
	})
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	second := first.Add(time.Hour)
	var due settableDue
	due.set(first)
	changed := make(chan struct{}, 1)
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: changed,
	})

	awaitPush(t, pushes, first)
	due.set(second)
	changed <- struct{}{}
	close(release)
	awaitPush(t, pushes, second)
	stop()
	assertNoPush(t, pushes)
}

// Shutdown must not wait out a push the platform never answers.
func TestPusherShutdownCancelsBlockedPush(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	pushes := fakePushWith(t, func(ctx context.Context, _ time.Time) error {
		<-ctx.Done()
		return ctx.Err()
	})
	first := time.Now().Add(time.Hour).Truncate(time.Second)
	var due settableDue
	due.set(first)
	stop := servePushing(t, Options{
		NextDue: due.get, NextDueChanged: make(chan struct{}),
		Background: new(background.Group),
	})

	awaitPush(t, pushes, first)
	stop()
}
