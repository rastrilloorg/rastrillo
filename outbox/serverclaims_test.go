package outbox

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// An app may go on after an error, or have more under way, and return the
// error at the end. MySQL would save what came after it.
func TestATransactionSavesNothingAfterItEnded(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind(noSend[order]))
	collide := servertest.Deadlock(t, database.Writer())
	const note = `INSERT INTO deadlock_notes VALUES (1)`
	for _, want := range []int{0, 2} { // there is one deadlock
		runs := 0
		err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
			runs++
			first := tx.Exec(note).Error
			ended := collide(t.Context(), tx.Statement.ConnPool)
			nested := tx.Transaction(func(tx *gorm.DB) error {
				return tx.Exec(note).Error
			})
			_, enqueued := queue.Enqueue(tx, "o7", order{7})
			if ended != nil {
				return ended
			}
			return errors.Join(first, nested, enqueued)
		})
		if (err == nil) != (want > 0) || runs != 1 ||
			err != nil && !dialect.Retryable(err) {
			t.Errorf("it ran %d times and gave %v", runs, err)
		}
		var notes int
		err = database.Reader().QueryRow(
			`SELECT COUNT(*) FROM deadlock_notes`).Scan(&notes)
		if items := count(t, database); err != nil || notes != want ||
			items != want/2 {
			t.Errorf("%d notes and %d items, %v, want %d and %d", notes,
				items, err, want, want/2)
		}
	}
}

// An app may leave a connection of the pool in another database, where
// another app has an outbox with an item of the same id.
func TestADrainKeepsToTheBoxsOwnTable(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	rec := &recorder{}
	add(t, box, Register(box, receiptKind(rec.send)), "ours", order{7})
	pool := database.Writer()
	elsewhere, use := "other", `SET search_path = other`
	if box.on == dialect.MySQL {
		if err := pool.QueryRow(`SELECT CONCAT(DATABASE(), '_other')`).
			Scan(&elsewhere); err != nil {
			t.Fatal(err)
		}
		use = `USE ` + elsewhere
		defer pool.Exec(`DROP SCHEMA ` + elsewhere)
	}
	pool.SetMaxOpenConns(1)
	for _, statement := range []string{`CREATE SCHEMA ` + elsewhere,
		`CREATE TABLE ` + elsewhere + `.rastrillo_outbox
			AS SELECT * FROM rastrillo_outbox`,
		on(`UPDATE ` + elsewhere + `.rastrillo_outbox SET [key] = 'theirs',
			payload = '{"OrderID":8}', due_at = due_at - 1`), use} {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, box)
	if calls := rec.calls(); len(calls) != 1 || calls[0].Key != "ours" {
		t.Errorf("it sent %+v, want ours", calls)
	}
	var state string
	err := pool.QueryRow(`SELECT state FROM rastrillo_outbox`).Scan(&state)
	if err != nil || state != "queued" {
		t.Errorf("the other app's item is %s, %v", state, err)
	}
	if due := box.NextDue(); !due.IsZero() {
		t.Errorf("the next is due at %v, and nothing of ours is", due)
	}
	if _, state, err := box.find(t.Context(), 1); state != "sent" {
		t.Errorf("ours is %s, %v", state, err)
	}
}

// Another drainer can find a claim's lease ended before the one that made
// it could renew it. Nothing was sent, and the one that knows it says so.
func TestAClaimThatWasRecoveredGoesBackToo(t *testing.T) {
	onServer(t)
	for name, uncertain := range map[string]Policy{
		"hold": Hold, "resend": Resend} {
		for _, held := range []bool{false, true} {
			box, database, clk := newBox(t)
			other, err := New(database, Config{Now: clk.Now})
			if err != nil {
				t.Fatal(err)
			}
			kind := receiptKind(func(context.Context, Item[order]) error {
				return Uncertain(errors.New("no answer"))
			})
			kind.Uncertain = uncertain
			Register(other, kind)
			add(t, box, Register(box, kind), "o7", order{7})
			if held {
				_, err := database.Writer().Exec(on(
					`UPDATE rastrillo_outbox SET state = 'held',
					attempts = 3, finished_at = 5, last_error = 'before',
					[manual] = 1`))
				if err != nil {
					t.Fatal(err)
				}
			}
			before := rowOf(t, database, "o7")
			recovered := false
			box.now = func() time.Time {
				clk.Advance(5 * time.Minute)
				if rowOf(t, database, "o7").State == "sending" {
					if err := other.recoverLeases(t.Context()); err != nil {
						t.Error(err)
					}
					recovered = true
				}
				return clk.Now()
			}
			claimed := false
			if held {
				_, claimed, err = box.claimHeld(t.Context(), 1, 90)
			} else {
				_, claimed, err = box.claimDue(t.Context(), nil)
			}
			if after := rowOf(t, database, "o7"); claimed || err == nil ||
				!recovered || after != before {
				t.Errorf("%s: claimed = %v, %v, recovered = %v; the row "+
					"went from %+v to %+v", name, claimed, err, recovered,
					before, after)
			}
		}
	}
}

// Another app's outbox further along the search path is not this one's.
func TestNewWantsATableOfItsOwn(t *testing.T) {
	if servertest.Server() != dialect.Postgres {
		t.Skip("only Postgres looks for a table in several schemas")
	}
	at := address(t)
	_, err := open(t, at).Writer().Exec(`CREATE SCHEMA shop;
		DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path =
			shop, public', current_database()); END $$`)
	if err != nil {
		t.Fatal(err)
	}
	database := open(t, at)
	if _, err := New(database, Config{}); err == nil {
		t.Error("it took the outbox in public for its own")
	}
	_, err = migrate.Apply(t.Context(), database, Schema)
	if err != nil {
		t.Fatal(err)
	}
	if box, err := New(database, Config{}); err != nil ||
		box.table != "shop.rastrillo_outbox" {
		t.Errorf("err = %v, want the table in shop", err)
	}
}

// A prepared statement that cannot be made gives GORM an empty row, and
// reading that panics.
func TestAnEnqueueThatIsCancelledIsAnError(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind(noSend[order]))
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := queue.Enqueue(tx.Session(&gorm.Session{
			PrepareStmt: true, Context: ctx}), "o7", order{7})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want that it was cancelled", err)
		}
		return nil
	})
	if items := count(t, database); err != nil || items != 0 {
		t.Errorf("%d items, %v, want none", items, err)
	}
}

// A drain that is stopped as its claim is saved has claimed the row, and
// must know it, to give it back. The row would otherwise wait for someone
// to look at it, as one that may have been sent.
func TestAClaimSavedAsTheDrainStopsIsGivenBack(t *testing.T) {
	onServer(t)
	dsn, wire := servertest.Through(t, address(t))
	database := open(t, dsn)
	clk := &clock{now: time.Unix(1700000000, 0)}
	box, err := New(database, Config{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	add(t, box, Register(box, receiptKind(rec.send)), "o7", order{7})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	wire.Hold(`commit\x00?$`, func() {
		stop()
		time.Sleep(200 * time.Millisecond)
	})
	err = box.Drain(ctx)
	row := rowOf(t, database, "o7")
	if !errors.Is(err, context.Canceled) || len(rec.calls()) != 0 ||
		row.State != "queued" || row.Attempts != 0 {
		t.Errorf("err = %v, %d sent, and the row is %s after %d attempts",
			err, len(rec.calls()), row.State, row.Attempts)
	}
	drain(t, box)
	if calls := rec.calls(); len(calls) != 1 || calls[0].Attempt != 1 {
		t.Errorf("the next drain sent %+v", calls)
	}
}

// The same goes for a claim whose lease had to begin again first.
func TestAClaimRenewedAsTheDrainStopsIsGivenBack(t *testing.T) {
	onServer(t)
	dsn, wire := servertest.Through(t, address(t))
	database := open(t, dsn)
	clk := &clock{now: time.Unix(1700000000, 0)}
	box, err := New(database, Config{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	add(t, box, Register(box, receiptKind(rec.send)), "o7", order{7})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	renewed := false
	wire.Hold(`commit\x00?$`, func() {
		clk.Advance(leaseMargin * 2 / 3)
		wire.Hold(`commit\x00?$`, func() {
			renewed = true
			stop()
			time.Sleep(200 * time.Millisecond)
		})
	})
	err = box.Drain(ctx)
	row := rowOf(t, database, "o7")
	if !renewed || !errors.Is(err, context.Canceled) ||
		len(rec.calls()) != 0 || row.State != "queued" || row.Attempts != 0 {
		t.Errorf("renewed = %t, err = %v, %d sent, and the row is %s after "+
			"%d attempts", renewed, err, len(rec.calls()), row.State,
			row.Attempts)
	}
}

// Someone else may have the row of an item that was sent, or whose lease
// ended, and an app that stops cannot wait until they are done.
func TestARowInUseDoesNotHoldUpAStop(t *testing.T) {
	onServer(t)
	servertest.Patience(t, 200*time.Millisecond)
	for _, during := range []string{"send", "recovery"} {
		box, database, clk := newBox(t)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		inUse := func() {
			tx, err := database.Writer().Begin()
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(func() { tx.Rollback() })
			err = tx.QueryRow(`SELECT id FROM rastrillo_outbox
				FOR UPDATE`).Scan(new(int64))
			if err != nil {
				t.Error(err)
			}
		}
		add(t, box, Register(box, receiptKind(func(
			context.Context, Item[order]) error {
			inUse()
			stop()
			return nil
		})), "o7", order{7})
		work := box.Drain
		if during == "recovery" {
			row, claimed, err := box.claimDue(ctx, nil)
			if !claimed {
				t.Fatal(err)
			}
			box.forget(row.id)
			clk.Advance(time.Hour)
			inUse()
			time.AfterFunc(100*time.Millisecond, stop)
			work = box.recoverLeases
		}
		done := make(chan error, 1)
		go func() { done <- work(ctx) }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: it does not say what it could not save",
					during)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: it is still waiting for the row", during)
		}
	}
}

// Start says so if it had to leave an item it was dealing with.
func TestAStoppedStartNamesTheItemItLeft(t *testing.T) {
	onServer(t)
	servertest.Patience(t, 200*time.Millisecond)
	box, database, group := groupBox(t, fakeClock().Now)
	add(t, box, Register(box, receiptKind((&recorder{}).send)), "o7",
		order{7})
	_, err := database.Writer().Exec(`UPDATE rastrillo_outbox
		SET state = 'sending', attempts = 1, lease_until = 1`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := database.Writer().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT id FROM rastrillo_outbox FOR UPDATE`).
		Scan(new(int64))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() { started <- box.Start(context.Background()) }()
	servertest.Waiting(t, database.Writer(), 1, func() bool { return false })
	group.Stop()
	err = <-started
	if err == nil || !strings.Contains(err.Error(), "receipt item 1") {
		t.Errorf("err = %v", err)
	}
}

// The group is stopped before the database closes, and most apps give Start
// a context that never ends. Neither the work around a send nor the minute's
// delete may then wait for a row that somebody has.
func TestAStoppedGroupDoesNotWaitForARowInUse(t *testing.T) {
	onServer(t)
	servertest.Patience(t, 200*time.Millisecond)
	for _, during := range []string{"send", "recovery", "sweep"} {
		clk := fakeClock()
		_, database, group := groupBox(t, clk.Now)
		var logged lines
		box, err := New(database, Config{Now: clk.Now, Background: group,
			Logger: slog.New(slog.NewTextHandler(&logged, nil))})
		if err != nil {
			t.Fatal(err)
		}
		inUse := func() {
			tx, err := database.Writer().Begin()
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(func() { tx.Rollback() })
			err = tx.QueryRow(`SELECT id FROM rastrillo_outbox
				FOR UPDATE`).Scan(new(int64))
			if err != nil {
				t.Error(err)
			}
		}
		sending := make(chan struct{})
		add(t, box, Register(box, receiptKind(func(
			ctx context.Context, _ Item[order]) error {
			inUse()
			close(sending)
			<-group.Done()
			return ctx.Err() // which must not have ended
		})), "o7", order{7})
		if during != "send" {
			_, err := database.Writer().Exec(map[string]string{
				"sweep": `UPDATE rastrillo_outbox
					SET state = 'sent', finished_at = 1`,
				"recovery": `UPDATE rastrillo_outbox
					SET state = 'sending', attempts = 1, lease_until = 1`,
			}[during])
			if err != nil {
				t.Fatal(err)
			}
			inUse()
			close(sending)
		}
		if during == "recovery" { // Start would do it, and return its error
			group.Go(func() { box.pass(context.Background()) })
		} else {
			start(t, box)
		}
		<-sending
		if during != "send" {
			servertest.Waiting(t, database.Writer(), 1,
				func() bool { return false })
		}
		done := make(chan struct{})
		go func() {
			group.Stop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: it is still waiting for the row", during)
		}
		result := map[string]string{"send": "receipt item 1 as sent",
			"recovery": "receipt item 1 as held", "sweep": "receipt"}[during]
		want := 1
		if during == "sweep" {
			want = 0 // the next pass does it, and nothing is unknown
		}
		text := logged.String()
		if strings.Count(text, "level=ERROR") != want ||
			strings.Count(text, result) != want {
			t.Errorf("%s: the log is %s", during, text)
		}
	}
}

// A claim that may have been saved leaves its item for a person to look at,
// who should find out why, although the group had stopped by then.
func TestAClaimNobodyConfirmedIsLogged(t *testing.T) {
	onServer(t)
	servertest.Patience(t, 200*time.Millisecond)
	at, wire := servertest.Through(t, address(t))
	clk := fakeClock()
	_, database, group := groupBoxAt(t, at, clk.Now)
	var logged lines
	box, err := New(database, Config{Now: clk.Now, Background: group,
		Logger: slog.New(slog.NewTextHandler(&logged, nil))})
	if err != nil {
		t.Fatal(err)
	}
	add(t, box, Register(box, receiptKind(noSend[order])), "o7", order{7})
	answer, claimed := make(chan struct{}), make(chan struct{})
	defer close(answer)
	wire.Hold(`commit\x00?$`, func() {
		close(claimed)
		<-answer
	})
	// Not Start, whose delete of old rows commits at the same time.
	group.Go(func() { box.pass(context.Background()) })
	<-claimed
	group.Stop()
	if text := logged.String(); strings.Count(text, "\n") != 1 ||
		!strings.Contains(text, "receipt item 1 may have been claimed") {
		t.Errorf("the log is %q", text)
	}
}

// Nobody has to stop for a claim's fate to be unknown.
func TestAClaimLostOnTheWayNamesItsItem(t *testing.T) {
	onServer(t)
	at, wire := servertest.Through(t, address(t))
	database := open(t, at)
	box, err := New(database, Config{Now: fakeClock().Now})
	if err != nil {
		t.Fatal(err)
	}
	add(t, box, Register(box, receiptKind(noSend[order])), "o7", order{7})
	wire.Hold(`commit\x00?$`, wire.Cut)
	err = box.Drain(t.Context())
	if err == nil || !strings.Contains(err.Error(),
		"receipt item 1 may have been claimed") {
		t.Errorf("err = %v", err)
	}
}

// An app on SQLite hears of a result that could not be saved as it always
// did: from Drain, or once from a pass.
func TestSQLiteLogsAnUnsavedResultOnce(t *testing.T) {
	if servertest.Server() != dialect.SQLite {
		t.Skip("servers say more when they stop")
	}
	_, database, clk := newBox(t)
	var logged lines
	box, err := New(database, Config{Now: clk.Now,
		Logger: slog.New(slog.NewTextHandler(&logged, nil))})
	if err != nil {
		t.Fatal(err)
	}
	add(t, box, Register(box, receiptKind(noSend[order])), "o7", order{7})
	if _, err := database.Writer().Exec(`CREATE TRIGGER full BEFORE UPDATE
		ON rastrillo_outbox WHEN new.state = 'sent'
		BEGIN SELECT raise(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := box.Drain(t.Context()); err == nil {
		t.Error("no error")
	}
	if text := logged.String(); text != "" {
		t.Errorf("Drain logs %q", text)
	}
	if _, err := database.Writer().Exec(`UPDATE rastrillo_outbox
		SET state = 'queued'`); err != nil {
		t.Fatal(err)
	}
	box.pass(t.Context())
	want := `msg="outbox: drain pass" err="outbox: record sent: `
	if text := logged.String(); strings.Count(text, "\n") != 1 ||
		!strings.Contains(text, want) {
		t.Errorf("a pass logs %q", text)
	}
}

// lines is a log that several goroutines write.
type lines struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (log *lines) Write(some []byte) (int, error) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return log.text.Write(some)
}

func (log *lines) String() string {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	return log.text.String()
}
