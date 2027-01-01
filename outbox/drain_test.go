package outbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/db"
)

// recorder is a Send that records its calls and answers with reply.
type recorder struct {
	mu    sync.Mutex
	items []Item[order]
	reply func(context.Context, Item[order]) error
}

func (rec *recorder) send(ctx context.Context, item Item[order]) error {
	rec.mu.Lock()
	rec.items = append(rec.items, item)
	reply := rec.reply
	rec.mu.Unlock()
	if reply == nil {
		return nil
	}
	return reply(ctx, item)
}

func (rec *recorder) calls() []Item[order] {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]Item[order](nil), rec.items...)
}

func failWith(err error) func(context.Context, Item[order]) error {
	return func(context.Context, Item[order]) error { return err }
}

// stored is one row as the tests read it back.
type stored struct {
	State     string
	Attempts  int
	Due       int64
	LastError string
	Finished  int64
	Lease     int64
	Manual    int
}

func rowOf(t *testing.T, database *db.DB, key string) stored {
	t.Helper()
	var row stored
	err := database.Reader().QueryRow(on(`SELECT state, attempts, due_at,
		coalesce(last_error, ''), coalesce(finished_at, 0),
		coalesce(lease_until, 0), [manual]
		FROM rastrillo_outbox WHERE [key] = ?`), key).
		Scan(&row.State, &row.Attempts, &row.Due, &row.LastError,
			&row.Finished, &row.Lease, &row.Manual)
	if err != nil {
		t.Fatalf("row %s: %v", key, err)
	}
	return row
}

func add(
	t *testing.T, box *Box, queue *Queue[order], key string, payload order,
	options ...Option,
) {
	t.Helper()
	if _, err := enqueue(t, box, queue, key, payload, options...); err != nil {
		t.Fatal(err)
	}
}

func drain(t *testing.T, box *Box) {
	t.Helper()
	if err := box.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// insert writes a row directly, as another process or version would.
func insert(
	t *testing.T, database *db.DB, kind, key, payload, state string,
	attempts int, lease int64,
) {
	t.Helper()
	_, err := database.Writer().Exec(on(`INSERT INTO rastrillo_outbox
		(kind, [key], payload, state, attempts, due_at, lease_until,
		created_at) VALUES (?, ?, ?, ?, ?, 0, ?, 0)`),
		kind, key, payload, state, attempts, lease)
	if err != nil {
		t.Fatal(err)
	}
}

func TestDrainSends(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7}, Owner("u1"))
	drain(t, box)
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	item := calls[0]
	if item.Attempt != 1 || item.Payload != (order{7}) ||
		item.Key != "o7" || item.Owner != "u1" || item.ID == 0 {
		t.Fatalf("item = %+v", item)
	}
	row := rowOf(t, database, "o7")
	if row.State != "sent" || row.Finished != clk.Now().Unix() ||
		row.Lease != 0 {
		t.Fatalf("row = %+v", row)
	}
}

func TestDrainSkipsNotDue(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7}, At(clk.Now().Add(time.Hour)))
	drain(t, box)
	row := rowOf(t, database, "o7")
	if len(rec.calls()) != 0 || row.State != "queued" || row.Attempts != 0 {
		t.Fatalf("calls=%d row=%+v", len(rec.calls()), row)
	}
}

func TestTemporaryErrorBacksOff(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{reply: failWith(errors.New("try later"))}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7})
	waits := Waits(time.Minute, 5*time.Minute, 30*time.Minute,
		2*time.Hour, 8*time.Hour)
	for attempt, wait := range waits {
		drain(t, box)
		row := rowOf(t, database, "o7")
		if row.State != "queued" || row.Attempts != attempt+1 ||
			row.Due != clk.Now().Add(wait).Unix() ||
			row.LastError != "try later" || row.Lease != 0 {
			t.Fatalf("after attempt %d: %+v", attempt+1, row)
		}
		drain(t, box)
		if calls := len(rec.calls()); calls != attempt+1 {
			t.Fatalf("sent before due: %d calls", calls)
		}
		clk.Advance(wait)
	}
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "failed" || row.Attempts != 6 ||
		row.Finished != clk.Now().Unix() {
		t.Fatalf("after attempt 6: %+v", row)
	}
}

func TestForeverNeverFails(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{reply: failWith(errors.New("down"))}
	queue := Register(box, Kind[order]{
		Name: "accrual", Send: rec.send, MaxAttempts: Forever})
	add(t, box, queue, "o7", order{7})
	for range 10 {
		drain(t, box)
		clk.Advance(8 * time.Hour)
	}
	clk.Advance(-8 * time.Hour)
	row := rowOf(t, database, "o7")
	if row.State != "queued" || row.Attempts != 10 ||
		row.Due != clk.Now().Add(8*time.Hour).Unix() {
		t.Fatalf("row = %+v", row)
	}
}

func TestPermanentFails(t *testing.T) {
	box, database, clk := newBox(t)
	boom := errors.New("no such mailbox")
	if !errors.Is(Permanent(boom), boom) {
		t.Fatal("Permanent hides its error")
	}
	rec := &recorder{reply: failWith(Permanent(boom))}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7})
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "failed" || row.Attempts != 1 ||
		row.LastError != "no such mailbox" ||
		row.Finished != clk.Now().Unix() || row.Lease != 0 {
		t.Fatalf("row = %+v", row)
	}
}

func TestLastErrorIsTruncated(t *testing.T) {
	box, database, _ := newBox(t)
	// 999 bytes, then a two-byte rune that would straddle the limit.
	long := strings.Repeat("x", 999) + "é" + strings.Repeat("y", 500)
	rec := &recorder{reply: failWith(Permanent(errors.New(long)))}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7})
	drain(t, box)
	if got := rowOf(t, database, "o7").LastError; got != long[:999] {
		t.Fatalf("last_error is %d bytes: %q", len(got), got[990:])
	}
}

func TestSkipCancels(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{reply: failWith(Skip("unsubscribed"))}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7})
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "cancelled" || row.LastError != "unsubscribed" ||
		row.Finished != clk.Now().Unix() {
		t.Fatalf("row = %+v", row)
	}
}

func TestRetryAfter(t *testing.T) {
	box, database, clk := newBox(t)
	limited := errors.New("429")
	if !errors.Is(RetryAfter(time.Second, limited), limited) {
		t.Fatal("RetryAfter hides its error")
	}
	rec := &recorder{reply: failWith(RetryAfter(90*time.Second, limited))}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	capped := Register(box, Kind[order]{
		Name: "capped", Send: rec.send, MaxAttempts: 1})
	add(t, box, queue, "o7", order{7})
	add(t, box, capped, "last", order{8})
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "queued" || row.Due != clk.Now().Unix()+90 ||
		row.LastError != "429" {
		t.Fatalf("row = %+v", row)
	}
	row = rowOf(t, database, "last")
	if row.State != "queued" || row.Attempts != 1 ||
		row.Due != clk.Now().Unix()+90 {
		t.Fatalf("on its last attempt: %+v", row)
	}
}

func TestUncertainHoldAndResend(t *testing.T) {
	box, database, clk := newBox(t)
	lost := errors.New("connection lost after DATA")
	if !errors.Is(Uncertain(lost), lost) {
		t.Fatal("Uncertain hides its error")
	}
	rec := &recorder{reply: failWith(Uncertain(lost))}
	held := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	resent := Register(box, Kind[order]{
		Name: "ping", Send: rec.send, Uncertain: Resend})
	add(t, box, held, "held", order{1})
	add(t, box, resent, "resent", order{2})
	drain(t, box)
	row := rowOf(t, database, "held")
	if row.State != "held" || row.Finished != clk.Now().Unix() ||
		row.LastError != lost.Error() {
		t.Fatalf("hold row = %+v", row)
	}
	row = rowOf(t, database, "resent")
	if row.State != "queued" || row.Due != clk.Now().Unix()+60 ||
		row.Finished != 0 {
		t.Fatalf("resend row = %+v", row)
	}
}

func TestPausePausesKind(t *testing.T) {
	box, database, clk := newBox(t)
	limited := errors.New("cap reached")
	if !errors.Is(Pause(time.Second, limited), limited) {
		t.Fatal("Pause hides its error")
	}
	first := true
	receipts := &recorder{reply: func(context.Context, Item[order]) error {
		if first {
			first = false
			return Pause(10*time.Minute, limited)
		}
		return nil
	}}
	notices := &recorder{}
	queue := Register(box, Kind[order]{
		Name: "receipt", Send: receipts.send, MaxAttempts: 1})
	other := Register(box, Kind[order]{Name: "notice", Send: notices.send})
	add(t, box, queue, "a", order{1}, At(clk.Now().Add(-2*time.Second)))
	add(t, box, queue, "b", order{2}, At(clk.Now().Add(-time.Second)))
	add(t, box, other, "c", order{3})
	drain(t, box)
	if calls := len(receipts.calls()); calls != 1 {
		t.Fatalf("%d receipt calls in the pausing pass", calls)
	}
	if rowOf(t, database, "c").State != "sent" {
		t.Fatal("another kind was paused too")
	}
	row := rowOf(t, database, "a")
	if row.State != "queued" || row.Attempts != 1 ||
		row.Due != clk.Now().Unix()+60 {
		t.Fatalf("a, paused on its last attempt = %+v", row)
	}
	row = rowOf(t, database, "b")
	if row.State != "queued" || row.Attempts != 0 || row.Lease != 0 {
		t.Fatalf("b = %+v", row)
	}
	clk.Advance(10*time.Minute - time.Second)
	drain(t, box)
	if calls := len(receipts.calls()); calls != 1 {
		t.Fatalf("%d receipt calls before the pause ended", calls)
	}
	clk.Advance(time.Second)
	drain(t, box)
	if rowOf(t, database, "a").State != "sent" ||
		rowOf(t, database, "b").State != "sent" {
		t.Fatal("not sent after the pause")
	}
}

func TestExpiredLeaseRecovery(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	Register(box, Kind[order]{Name: "ping", Send: rec.send, Uncertain: Resend})
	past, future := clk.Now().Unix()-1, clk.Now().Unix()+10
	insert(t, database, "receipt", "held", `{}`, "sending", 1, past)
	insert(t, database, "ping", "resent", `{}`, "sending", 1, past)
	insert(t, database, "ping", "spent", `{}`, "sending", 6, past)
	insert(t, database, "ping", "leased", `{}`, "sending", 1, future)
	drain(t, box)
	const unknown = "outcome unknown: lease expired"
	row := rowOf(t, database, "held")
	if row.State != "held" || row.Finished != clk.Now().Unix() ||
		row.Lease != 0 || row.LastError != unknown {
		t.Fatalf("hold row = %+v", row)
	}
	row = rowOf(t, database, "resent")
	if row.State != "queued" || row.Due != clk.Now().Unix()+60 ||
		row.Lease != 0 || row.LastError != unknown || row.Attempts != 1 {
		t.Fatalf("resend row = %+v", row)
	}
	if row := rowOf(t, database, "spent"); row.State != "failed" {
		t.Fatalf("spent row = %+v", row)
	}
	if row := rowOf(t, database, "leased"); row.State != "sending" {
		t.Fatalf("leased row = %+v", row)
	}
	if calls := len(rec.calls()); calls != 0 {
		t.Fatalf("%d calls", calls)
	}
}

func TestOwnInFlightLeaseNotRecovered(t *testing.T) {
	box, database, clk := newBox(t)
	started, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	rec := &recorder{reply: func(context.Context, Item[order]) error {
		if first.CompareAndSwap(false, true) {
			close(started)
			<-release
		}
		return nil
	}}
	queue := Register(box, Kind[order]{
		Name: "ping", Send: rec.send, Uncertain: Resend})
	add(t, box, queue, "o7", order{7})
	done := make(chan error)
	go func() { done <- box.Drain(context.Background()) }()
	<-started
	clk.Advance(10 * time.Minute)
	drain(t, box)
	if row := rowOf(t, database, "o7"); row.State != "sending" {
		t.Fatalf("in-flight row = %+v", row)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, database, "o7")
	if calls := len(rec.calls()); calls != 1 || row.State != "sent" {
		t.Fatalf("%d calls, row = %+v", calls, row)
	}
}

func TestUnregisteredKindUntouched(t *testing.T) {
	_, database, clk := newBox(t)
	var logged bytes.Buffer
	box, err := New(database, Config{
		Now: clk.Now, Logger: slog.New(slog.NewTextHandler(&logged, nil))})
	if err != nil {
		t.Fatal(err)
	}
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	insert(t, database, "gone", "o7", `{"OrderID":7}`, "queued", 0, 0)
	drain(t, box)
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "queued" || row.Attempts != 0 {
		t.Fatalf("row = %+v", row)
	}
	if lines := strings.Count(logged.String(), "kind=gone"); lines != 1 {
		t.Fatalf("logged %d times:\n%s", lines, logged.String())
	}
}

func TestSendPanicIsUncertain(t *testing.T) {
	box, database, _ := newBox(t)
	rec := &recorder{reply: func(context.Context, Item[order]) error {
		panic("nil map")
	}}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "o7", order{7})
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "held" || !strings.Contains(row.LastError, "nil map") {
		t.Fatalf("row = %+v", row)
	}
}

func TestUndecodablePayloadFails(t *testing.T) {
	box, database, _ := newBox(t)
	rec := &recorder{}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	insert(t, database, "receipt", "o7", `{"OrderID":"x"}`, "queued", 0, 0)
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "failed" ||
		!strings.Contains(row.LastError, "receipt") ||
		!strings.Contains(row.LastError, "payload does not decode") {
		t.Fatalf("row = %+v", row)
	}
	if calls := len(rec.calls()); calls != 0 {
		t.Fatalf("%d calls", calls)
	}
}

func TestBacklogDrainsInBatches(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	due := map[int]int64{}
	for id := range 120 {
		// 37 is coprime with 120, so every row gets its own due time
		// and enqueue order differs from due order.
		at := clk.Now().Add(-time.Duration(1+id*37%120) * time.Second)
		due[id] = at.Unix()
		add(t, box, queue, fmt.Sprint(id), order{id}, At(at))
	}
	drain(t, box)
	calls := rec.calls()
	if len(calls) != 120 {
		t.Fatalf("%d calls", len(calls))
	}
	for at := 1; at < len(calls); at++ {
		if due[calls[at-1].Payload.OrderID] > due[calls[at].Payload.OrderID] {
			t.Fatalf("call %d is out of due order", at)
		}
	}
	if row := rowOf(t, database, "119"); row.State != "sent" {
		t.Fatalf("row = %+v", row)
	}
}

// openBoxes returns Boxes, each on its own handle to one migrated
// database and sharing one fake clock, as processes would be.
func openBoxes(t *testing.T, processes int) ([]*Box, *db.DB, *clock) {
	t.Helper()
	at := address(t)
	clk := &clock{now: time.Unix(1700000000, 0)}
	var boxes []*Box
	var last *db.DB
	for range processes {
		database := open(t, at)
		box, err := New(database, Config{Now: clk.Now})
		if err != nil {
			t.Fatal(err)
		}
		boxes = append(boxes, box)
		last = database
	}
	return boxes, last, clk
}

func TestSlowSendsDoNotExpireWaitingRows(t *testing.T) {
	boxes, database, clk := openBoxes(t, 2)
	first, second := boxes[0], boxes[1]
	sends := map[string]int{}
	var calls int
	// Each send takes 60s, under the 90s lease; four take 240s. Midway
	// through the second, the other process runs a pass.
	slow := func(_ context.Context, item Item[order]) error {
		sends[item.Key]++
		calls++
		clk.Advance(time.Minute)
		if calls == 2 {
			if err := second.Drain(context.Background()); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	quick := func(_ context.Context, item Item[order]) error {
		sends[item.Key]++
		return nil
	}
	queue := Register(first, Kind[order]{Name: "receipt", Send: slow})
	Register(second, Kind[order]{Name: "receipt", Send: quick})
	for id := range 4 {
		at := clk.Now().Add(time.Duration(id-4) * time.Second)
		add(t, first, queue, fmt.Sprint(id), order{id}, At(at))
	}
	drain(t, first)
	if calls != 2 {
		t.Fatalf("first box sent %d, want 2 with the rest left to "+
			"the second", calls)
	}
	for id := range 4 {
		key := fmt.Sprint(id)
		row := rowOf(t, database, key)
		if sends[key] != 1 || row.State != "sent" {
			t.Fatalf("row %s sent %d times, now %+v", key, sends[key], row)
		}
	}
}

func TestCancelledDrainLeavesRestQueued(t *testing.T) {
	box, database, clk := newBox(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := &recorder{reply: func(context.Context, Item[order]) error {
		cancel()
		return nil
	}}
	queue := Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	add(t, box, queue, "a", order{1}, At(clk.Now().Add(-time.Second)))
	add(t, box, queue, "b", order{2})
	if err := box.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	row := rowOf(t, database, "b")
	if row.State != "queued" || row.Attempts != 0 || row.Lease != 0 {
		t.Fatalf("b = %+v", row)
	}
}

func TestConcurrentDrainsSendOnce(t *testing.T) {
	t.Run("one process", func(t *testing.T) {
		box, database, _ := newBox(t)
		drainTwice(t, database, box, box)
	})
	t.Run("two processes", func(t *testing.T) {
		boxes, database, _ := openBoxes(t, 2)
		drainTwice(t, database, boxes[0], boxes[1])
	})
}

// drainTwice enqueues 50 rows and drains them from two passes at once,
// one on each box, then checks every row was sent exactly once.
func drainTwice(t *testing.T, database *db.DB, one, two *Box) {
	t.Helper()
	var mu sync.Mutex
	sends := map[string]int{}
	send := func(_ context.Context, item Item[order]) error {
		mu.Lock()
		sends[item.Key]++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return nil
	}
	queue := Register(one, Kind[order]{Name: "receipt", Send: send})
	if two != one {
		Register(two, Kind[order]{Name: "receipt", Send: send})
	}
	for id := range 50 {
		add(t, one, queue, fmt.Sprint(id), order{id})
	}
	var group sync.WaitGroup
	errs := make([]error, 2)
	for at, box := range []*Box{one, two} {
		group.Go(func() { errs[at] = box.Drain(context.Background()) })
	}
	group.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	for id := range 50 {
		key := fmt.Sprint(id)
		if sends[key] != 1 || rowOf(t, database, key).State != "sent" {
			t.Fatalf("row %s sent %d times", key, sends[key])
		}
	}
}

// blockedClaim writes a row in state, holds first's writer connection
// in an app transaction while claim starts a claim on first, advances
// the clock past the lease, then lets the claim through and checks,
// while its Send is still running, that second's recovery leaves the
// row alone: the lease counts from the claim, not from the wait for the
// writer.
func blockedClaim(
	t *testing.T, state string, claim func(first *Box, id int64) error,
) {
	t.Helper()
	boxes, database, clk := openBoxes(t, 2)
	first, second := boxes[0], boxes[1]
	begun, release := make(chan struct{}), make(chan struct{})
	held := func(context.Context, Item[order]) error {
		close(begun)
		<-release
		return nil
	}
	Register(first, receiptKind(held))
	rec := &recorder{}
	Register(second, receiptKind(rec.send))
	id := seed(t, database, "receipt", "o7", state, 1, 0, 0)
	writer := first.database.Writer()
	writer.SetMaxOpenConns(1) // as SQLite's is, so that claims wait for it
	tx, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	waits := writer.Stats().WaitCount
	claimed := make(chan error, 1)
	go func() { claimed <- claim(first, id) }()
	deadline := time.Now().Add(5 * time.Second)
	for writer.Stats().WaitCount == waits {
		if time.Now().After(deadline) {
			t.Fatal("the claim never waited for the writer")
		}
		time.Sleep(time.Millisecond)
	}
	clk.Advance(2 * time.Minute)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-begun:
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not start")
	}
	if err := second.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, database, "o7")
	close(release)
	if err := <-claimed; err != nil {
		t.Fatal(err)
	}
	if row.State != "sending" || len(rec.calls()) != 0 {
		t.Fatalf("while Send ran, another box recovered it: %+v, "+
			"%d sends", row, len(rec.calls()))
	}
}

func receiptKind(
	send func(context.Context, Item[order]) error,
) Kind[order] {
	return Kind[order]{Name: "receipt", Send: send}
}

func TestLeaseStartsAfterWriterWait(t *testing.T) {
	t.Run("drain", func(t *testing.T) {
		blockedClaim(t, "queued", func(first *Box, _ int64) error {
			return first.Drain(context.Background())
		})
	})
	t.Run("retry", func(t *testing.T) {
		blockedClaim(t, "held", func(first *Box, id int64) error {
			_, err := first.retry(context.Background(), id)
			return err
		})
	})
}
