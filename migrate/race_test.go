package migrate

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/db"
)

const raceInit = "CREATE TABLE notes (id INTEGER PRIMARY KEY);"

func openInstance(t *testing.T, path string) *db.DB {
	t.Helper()
	instance, err := db.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { instance.Close() })
	return instance
}

// loseTheRace puts two instances in the order the race needs, with no
// goroutine to time: the second reads the ledger while it is empty, the
// first then applies the whole of winner and commits, and only then does
// the second go for the write lock. checksum, unless it is "keep",
// replaces what the first recorded. It returns what the second did, and
// the error it gives when it is started again, after the first.
func loseTheRace(
	t *testing.T, winner, loser *Set, checksum string,
) (raced Result, racedErr, restartedErr error) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	first, second := openInstance(t, path), openInstance(t, path)

	conn, err := second.Writer().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, LedgerDDL); err != nil {
		t.Fatal(err)
	}
	stale, err := readLedger(ctx, conn)
	if err != nil || len(stale) != 0 {
		t.Fatalf("ledger before the race = %v, %v; want it empty", stale, err)
	}

	if _, err := Apply(ctx, first, winner); err != nil {
		t.Fatal(err)
	}
	if checksum != "keep" {
		if _, err := first.Writer().Exec(
			"UPDATE rastrillo_migrations SET checksum = ?", checksum,
		); err != nil {
			t.Fatal(err)
		}
	}

	writer := &runner{pool: second.Writer(), conn: conn}
	raced, racedErr = writer.runPending(ctx, loser.All(), stale, Result{})
	// The pool has one connection, so Apply below waits until it is back.
	if err := writer.conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, restartedErr = Apply(ctx, second, loser)
	return raced, racedErr, restartedErr
}

// An instance that loses the race must say what it says when it starts
// second: skipping in silence leaves it serving from a schema its own
// migration never made.
func TestLosingTheRaceToDifferentSQLRefusesAsALaterStartDoes(t *testing.T) {
	for _, test := range []struct{ name, winnerSQL, checksum string }{
		{"different SQL", "CREATE TABLE notes (body TEXT);", "keep"},
		{"the same SQL recorded with a blank checksum", raceInit, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			raced, racedErr, restartedErr := loseTheRace(t,
				set("notes", Migration{ID: "0001_init", SQL: test.winnerSQL}),
				set("notes",
					Migration{ID: "0001_init", SQL: raceInit},
					Migration{ID: "0002_more", SQL: "CREATE TABLE more (n);"}),
				test.checksum)
			if restartedErr == nil ||
				!strings.Contains(restartedErr.Error(), "notes/0001_init") {
				t.Fatalf("started second: %v, want a refusal naming the "+
					"migration", restartedErr)
			}
			if racedErr == nil {
				t.Fatalf("lost the race: no error and %+v, want: %v",
					raced, restartedErr)
			}
			if racedErr.Error() != restartedErr.Error() {
				t.Errorf("lost the race: %v\nstarted second: %v\n"+
					"want the same error", racedErr, restartedErr)
			}
			if len(raced.Applied) != 0 {
				t.Errorf("Applied = %v after a refusal", raced.Applied)
			}
		})
	}
}

// A Go migration has no SQL to compare, so its checksum never refuses.
func TestLosingTheRaceToTheSameMigrationSkipsIt(t *testing.T) {
	addNote := func(ctx context.Context, conn Tx) error {
		_, err := conn.ExecContext(ctx, "CREATE TABLE notes (id INTEGER)")
		return err
	}
	for _, test := range []struct {
		name          string
		winner, loser Migration
		checksum      string
	}{
		{"same SQL", Migration{SQL: raceInit}, Migration{SQL: raceInit},
			"keep"},
		{"reformatted SQL", Migration{SQL: raceInit},
			Migration{SQL: strings.ReplaceAll(raceInit, "(", "(\n  ")},
			"keep"},
		{"Go migration", Migration{Fn: addNote}, Migration{Fn: addNote}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.winner.ID, test.loser.ID = "0001_init", "0001_init"
			later := Migration{ID: "0002_more", SQL: "CREATE TABLE more (n);"}
			raced, err, restartedErr := loseTheRace(t,
				set("notes", test.winner), set("notes", test.loser, later),
				test.checksum)
			if err != nil || restartedErr != nil {
				t.Fatalf("lost the race: %v; started second: %v; want neither "+
					"to refuse", err, restartedErr)
			}
			if raced.Skipped != 1 || len(raced.Applied) != 1 ||
				raced.Applied[0] != "notes/0002_more" {
				t.Errorf("lost the race: %+v, want the first skipped and "+
					"notes/0002_more applied", raced)
			}
		})
	}
}
