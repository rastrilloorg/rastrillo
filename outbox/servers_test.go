package outbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func onServer(t *testing.T) {
	t.Helper()
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite has one writer, so nobody waits for a row")
	}
}

// Two in a row: a drainer passes over a row that another one has, and
// does not wait for it.
func TestADrainPassesOverALockedRow(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	rec := &recorder{}
	queue := Register(box, receiptKind(rec.send))
	add(t, box, queue, "first", order{1})
	add(t, box, queue, "second", order{2})
	tx, err := database.Writer().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = tx.QueryRow(on(`SELECT id FROM rastrillo_outbox
		WHERE kind = 'receipt' AND [key] = 'first' FOR UPDATE`)).
		Scan(new(int64))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := box.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if first := rowOf(t, database, "first"); first.State != "queued" ||
		rowOf(t, database, "second").State != "sent" {
		t.Fatalf("while it was locked, first = %+v", first)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	drain(t, box)
	if state := rowOf(t, database, "first").State; state != "sent" {
		t.Errorf("once it was free, first is %s", state)
	}
}

// A change to the table holds up the read of the next row. The lease is
// for the send, and must not be spent on that.
func TestALeaseBeginsWithTheRow(t *testing.T) {
	onServer(t)
	t.Run("the read waits", func(t *testing.T) { waitForTable(t, "") })
	// SHARE lets a claim lock the row, and holds up its update.
	t.Run("the update waits", func(t *testing.T) {
		if servertest.Server() == dialect.MySQL {
			t.Skip("MySQL's lock of a table stops the read first")
		}
		waitForTable(t, " IN SHARE MODE")
	})
	t.Run("the commit waits", func(t *testing.T) {
		if servertest.Server() == dialect.MySQL {
			t.Skip("MySQL has no trigger that runs at the commit")
		}
		waitForTable(t, atCommit)
	})
}

// atCommit has a claim wait only when it commits.
const atCommit = " IN ACCESS SHARE MODE; SELECT pg_advisory_xact_lock(42)"

const waitAtCommit = `CREATE FUNCTION wait() RETURNS trigger
	LANGUAGE plpgsql AS $$ BEGIN
		PERFORM pg_advisory_xact_lock(42); RETURN NULL; END $$;
	CREATE CONSTRAINT TRIGGER wait AFTER UPDATE ON rastrillo_outbox
	DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION wait()`

func waitForTable(t *testing.T, mode string) {
	box, database, clk := newBox(t)
	if mode == atCommit {
		if _, err := database.Writer().Exec(waitAtCommit); err != nil {
			t.Fatal(err)
		}
	}
	begun, release := make(chan struct{}), make(chan struct{})
	add(t, box, Register(box, receiptKind(
		func(context.Context, Item[order]) error {
			close(begun)
			<-release
			return nil
		})), "o7", order{7})
	conn, err := database.Writer().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	lock, unlock := `LOCK TABLES rastrillo_outbox WRITE`, `UNLOCK TABLES`
	waiting := `SELECT COUNT(*) FROM information_schema.processlist
		WHERE state = 'Waiting for table metadata lock'
		AND db = DATABASE()`
	if box.on == dialect.Postgres {
		lock, unlock = `BEGIN; LOCK TABLE rastrillo_outbox`+mode, `COMMIT`
		waiting = `SELECT COUNT(*) FROM pg_locks WHERE NOT granted
			AND database = (SELECT oid FROM pg_database
				WHERE datname = current_database())`
	}
	if _, err := conn.ExecContext(t.Context(), lock); err != nil {
		t.Fatal(err)
	}
	began := clk.Now()
	drained := make(chan error, 1)
	go func() {
		_, _, err := box.claimDue(context.Background(), nil)
		drained <- err
	}()
	end := time.Now().Add(20 * time.Second)
	for count := 0; count == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the claim never waited")
		}
		err := conn.QueryRowContext(t.Context(), waiting).Scan(&count)
		if err != nil {
			t.Fatal(err)
		}
	}
	clk.Advance(5 * time.Minute)
	if _, err := conn.ExecContext(t.Context(), unlock); err != nil {
		t.Fatal(err)
	}
	if err := <-drained; err != nil {
		t.Fatal(err)
	}
	least := began.Add(5 * time.Minute).Unix()
	if lease := rowOf(t, database, "o7").Lease; lease <= least {
		t.Errorf("the lease had ended %ds before the row was claimed",
			least-lease)
	}
}

// A person's retry that could not begin leaves the item for them.
func TestARetryThatIsTooSlowLeavesTheItemHeld(t *testing.T) {
	onServer(t)
	box, database, clk := newBox(t)
	add(t, box, Register(box, receiptKind(func(
		context.Context, Item[order]) error {
		return Uncertain(errors.New("no answer"))
	})), "o7", order{7})
	drain(t, box)
	before := rowOf(t, database, "o7")
	box.now = func() time.Time {
		clk.Advance(time.Minute)
		return clk.Now()
	}
	_, claimed, err := box.claimHeld(t.Context(), 1, 90)
	if after := rowOf(t, database, "o7"); claimed || err == nil ||
		after != before || before.State != "held" {
		t.Errorf("claimed = %v, %v, and the row went from %+v to %+v",
			claimed, err, before, after)
	}
}

// A database may be slow for good. Then a send has less time to spare, and
// goes ahead while it has enough; it must neither wait for a quick answer
// that never comes nor start with too little.
func TestASlowDatabaseIsNotWaitedForForever(t *testing.T) {
	onServer(t)
	for name, test := range map[string]struct {
		slow time.Duration
		sent bool
	}{"slow": {16 * time.Second, true}, "too slow": {time.Minute, false},
		// What is left would do to send it, but not to save that it was.
		"just too slow": {28 * time.Second, false}} {
		t.Run(name, func(t *testing.T) {
			box, database, clk := newBox(t)
			add(t, box, Register(box, receiptKind(
				(&recorder{}).send)), "o7", order{7})
			box.now = func() time.Time {
				clk.Advance(test.slow)
				return clk.Now()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			_, claimed, err := box.claimDue(ctx, nil)
			if claimed != test.sent || test.sent != (err == nil) ||
				ctx.Err() != nil {
				t.Fatalf("claimed = %v, %v, %v", claimed, err, ctx.Err())
			}
			row := rowOf(t, database, "o7")
			left := row.Lease - clk.Now().Unix()
			if test.sent && left < seconds(time.Minute+leaseMargin/6) {
				t.Errorf("the send has only %d seconds", left)
			}
			if !test.sent && (row.State != "queued" || row.Attempts != 0) {
				t.Errorf("it was never sent, and is %s after %d attempts",
					row.State, row.Attempts)
			}
		})
	}
}

// The last new lease counts too, if the database was quick again for it.
func TestTheLastRenewalIsEnough(t *testing.T) {
	onServer(t)
	box, _, clk := newBox(t)
	add(t, box, Register(box, receiptKind(
		(&recorder{}).send)), "o7", order{7})
	// One reading for the claim, then two for each lease that is short: how
	// much is left of it, and when the next begins.
	readings := 0
	box.now = func() time.Time {
		readings++
		if readings <= 9 {
			clk.Advance(time.Minute)
		}
		return clk.Now()
	}
	_, claimed, err := box.claimDue(t.Context(), nil)
	if err != nil || !claimed {
		t.Errorf("claimed = %t, %v after %d readings", claimed, err,
			readings)
	}
}

// Something of the app's own on the table may stop the update, and then
// the row was not claimed.
func TestARowThatIsNotClaimedIsNotSent(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	if box.on == dialect.MySQL {
		t.Skip("MySQL has no trigger that drops an update")
	}
	rec := &recorder{}
	add(t, box, Register(box, receiptKind(rec.send)), "o7", order{7})
	_, err := database.Writer().Exec(`CREATE FUNCTION keep() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
		CREATE TRIGGER keep BEFORE UPDATE ON rastrillo_outbox
		FOR EACH ROW EXECUTE FUNCTION keep()`)
	if err != nil {
		t.Fatal(err)
	}
	if err := box.Drain(t.Context()); err == nil {
		t.Error("the drain does not say that it claimed nothing")
	}
	if calls := rec.calls(); len(calls) != 0 {
		t.Errorf("it was sent all the same: %v", calls)
	}
}

// Apps add the same items at once, as part of larger changes. At READ
// COMMITTED none of those may fail for it when the keys are new.
//
// When they have just been deleted, MySQL ends some once in a long while.
// We think that those that wait for the old row are left with locks on what
// is near it as MySQL clears it away. They can run again.
func TestTheSameKeysAtOnce(t *testing.T) {
	onServer(t)
	for name, again := range map[string]bool{"new": false, "deleted": true} {
		t.Run(name, func(t *testing.T) {
			box, database, _ := newBox(t)
			queue := Register(box, receiptKind((&recorder{}).send))
			for round := range 40 {
				keys := []string{"a", "b", "c"}
				if !again {
					for at := range keys {
						keys[at] = fmt.Sprintf("%d%s", round, keys[at])
					}
				}
				made := atOnce(t, database.Writer(), queue, again, keys)
				if slices.Sort(made); made[len(made)-1] != 3 ||
					made[len(made)-2] != 0 {
					t.Fatalf("round %d: they made %v, want all 3 by one",
						round, made)
				}
				_, err := database.Writer().Exec(
					`DELETE FROM rastrillo_outbox`)
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// atOnce has 12 enqueue all the keys, and reports how many each made.
func atOnce(
	t *testing.T, pool *sql.DB, queue *Queue[order], again bool,
	keys []string,
) []int {
	var group sync.WaitGroup
	made := make([]int, 12)
	for writer := range made {
		group.Go(func() {
			for {
				made[writer] = 0
				err := enqueueAll(t.Context(), pool, queue, &made[writer],
					keys...)
				if again && dialect.Retryable(err) {
					continue
				}
				if err != nil {
					t.Error(err)
				}
				return
			}
		})
	}
	group.Wait()
	return made
}

func enqueueAll(
	ctx context.Context, pool *sql.DB, queue *Queue[order], made *int,
	keys ...string,
) error {
	tx, err := pool.BeginTx(ctx,
		&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range keys {
		created, err := queue.EnqueueTx(ctx, tx, key, order{1})
		if err != nil {
			return errors.Join(fmt.Errorf("enqueue %s", key), err)
		}
		if created {
			*made++
		}
	}
	return tx.Commit()
}

// Two that enqueue the same keys in opposite orders can each hold what the
// other wants. The one the database ends can run again, whole.
func TestEnqueuesInOppositeOrdersCanBeRetried(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind((&recorder{}).send))
	if _, err := database.Writer().Exec(
		`CREATE TABLE changes (id INT)`); err != nil {
		t.Fatal(err)
	}
	var first sync.WaitGroup // until each has its first key
	first.Add(2)
	run := func(change int, keys []string, meet func()) error {
		tx, err := database.Writer().BeginTx(t.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.Exec(fmt.Sprintf(
			`INSERT INTO changes VALUES (%d)`, change))
		for _, key := range keys {
			if err == nil {
				_, err = queue.EnqueueTx(t.Context(), tx, key, order{3})
				meet()
			}
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	var ended atomic.Int32
	var both sync.WaitGroup
	for index, keys := range [][]string{{"a", "b"}, {"b", "a"}} {
		both.Go(func() {
			err := run(index, keys, sync.OnceFunc(func() {
				first.Done()
				first.Wait()
			}))
			for dialect.Retryable(err) {
				ended.Add(1)
				err = run(index, keys, func() {})
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	var changes, items int
	err := database.Writer().QueryRow(`SELECT (SELECT COUNT(*) FROM changes),
		(SELECT COUNT(*) FROM rastrillo_outbox)`).Scan(&changes, &items)
	if err != nil || ended.Load() == 0 || changes != 2 || items != 2 {
		t.Errorf("%d ended, leaving %d changes and %d items, %v; want "+
			"some, 2 and 2", ended.Load(), changes, items, err)
	}
}

// A key that was only about to be there, or is there no more, must not
// pass for one that is: nothing would be sent.
func TestARepeatedKeyIsReallyThere(t *testing.T) {
	onServer(t)
	for name, level := range map[string]sql.IsolationLevel{
		"uncommitted": sql.LevelReadUncommitted,
		"committed":   sql.LevelReadCommitted,
		"repeatable":  sql.LevelRepeatableRead,
	} {
		t.Run(name, func(t *testing.T) {
			box, database, _ := newBox(t)
			queue := Register(box, receiptKind((&recorder{}).send))
			first, err := database.Writer().BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Rollback()
			if _, err = queue.EnqueueTx(
				t.Context(), first, "a", order{1}); err != nil {
				t.Fatal(err)
			}
			second, err := database.Writer().BeginTx(t.Context(),
				&sql.TxOptions{Isolation: level})
			if err != nil {
				t.Fatal(err)
			}
			defer second.Rollback()
			made := make(chan bool, 1)
			go func() {
				created, err := queue.EnqueueTx(
					t.Context(), second, "a", order{2})
				if err != nil {
					t.Error(err)
				}
				made <- created
			}()
			servertest.Waiting(t, database.Writer(), 1,
				func() bool { return len(made) > 0 })
			if err := first.Rollback(); err != nil {
				t.Fatal(err)
			}
			if !<-made {
				t.Error("it says that the key was there already")
			}
			if err := second.Commit(); err != nil {
				t.Fatal(err)
			}
			var payload string
			err = database.Reader().QueryRow(
				`SELECT payload FROM rastrillo_outbox`).Scan(&payload)
			if err != nil || payload != `{"OrderID":2}` {
				t.Errorf("the payload is %s, %v, want the second's",
					payload, err)
			}
		})
	}
}

// Under MySQL's usual isolation a transaction goes on seeing rows that
// have been deleted since it began.
func TestARepeatedKeyIsStillThere(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	if box.on == dialect.Postgres {
		t.Skip("Postgres ends such a transaction")
	}
	queue := Register(box, receiptKind((&recorder{}).send))
	add(t, box, queue, "a", order{1})
	tx, err := database.Writer().BeginTx(t.Context(),
		&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var rows int
	err = tx.QueryRow(`SELECT COUNT(*) FROM rastrillo_outbox`).Scan(&rows)
	if err != nil || rows != 1 {
		t.Fatal(rows, err)
	}
	_, err = database.Writer().Exec(`DELETE FROM rastrillo_outbox`)
	if err != nil {
		t.Fatal(err)
	}
	created, err := queue.EnqueueTx(t.Context(), tx, "a", order{2})
	if err != nil || !created {
		t.Errorf("created = %t, %v, want a new item", created, err)
	}
}

// Under MySQL's usual isolation, writing over a row that is there locks
// the end of the table, where every new row goes.
func TestARepeatedKeyHoldsUpNobody(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind((&recorder{}).send))
	add(t, box, queue, "a", order{1})
	tx, err := database.Writer().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	created, err := queue.EnqueueTx(t.Context(), tx, "a", order{1})
	if err != nil || created {
		t.Fatalf("a repeated key: created = %t, %v", created, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	other, err := database.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	if _, err := queue.EnqueueTx(ctx, other, "b", order{2}); err != nil {
		t.Errorf("another key had to wait: %v", err)
	}
}

// A transaction that began to read before someone added the key cannot
// see it, and still adds no second one.
func TestAKeyAddedSinceIsThere(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	if box.on == dialect.Postgres {
		t.Skip("Postgres ends such a transaction")
	}
	queue := Register(box, receiptKind((&recorder{}).send))
	tx, err := database.Writer().BeginTx(t.Context(),
		&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const read = `SELECT COUNT(*) FROM rastrillo_outbox`
	var before, after int
	if err := tx.QueryRow(read).Scan(&before); err != nil {
		t.Fatal(err)
	}
	add(t, box, queue, "a", order{1})
	if err := tx.QueryRow(read).Scan(&after); err != nil || after != 0 {
		t.Fatalf("it sees %d, %v", after, err)
	}
	created, err := queue.EnqueueTx(t.Context(), tx, "a", order{2})
	if err != nil || created {
		t.Errorf("created = %t, %v, want the one there is", created, err)
	}
	if err := tx.Commit(); err != nil || count(t, database) != 1 {
		t.Errorf("%d items, %v", count(t, database), err)
	}
}

// A row may go from being sent to waiting again while somebody asks when the
// next one is due, and is one or the other throughout.
func TestARowIsDueWhicheverWayItGoes(t *testing.T) {
	onServer(t)
	box, database, clk := newBox(t)
	add(t, box, Register(box, receiptKind((&recorder{}).send)), "a", order{1})
	due := clk.Now().Add(time.Hour).Unix()
	var turns atomic.Int64
	move := func(ctx context.Context) error {
		// What a state does not go by is another time.
		state, at, until := "queued", due, due+7
		if turns.Load()%2 == 1 {
			state, at, until = "sending", due-7, due
		}
		result, err := database.Writer().ExecContext(ctx, on(`UPDATE
			rastrillo_outbox SET state = ?, due_at = ?, lease_until = ?`),
			state, at, until)
		if err != nil {
			return err
		}
		if moved, err := result.RowsAffected(); err != nil || moved != 1 {
			return fmt.Errorf("moved %d, %w", moved, err)
		}
		turns.Add(1)
		return nil
	}
	for range 2 { // each state by itself first
		if err := move(t.Context()); err != nil {
			t.Fatal(err)
		}
		next, err := box.earliest(t.Context(), clk.Now(), 0)
		if err != nil || next.Unix() != due {
			t.Fatalf("%v is due, %v", next, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var group sync.WaitGroup
	defer group.Wait()
	defer cancel()
	group.Go(func() {
		for ctx.Err() == nil {
			if err := move(ctx); err != nil && ctx.Err() == nil {
				t.Error(err)
				return
			}
		}
	})
	asked := 0
	for ctx.Err() == nil {
		next, err := box.earliest(ctx, clk.Now(), 0)
		if err == nil && next.Unix() != due {
			t.Fatalf("%v was due when asked for the %dth time", next, asked)
		}
		if err == nil {
			asked++
		} else if ctx.Err() == nil {
			t.Fatal(err)
		}
	}
	if asked < 20 || turns.Load() < 20 {
		t.Errorf("asked %d times as it moved %d times", asked, turns.Load())
	}
}
