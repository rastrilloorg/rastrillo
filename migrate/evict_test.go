package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"testing"

	"modernc.org/sqlite"
)

// brittle opens connections on which some statements report an error, after
// they have run if ran is set, as the driver does for a context that ends
// just then.
type brittle struct {
	statements []string
	ran        bool
	failure    error
	// cancel ends the context when the statement has run. The driver then
	// reports that instead of the success, if it was given that context.
	cancel context.CancelFunc
}

func (rig brittle) Driver() driver.Driver { return &sqlite.Driver{} }

func (rig brittle) Connect(context.Context) (driver.Conn, error) {
	conn, err := rig.Driver().Open(":memory:?_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)")
	return brittleConn{conn, rig}, err
}

type brittleConn struct {
	driver.Conn
	rig brittle
}

func (conn brittleConn) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (result driver.Result, err error) {
	fails := slices.Contains(conn.rig.statements, query)
	if !fails || conn.rig.ran {
		result, err = conn.Conn.(driver.ExecerContext).
			ExecContext(ctx, query, args)
	}
	if fails && conn.rig.cancel != nil && err == nil {
		conn.rig.cancel()
		return result, ctx.Err()
	}
	if fails {
		return nil, conn.rig.failure
	}
	return result, err
}

func (conn brittleConn) QueryContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Rows, error) {
	return conn.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

// A connection that keeps a wait of 0, or a setting of a migration, must
// not go back to the app, whatever went wrong first.
func TestAConnectionThatCannotBePutBackIsClosed(t *testing.T) {
	failure := errors.New("the driver's own")
	for name, test := range map[string]struct {
		rig       brittle
		migration string
	}{
		"cancelled while the wait is turned off": {
			brittle{[]string{"PRAGMA busy_timeout = 0"}, true,
				context.Canceled, nil},
			raceInit},
		"wait not put back": {
			brittle{[]string{"PRAGMA busy_timeout = 5000"}, false,
				failure, nil},
			raceInit},
		"lock not taken and wait not put back": {
			brittle{[]string{LedgerDDL, "PRAGMA busy_timeout = 5000"},
				false, failure, nil},
			raceInit},
		"setting not put back": {
			brittle{[]string{"PRAGMA recursive_triggers = 0"}, false,
				failure, nil},
			"PRAGMA recursive_triggers = ON; CREATE TABLE broken;"},
	} {
		t.Run(name, func(t *testing.T) {
			writer := sql.OpenDB(test.rig)
			defer writer.Close()
			writer.SetMaxOpenConns(1)
			_, err := Apply(t.Context(), Pool(writer), set("app",
				Migration{ID: "0001_first", SQL: test.migration}))
			if err == nil {
				t.Error("no error")
			}
			var waits, triggers int
			if err := writer.QueryRow(`SELECT timeout, recursive_triggers
				FROM pragma_busy_timeout, pragma_recursive_triggers`).
				Scan(&waits, &triggers); err != nil {
				t.Fatal(err)
			}
			if waits != 5000 || triggers != 0 {
				t.Errorf("the app goes on with busy_timeout %d and "+
					"recursive_triggers %d, want 5000 and 0", waits, triggers)
			}
		})
	}
}

// A transaction that nobody knows of holds the write lock until the app
// stops, and SQLite ignores "foreign_keys = ON" in it.
func TestACancelledLockLeavesNoTransactionOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := sql.OpenDB(brittle{statements: []string{"BEGIN IMMEDIATE"},
		ran: true, cancel: cancel})
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	// With tables and a ledger, so that the first BEGIN IMMEDIATE is the
	// migration's.
	if _, err := writer.Exec("CREATE TABLE other (n); " + LedgerDDL +
		"INSERT INTO rastrillo_migrations VALUES ('app/0000', '', '')",
	); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(ctx, Pool(writer), set("app",
		Migration{ID: "0001_rebuild", SQL: rebuildOther}))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Apply: %v, want the cancellation", err)
	}
	var keys int
	if err := writer.QueryRow("PRAGMA foreign_keys").Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != 1 {
		t.Errorf("foreign_keys %d, want 1", keys)
	}
	if _, err := writer.Exec("BEGIN; ROLLBACK"); err != nil {
		t.Errorf("the app's next transaction: %v", err)
	}
}
