package dialect_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func exec(t *testing.T, database *sql.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// ready has the locks and two counters, a and b, at 0.
func ready(t *testing.T, database *sql.DB) dialect.Dialect {
	t.Helper()
	on, err := dialect.Of(database)
	if err != nil {
		t.Fatal(err)
	}
	// Twice, because every boot does it.
	for range 2 {
		err := dialect.CreateLocks(context.Background(), database, on)
		if err != nil {
			t.Fatal(err)
		}
	}
	exec(t, database,
		`CREATE TABLE counters (name VARCHAR(9) PRIMARY KEY, n INT)`,
		`INSERT INTO counters VALUES ('a', 0), ('b', 0)`)
	return on
}

func count(t *testing.T, database *sql.DB, name string) (total int) {
	t.Helper()
	err := database.QueryRow(`SELECT n FROM counters WHERE name = '` +
		name + `'`).Scan(&total)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

// addOne reads, waits and writes back, which loses counts whenever two
// run at once.
func addOne(ctx context.Context, on dialect.Dialect, tx dialect.Tx) error {
	var total int
	err := tx.QueryRowContext(ctx,
		`SELECT n FROM counters WHERE name = 'a'`).Scan(&total)
	if err != nil {
		return err
	}
	time.Sleep(time.Millisecond)
	_, err = tx.ExecContext(ctx, on.Bind(
		`UPDATE counters SET n = ? WHERE name = 'a'`), total+1)
	return err
}

func TestExclusiveRunsOneAtATime(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, ctx := ready(t, database), context.Background()
		var group sync.WaitGroup
		for index := range 30 {
			// Several names, in either order, must not deadlock.
			names := []string{"counter", "other"}
			if index%2 == 0 {
				names = []string{"other", "counter", "other"}
			}
			group.Go(func() {
				err := dialect.Exclusive(ctx, database, names,
					func(tx dialect.Tx) error { return addOne(ctx, on, tx) })
				if err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if total := count(t, database, "a"); total != 30 {
			t.Errorf("30 runs counted %d", total)
		}
	})
}

// named is a name for each of three locks, in the order they are taken.
func named() (names [3]string, last int) {
	for at, from := range []int{0, 100, 200} {
		for try := 0; names[at] == ""; try++ {
			name := fmt.Sprint("name ", try)
			if row := int(sha256.Sum256([]byte(name))[0]); row >= from &&
				row < from+50 {
				names[at], last = name, row
			}
		}
	}
	return names, last
}

// Two that share only the last of their locks wait for each other too.
func TestExclusiveTakesEveryLock(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, ctx := ready(t, database), context.Background()
		names, last := named()
		in, out := make(chan bool), make(chan bool)
		var group sync.WaitGroup
		group.Go(func() {
			err := dialect.Exclusive(ctx, database, []string{names[0],
				names[2]}, func(dialect.Tx) error {
				close(in)
				<-out
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
		<-in
		second := make(chan error, 1)
		go func() {
			second <- dialect.Exclusive(ctx, database, []string{names[2],
				names[1]}, func(dialect.Tx) error { return nil })
		}()
		select {
		case err := <-second:
			t.Errorf("the second did not wait, %v", err)
			close(out)
		case <-time.After(300 * time.Millisecond):
			close(out)
			if err := <-second; err != nil {
				t.Error(err)
			}
		}
		group.Wait()
		if on == dialect.SQLite {
			return // it has no table of locks
		}
		exec(t, database, fmt.Sprintf(
			`DELETE FROM rastrillo_locks WHERE id = %d`, last))
		err := dialect.Exclusive(ctx, database, []string{names[0], names[2]},
			func(dialect.Tx) error { return nil })
		if err == nil {
			t.Error("it ran without its second lock")
		}
	})
}

func TestExclusiveUndoesAFailure(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, ctx := ready(t, database), context.Background()
		failed := errors.New("no")
		err := dialect.Exclusive(ctx, database, []string{"x"},
			func(tx dialect.Tx) error {
				if err := addOne(ctx, on, tx); err != nil {
					return err
				}
				return failed
			})
		if !errors.Is(err, failed) {
			t.Errorf("err = %v, want fn's", err)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was swallowed")
				}
			}()
			dialect.Exclusive(ctx, database, []string{"x"},
				func(tx dialect.Tx) error {
					addOne(ctx, on, tx)
					panic("no")
				})
		}()
		if total := count(t, database, "a"); total != 0 {
			t.Errorf("a failed run left n = %d", total)
		}
		// Neither kept the lock, nor a transaction on the connection.
		err = dialect.Exclusive(ctx, database, []string{"x"},
			func(tx dialect.Tx) error { return addOne(ctx, on, tx) })
		if total := count(t, database, "a"); err != nil || total != 1 {
			t.Errorf("the next run: %v, n = %d", err, total)
		}
	})
}

func TestExclusiveTriesAgainAfterADeadlock(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		if on := ready(t, database); on == dialect.SQLite {
			t.Skip("one writer cannot deadlock")
		}
		// Two with different locks change the same rows in opposite
		// orders, which the database ends by failing one of them.
		ctx, both := context.Background(), make(chan struct{}, 2)
		var group sync.WaitGroup
		for _, order := range [][2]string{{"a", "b"}, {"b", "a"}} {
			group.Go(func() {
				tries := 0
				err := dialect.Exclusive(ctx, database,
					[]string{"lock " + order[0]},
					func(tx dialect.Tx) error {
						tries++
						for index, name := range order {
							_, err := tx.ExecContext(ctx, `UPDATE counters
								SET n = n + 1 WHERE name = '`+name+`'`)
							if err != nil {
								return err
							}
							if index == 0 && tries == 1 {
								both <- struct{}{}
								for len(both) < 2 {
									time.Sleep(time.Millisecond)
								}
							}
						}
						return nil
					})
				if err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		first, second := count(t, database, "a"), count(t, database, "b")
		if first != 2 || second != 2 {
			t.Errorf("a = %d, b = %d, want 2 and 2", first, second)
		}
	})
}

func TestExclusiveGivesUp(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, tries := ready(t, database), 0
		err := dialect.Exclusive(context.Background(), database,
			[]string{"x"}, func(dialect.Tx) error {
				tries++
				return state("40P01")
			})
		want := 4
		if on == dialect.SQLite {
			want = 1
		}
		if err == nil || tries != want {
			t.Errorf("%d tries, %v; want %d and the error", tries, err, want)
		}
	})
}

func TestExclusiveRefusesToRunWithoutItsLock(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		if on := ready(t, database); on == dialect.SQLite {
			t.Skip("SQLite has no table of locks")
		}
		exec(t, database, `DELETE FROM rastrillo_locks`)
		err := dialect.Exclusive(context.Background(), database,
			[]string{"x"}, func(dialect.Tx) error {
				t.Error("fn ran with no lock held")
				return nil
			})
		if err == nil {
			t.Error("no error")
		}
	})
}

func TestALostConnectionFreesTheLock(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, ctx := ready(t, database), context.Background()
		self, kill := `SELECT CONNECTION_ID()`, `KILL ?`
		switch on {
		case dialect.SQLite:
			t.Skip("SQLite has no connection to lose")
		case dialect.Postgres:
			self = `SELECT pg_backend_pid()`
			kill = `SELECT pg_terminate_backend(?)`
		}
		err := dialect.Exclusive(ctx, database, []string{"x"},
			func(tx dialect.Tx) error {
				var id int
				err := tx.QueryRowContext(ctx, self).Scan(&id)
				if err != nil {
					return err
				}
				_, err = database.ExecContext(ctx, on.Bind(kill), id)
				if err != nil {
					t.Error(err)
				}
				return addOne(ctx, on, tx)
			})
		if err == nil {
			t.Fatal("no error from a lost connection")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err = dialect.Exclusive(ctx, database, []string{"x"},
			func(tx dialect.Tx) error { return addOne(ctx, on, tx) })
		if total := count(t, database, "a"); err != nil || total != 1 {
			t.Errorf("the next run: %v, n = %d", err, total)
		}
	})
}

// through runs what changes rows another way, and as a caller may who
// looks at no errors.
type through struct {
	dialect.Tx
	run func(tx dialect.Tx, query string) error
}

func (tx through) ExecContext(
	_ context.Context, query string, _ ...any,
) (sql.Result, error) {
	return nil, tx.run(tx.Tx, query)
}

// ways are how the error that ends a transaction can come back.
var ways = map[string]func(tx dialect.Tx, query string) error{
	"at once": func(tx dialect.Tx, query string) error {
		_, err := tx.ExecContext(context.Background(), query)
		return err
	},
	"prepared": func(tx dialect.Tx, query string) error {
		stmt, err := tx.PrepareContext(context.Background(), query)
		if err != nil {
			return err
		}
		defer stmt.Close()
		_, err = stmt.Exec()
		return err
	},
	"among rows": func(tx dialect.Tx, query string) error {
		if strings.HasSuffix(query, "1") {
			_, err := tx.ExecContext(context.Background(), query)
			return err
		}
		// It has read the first row when it has to wait for the next.
		rows, err := tx.QueryContext(context.Background(),
			`SELECT id FROM deadlock_rows WHERE id > 0 ORDER BY id
			FOR UPDATE`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
		}
		return rows.Err()
	},
}

// MySQL goes on after it has ended a transaction, and would save each later
// statement on its own.
func TestNothingIsSavedAfterTheTransactionEnded(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("one writer has nobody to deadlock with")
	}
	for name, run := range ways {
		t.Run(name, func(t *testing.T) {
			for _, passOn := range []bool{false, true} {
				database := servertest.Open(t)
				ready(t, database)
				collide := servertest.Deadlock(t, database)
				runs := 0
				err := dialect.Exclusive(t.Context(), database, nil,
					func(tx dialect.Tx) error {
						runs++
						err := collide(t.Context(), through{tx, run})
						_, _ = tx.ExecContext(t.Context(),
							`INSERT INTO deadlock_notes VALUES (1)`)
						if passOn {
							return err
						}
						return nil
					})
				// An error that is passed on is tried again, and the second
				// time there is no deadlock.
				var notes, want int
				if passOn {
					want = 1
				}
				scanned := database.QueryRow(
					`SELECT COUNT(*) FROM deadlock_notes`).Scan(&notes)
				if (err == nil) != passOn || scanned != nil ||
					notes != want || runs != want+1 {
					t.Errorf("err = %v, %v, and %d notes, want %d, in "+
						"%d runs", err, scanned, notes, want, runs)
				}
			}
		})
	}
}

// The connection goes back as it was, or a later change of the app's would
// not be saved.
func TestExclusiveLeavesNothingOnItsConnection(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		ready(t, database)
		database.SetMaxOpenConns(1)
		for _, fails := range []error{nil, errors.New("no")} {
			err := dialect.Exclusive(t.Context(), database, nil,
				func(dialect.Tx) error { return fails })
			if !errors.Is(err, fails) {
				t.Error(err)
			}
			exec(t, database, `UPDATE counters SET n = n + 1`)
			database.SetMaxIdleConns(0) // which drops what is not saved
			database.SetMaxIdleConns(1)
		}
		if total := count(t, database, "a"); total != 2 {
			t.Errorf("n = %d, want 2", total)
		}
	})
}

// MySQL may end a transaction that waited too long for a lock, or only its
// statement, as the server is set. All the rest is saved or none of it.
func TestALockTimeoutLeavesNoHalves(t *testing.T) {
	if servertest.Server() != dialect.MySQL {
		t.Skip("only MySQL goes on after one")
	}
	database := servertest.OpenMySQL(t)
	ready(t, database)
	holder, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	_, err = holder.Exec(`UPDATE counters SET n = 9 WHERE name = 'a'`)
	if err != nil {
		t.Fatal(err)
	}
	err = dialect.Exclusive(t.Context(), database, []string{"x"},
		func(tx dialect.Tx) error {
			for _, query := range []string{
				`SET SESSION innodb_lock_wait_timeout = 1`,
				`UPDATE counters SET n = n + 1 WHERE name = 'b'`,
				`UPDATE counters SET n = n + 1 WHERE name = 'a'`,
				`INSERT INTO counters VALUES ('c', 1)`,
			} {
				_, _ = tx.ExecContext(t.Context(), query)
			}
			return nil
		})
	want := 0
	if err == nil {
		want = 2
	}
	var changed int
	scanned := database.QueryRow(`SELECT SUM(n) FROM counters`).
		Scan(&changed)
	if scanned != nil || changed != want {
		t.Errorf("err = %v, %v, and the counters add up to %d, want %d",
			err, scanned, changed, want)
	}
}

// The pool may have another isolation level, at which a second read would
// give what the first one did.
func TestExclusiveSeesWhatOthersCommit(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("nobody else writes meanwhile")
	}
	database := servertest.Open(t)
	on := ready(t, database)
	database.SetMaxOpenConns(1)
	stricter := `SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ`
	if on == dialect.Postgres {
		stricter = `SET default_transaction_isolation = 'repeatable read'`
	}
	if _, err := database.Exec(stricter); err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(2) // Exclusive gets the one that was set
	database.SetMaxIdleConns(2)
	const read = `SELECT n FROM counters WHERE name = 'a'`
	const add = `UPDATE counters SET n = n + 1 WHERE name = 'a'`
	var used int
	err := dialect.Exclusive(t.Context(), database, []string{"x"},
		func(tx dialect.Tx) error {
			var before, after int
			err := tx.QueryRowContext(t.Context(), whoAmI[on]).Scan(&used)
			if err != nil {
				return err
			}
			first := tx.QueryRowContext(t.Context(), read).Scan(&before)
			_, wrote := database.Exec(add)
			second := tx.QueryRowContext(t.Context(), read).Scan(&after)
			if after != before+1 {
				t.Errorf("it read %d and then %d", before, after)
			}
			return errors.Join(first, wrote, second)
		})
	if err != nil {
		t.Fatal(err)
	}
	if got := isolationOf(t, database, on, used); got != "repeatable read" {
		t.Errorf("the app's own transactions are at %s since", got)
	}
}

var whoAmI = map[dialect.Dialect]string{
	dialect.MySQL:    `SELECT CONNECTION_ID()`,
	dialect.Postgres: `SELECT pg_backend_pid()`,
}

// isolationOf is what a new transaction on the pool's connection id has.
func isolationOf(
	t *testing.T, database *sql.DB, on dialect.Dialect, id int,
) string {
	t.Helper()
	query := `SELECT lower(replace(@@transaction_isolation, '-', ' '))`
	if on == dialect.Postgres {
		query = `SELECT current_setting('transaction_isolation')`
	}
	for range 2 {
		conn, err := database.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close() // later, so that the next is the other one
		var is int
		var level string
		err = errors.Join(
			conn.QueryRowContext(t.Context(), whoAmI[on]).Scan(&is),
			conn.QueryRowContext(t.Context(), query).Scan(&level))
		if err != nil {
			t.Fatal(err)
		}
		if is == id {
			return level
		}
	}
	t.Fatal("the connection is gone")
	return ""
}
