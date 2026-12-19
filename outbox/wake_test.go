package outbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/db"
)

// groupBox returns a Box over a fresh database with a Group that stops
// before the database closes, as Serve orders them.
func groupBox(
	t *testing.T, now func() time.Time,
) (*Box, *db.DB, *background.Group) {
	t.Helper()
	return groupBoxAt(t, template.Path(t), now)
}

func groupBoxAt(
	t *testing.T, path string, now func() time.Time,
) (*Box, *db.DB, *background.Group) {
	t.Helper()
	database, err := db.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	group := &background.Group{}
	t.Cleanup(group.Stop)
	box, err := New(database, Config{Now: now, Background: group})
	if err != nil {
		t.Fatal(err)
	}
	return box, database, group
}

func start(t *testing.T, box *Box) {
	t.Helper()
	if err := box.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// reporting is a Send that names each item it sends on sent.
func reporting(sent chan string) func(context.Context, Item[order]) error {
	return func(_ context.Context, item Item[order]) error {
		sent <- item.Key
		return nil
	}
}

func waitFor(t *testing.T, sent chan string, key string, within time.Duration) {
	t.Helper()
	select {
	case got := <-sent:
		if got != key {
			t.Fatalf("sent %s, want %s", got, key)
		}
	case <-time.After(within):
		t.Fatalf("%s not sent within %s", key, within)
	}
}

func fakeClock() *clock { return &clock{now: time.Unix(1700000000, 0)} }

func TestStartNeedsBackground(t *testing.T) {
	box, _, _ := newBox(t)
	err := box.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Background") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartRunsBootPass(t *testing.T) {
	clk := fakeClock()
	box, database, group := groupBox(t, clk.Now)
	sent := make(chan string, 4)
	queue := Register(box, Kind[order]{Name: "receipt", Send: reporting(sent)})
	add(t, box, queue, "o7", order{7})
	start(t, box)
	sentOnce(t, group, sent, "o7")
	if row := rowOf(t, database, "o7"); row.State != "sent" {
		t.Fatalf("after the boot pass: %+v", row)
	}
}

// sentOnce waits for key to be sent, then stops group, which waits for
// the pass to record it, and checks nothing else was sent.
func sentOnce(
	t *testing.T, group *background.Group, sent chan string, key string,
) {
	t.Helper()
	waitFor(t, sent, key, 2*time.Second)
	group.Stop()
	if len(sent) != 0 {
		t.Fatalf("%d more sends after %s", len(sent), key)
	}
}

// Start must not wait for the boot pass's sends: an app calls it before
// Serve, and a backlog of slow sends would hold back HTTP. It does
// settle expired leases first, so nothing reads them as still sending.
func TestStartReturnsBeforeBootSends(t *testing.T) {
	clk := fakeClock()
	box, database, group := groupBox(t, clk.Now)
	begun, release := make(chan string, 4), make(chan struct{})
	held := func(_ context.Context, item Item[order]) error {
		begun <- item.Key
		<-release
		return nil
	}
	queue := Register(box, Kind[order]{Name: "receipt", Send: held})
	put(t, database, "receipt", "cut", "sending", 0, clk.Now().Unix()-1)
	add(t, box, queue, "a", order{1})
	started := make(chan error, 1)
	go func() { started <- box.Start(context.Background()) }()
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("Start waited for the boot pass to send")
	}
	if row := rowOf(t, database, "cut"); row.State != "held" {
		t.Fatalf("Start returned before recovering the expired lease: "+
			"%+v", row)
	}
	waitFor(t, begun, "a", 2*time.Second)
	close(release)
	group.Stop()
	if row := rowOf(t, database, "a"); row.State != "sent" {
		t.Fatalf("a = %+v", row)
	}
}

func TestKickAfterCommitSends(t *testing.T) {
	clk := fakeClock()
	box, _, _ := groupBox(t, clk.Now)
	sent := make(chan string, 4)
	queue := Register(box, Kind[order]{Name: "receipt", Send: reporting(sent)})
	start(t, box)
	add(t, box, queue, "o7", order{7})
	waitFor(t, sent, "o7", 2*time.Second)
}

func TestTimerFiresForFutureDue(t *testing.T) {
	box, _, _ := groupBox(t, nil)
	sent := make(chan string, 4)
	queue := Register(box, Kind[order]{Name: "receipt", Send: reporting(sent)})
	start(t, box)
	add(t, box, queue, "o7", order{7}, At(time.Now().Add(3*time.Second)))
	waitFor(t, sent, "o7", 5*time.Second)
}

// put writes a row directly with the given times, in Unix seconds.
func put(
	t *testing.T, database *db.DB, kind, key, state string,
	due int64, lease any,
) {
	t.Helper()
	_, err := database.Writer().Exec(`INSERT INTO rastrillo_outbox
		(kind, key, payload, state, due_at, lease_until, created_at)
		VALUES (?, ?, '{}', ?, ?, ?, 0)`, kind, key, state, due, lease)
	if err != nil {
		t.Fatal(err)
	}
}

func TestNextDue(t *testing.T) {
	box, database, clk := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	if due := box.NextDue(); !due.IsZero() {
		t.Fatalf("empty table: %v", due)
	}
	now := clk.Now()
	unix := now.Unix()
	put(t, database, "ghost", "g1", "queued", unix-60, nil)
	put(t, database, "ghost", "g2", "sending", unix, unix+1)
	put(t, database, "receipt", "done", "sent", unix-60, nil)
	if due := box.NextDue(); !due.IsZero() {
		t.Fatalf("unregistered and finished rows count: %v", due)
	}
	steps := []struct {
		name string
		add  func()
		want time.Time
	}{
		{"queued at +2h", func() {
			put(t, database, "receipt", "q", "queued", unix+7200, nil)
		}, now.Add(2 * time.Hour)},
		{"lease to +5m", func() {
			put(t, database, "receipt", "s", "sending", unix-60, unix+300)
		}, now.Add(5 * time.Minute)},
		{"ended pause", func() {
			box.paused["receipt"] = now.Add(-time.Minute)
		}, now.Add(5 * time.Minute)},
		{"1m pause, nothing due in it", func() {
			box.paused["receipt"] = now.Add(time.Minute)
		}, now.Add(5 * time.Minute)},
	}
	for _, step := range steps {
		step.add()
		if due := box.NextDue(); !due.Equal(step.want) {
			t.Fatalf("after %s: %v, want %v", step.name, due, step.want)
		}
	}
}

// A paused kind's queued row cannot go before the pause ends, so the
// platform must not be told to wake for it sooner; a pause with nothing
// queued is no reason to wake at all.
func TestNextDueWaitsOutPause(t *testing.T) {
	t.Run("due row", func(t *testing.T) {
		box, database, clk := newBox(t)
		Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
		now := clk.Now()
		put(t, database, "receipt", "q", "queued", now.Unix()-60, nil)
		box.paused["receipt"] = now.Add(15 * time.Minute)
		want := now.Add(15 * time.Minute)
		if due := box.NextDue(); !due.Equal(want) {
			t.Fatalf("NextDue = %v, want the pause end %v", due, want)
		}
		next, err := box.earliest(context.Background(), now, now.Unix())
		if err != nil || !next.Equal(want) {
			t.Fatalf("timer = %v, %v; want the pause end %v",
				next, err, want)
		}
	})
	t.Run("nothing queued", func(t *testing.T) {
		box, database, clk := newBox(t)
		Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
		Register(box, Kind[order]{Name: "other", Send: noSend[order]})
		now := clk.Now()
		put(t, database, "other", "q", "queued", now.Unix()+3600, nil)
		box.paused["receipt"] = now.Add(15 * time.Minute)
		want := now.Add(time.Hour)
		if due := box.NextDue(); !due.Equal(want) {
			t.Fatalf("NextDue = %v, want %v, ignoring the idle pause",
				due, want)
		}
	})
}

// A pause can end mid-second. Waking at the whole second before its end
// finds the kind still paused, and then nothing re-arms the timer, so
// the row would wait for the minute pass.
func TestSubSecondPauseEnd(t *testing.T) {
	clk := &clock{now: time.Date(2026, 12, 2, 12, 14, 0, 0, time.UTC)}
	box, database, _ := groupBox(t, clk.Now)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	put(t, database, "receipt", "q", "queued", clk.Now().Unix()-60, nil)
	end := time.Date(2026, 12, 2, 12, 15, 0, 5e8, time.UTC)
	box.paused["receipt"] = end
	if due := box.NextDue(); due.Before(end) {
		t.Errorf("NextDue = %v, before the pause ends at %v", due, end)
	}
	ctx := context.Background()
	box.pass(ctx)
	if row := rowOf(t, database, "q"); row.State != "queued" {
		t.Fatalf("sent inside the pause: %+v", row)
	}
	// pass arms its timer for this time; the timer's kick is a pass.
	wake, err := box.earliest(ctx, clk.Now(), clk.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(wake.Sub(clk.Now()))
	box.pass(ctx)
	if row := rowOf(t, database, "q"); row.State != "sent" {
		t.Fatalf("the timer woke at %v for a pause ending at %v and "+
			"did not send; re-armed: %v", wake, end, box.timer != nil)
	}
}

func TestChangedSignals(t *testing.T) {
	clk := fakeClock()
	box, _, _ := groupBox(t, clk.Now)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	add(t, box, queue, "later", order{1}, At(clk.Now().Add(time.Hour)))
	box.pass(context.Background())
	select {
	case <-box.Changed():
	default:
		t.Fatal("a pass that moved NextDue did not signal")
	}
	box.pass(context.Background())
	select {
	case <-box.Changed():
		t.Fatal("a pass that left NextDue alone signalled")
	default:
	}
}

func changedNow(box *Box) bool {
	select {
	case <-box.Changed():
		return true
	default:
		return false
	}
}

// The platform hears of new work at commit and of a lease at claim, not
// only when a pass ends, which may be long after.
func TestChangedSignalsCommitAndClaim(t *testing.T) {
	box, _, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	err := box.Transaction(context.Background(), func(*gorm.DB) error {
		return nil
	})
	if err != nil || changedNow(box) {
		t.Fatalf("a commit that enqueued nothing signalled (err %v)", err)
	}
	add(t, box, queue, "o7", order{7})
	if !changedNow(box) {
		t.Fatal("a commit that enqueued did not signal")
	}
	drain(t, box)
	if !changedNow(box) {
		t.Fatal("a claim did not signal")
	}
	// After a claim's signal the reader may hold the lease, so the next
	// pass signals even though NextDue is back where it was.
	box.pass(context.Background())
	if !changedNow(box) {
		t.Fatal("the pass after a claim did not signal")
	}
}

// A tx with a swapped context is still the transaction's tx, so what it
// enqueues still reaches the platform at commit.
func TestTransactionSignalsWhenFnSwapsContext(t *testing.T) {
	box, _, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		_, err := queue.Enqueue(tx.WithContext(context.Background()),
			"o7", order{7})
		if changedNow(box) {
			t.Error("Changed signalled before the commit")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changedNow(box) {
		t.Fatal("a commit that enqueued through a swapped context " +
			"did not signal")
	}
}

func TestTransactionRollbackDoesNotSignal(t *testing.T) {
	box, _, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	boom := errors.New("boom")
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		if _, err := queue.Enqueue(tx, "o7", order{7}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want the callback's error", err)
	}
	if changedNow(box) {
		t.Fatal("a rolled-back enqueue signalled")
	}
}

func TestTransactionWithoutEnqueueDoesNotSignal(t *testing.T) {
	box, _, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	changedNow(box)
	err := box.Transaction(context.Background(), func(*gorm.DB) error {
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if changedNow(box) {
		t.Fatal("a commit that enqueued nothing signalled")
	}
}

func TestRestartDelivers(t *testing.T) {
	clk := fakeClock()
	path := template.Path(t)
	before, database, group := groupBoxAt(t, path, clk.Now)
	queue := Register(before, Kind[order]{Name: "receipt", Send: noSend[order]})
	add(t, before, queue, "o7", order{7})
	group.Stop()
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	after, reopened, regroup := groupBoxAt(t, path, clk.Now)
	sent := make(chan string, 4)
	Register(after, Kind[order]{Name: "receipt", Send: reporting(sent)})
	start(t, after)
	sentOnce(t, regroup, sent, "o7")
	if row := rowOf(t, reopened, "o7"); row.State != "sent" {
		t.Fatalf("row = %+v", row)
	}
}

func TestStopFinishesCurrentItem(t *testing.T) {
	clk := fakeClock()
	box, database, group := groupBox(t, clk.Now)
	begun := make(chan string, 4)
	release := make(chan struct{})
	held := func(_ context.Context, item Item[order]) error {
		begun <- item.Key
		<-release
		return nil
	}
	queue := Register(box, Kind[order]{Name: "receipt", Send: held})
	start(t, box)
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		for _, key := range []string{"a", "b"} {
			if _, err := queue.Enqueue(tx, key, order{}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, begun, "a", 2*time.Second)
	stopped := make(chan struct{})
	go func() {
		group.Stop()
		close(stopped)
	}()
	<-group.Done()
	close(release)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}
	if row := rowOf(t, database, "a"); row.State != "sent" {
		t.Fatalf("a = %+v", row)
	}
	if row := rowOf(t, database, "b"); row.State != "queued" ||
		row.Attempts != 0 {
		t.Fatalf("b = %+v", row)
	}
}

func TestStopWaitsForBootPass(t *testing.T) {
	clk := fakeClock()
	box, database, group := groupBox(t, clk.Now)
	begun := make(chan string, 4)
	release := make(chan struct{})
	held := func(_ context.Context, item Item[order]) error {
		begun <- item.Key
		<-release
		return nil
	}
	queue := Register(box, Kind[order]{Name: "receipt", Send: held})
	add(t, box, queue, "a", order{1})
	add(t, box, queue, "b", order{2})
	start(t, box)
	waitFor(t, begun, "a", 2*time.Second)
	stopped := make(chan struct{})
	go func() {
		group.Stop()
		close(stopped)
	}()
	<-group.Done()
	select {
	case <-stopped:
		t.Fatal("Stop returned while the boot pass was sending")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}
	if row := rowOf(t, database, "a"); row.State != "sent" {
		t.Fatalf("a = %+v", row)
	}
	if row := rowOf(t, database, "b"); row.State != "queued" ||
		row.Attempts != 0 {
		t.Fatalf("b = %+v", row)
	}
}

func TestStartAfterStopRefuses(t *testing.T) {
	box, _, group := groupBox(t, fakeClock().Now)
	group.Stop()
	if err := box.Start(context.Background()); err == nil {
		t.Fatal("Start on a stopped group succeeded")
	}
}

func TestNoUntrackedWork(t *testing.T) {
	offences, err := background.Untracked(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(offences) > 0 {
		t.Fatalf("start work through the Group:\n%s",
			strings.Join(offences, "\n"))
	}
}
