package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// onServers runs test on each server's empty database.
func onServers(
	t *testing.T,
	test func(t *testing.T, database *sql.DB, on dialect.Dialect),
) {
	t.Helper()
	if os.Getenv("RASTRILLO_TEST_MYSQL") == "" &&
		os.Getenv("RASTRILLO_TEST_POSTGRES") == "" {
		t.Skip("no server; run make database-<server>")
	}
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, err := dialect.Of(database)
		if err != nil {
			t.Fatal(err)
		}
		test(t, database, on)
	})
}

// files makes a set the way a package does: its own SQLite files, and
// the same ones for each server.
func files(namespace string, bodies ...string) *migrate.Set {
	made := fstest.MapFS{}
	for index, body := range bodies {
		for _, directory := range []string{"", "mysql/", "postgres/"} {
			name := fmt.Sprintf("migrations/%s%04d_step.sql", directory,
				index+1)
			made[name] = &fstest.MapFile{Data: []byte(body)}
		}
	}
	return migrate.MustFromFS(made, namespace)
}

// appFiles makes a set the way an app does: one list, for On to say whose.
func appFiles(namespace string, bodies ...string) *migrate.Set {
	made := fstest.MapFS{}
	for index, body := range bodies {
		name := fmt.Sprintf("migrations/%04d_step.sql", index+1)
		made[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return migrate.MustFromFS(made, namespace)
}

func apply(
	t *testing.T, database *sql.DB, set *migrate.Set,
) migrate.Result {
	t.Helper()
	result, err := migrate.Apply(context.Background(),
		migrate.Pool(database), set)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func ask[T any](t *testing.T, database *sql.DB, query string) (got T) {
	t.Helper()
	if err := database.QueryRow(query).Scan(&got); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return got
}

const people = `CREATE TABLE people (id INT PRIMARY KEY,
	name VARCHAR(40) NOT NULL);`

func TestServersApplyEachMigrationOnce(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		set := files("app", people,
			`INSERT INTO people VALUES (1, 'a;b'); -- one; two
			INSERT INTO people VALUES (2, 'it''s');`)
		result := apply(t, database, set)
		want := []string{"app/0001_step", "app/0002_step"}
		if !slices.Equal(result.Applied, want) {
			t.Errorf("Applied = %v, want %v", result.Applied, want)
		}
		result = apply(t, database, set)
		if len(result.Applied) != 0 || result.Skipped != 2 {
			t.Errorf("the second run gave %+v", result)
		}
		got := ask[string](t, database,
			`SELECT name FROM people WHERE id = 1`)
		if got != "a;b" || ask[int](t, database,
			`SELECT COUNT(*) FROM people`) != 2 {
			t.Errorf("people has %q first, or not 2 rows", got)
		}
		if rows := ask[int](t, database,
			`SELECT COUNT(*) FROM rastrillo_locks`); rows != 256 {
			t.Errorf("rastrillo_locks has %d rows, want 256", rows)
		}
	})
}

func TestServersRefuseAnEditedMigration(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		insert := `INSERT INTO people VALUES (1, 'New  York');`
		apply(t, database, files("app", people+insert))
		for _, edited := range []string{people + insert + " -- changed",
			people + strings.Replace(insert, "  ", " ", 1)} {
			_, err := migrate.Apply(context.Background(),
				migrate.Pool(database), files("app", edited))
			if err == nil ||
				!strings.Contains(err.Error(), "app/0001_step") {
				t.Errorf("err = %v, want one naming app/0001_step", err)
			}
		}
		// Git may write a file's lines another way on another machine.
		apply(t, database, files("app", strings.ReplaceAll(
			people+insert, "\n", "\r\n")))
	})
}

func TestServersIgnoreTablesOfAnotherApp(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		if _, err := database.Exec(
			`CREATE TABLE sessions (id INT PRIMARY KEY)`); err != nil {
			t.Fatal(err)
		}
		set := appFiles("app", people).On(on).Declare(migrate.Data{
			Name: "people", Key: []string{"id"}, Kind: migrate.Shared})
		result := apply(t, database, set)
		if len(result.Applied) != 1 || result.Adopted ||
			len(result.Problems) != 0 {
			t.Errorf("result = %+v, want one migration and no problem",
				result)
		}
	})
}

func TestTwoInstancesMigrateOnce(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		set := files("app", people, `INSERT INTO people VALUES (1, 'a');`,
			`ALTER TABLE people ADD COLUMN age INT;`,
			`UPDATE people SET age = 1 + COALESCE(age, 0);`)
		var group sync.WaitGroup
		var lock sync.Mutex
		var applied []string
		for range 5 {
			group.Go(func() {
				result, err := migrate.Apply(context.Background(),
					migrate.Pool(database), set)
				if err != nil {
					t.Error(err)
				}
				lock.Lock()
				defer lock.Unlock()
				applied = append(applied, result.Applied...)
			})
		}
		group.Wait()
		if len(applied) != 4 {
			t.Errorf("five instances applied %v between them", applied)
		}
		if age := ask[int](t, database,
			`SELECT age FROM people`); age != 1 {
			t.Errorf("age = %d, so the update ran %d times", age, age)
		}
	})
}

func TestServersNeedAPackagesFiles(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		only := migrate.MustFromFS(fstest.MapFS{
			"migrations/0001_a.sql": {Data: []byte(people)}}, "old")
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), migrate.Merge(files("app",
				`CREATE TABLE first (id INT);`), only))
		if err == nil || !strings.Contains(err.Error(), `"old"`) ||
			!strings.Contains(err.Error(), on.String()) {
			t.Errorf("err = %v, want one naming old and %s", err, on)
		}
		if tables(t, database, on, "first") {
			t.Error("the rest of the set ran before the refusal")
		}
	})
}

func tables(
	t *testing.T, database *sql.DB, on dialect.Dialect, name string,
) bool {
	t.Helper()
	schema := "DATABASE()"
	if on == dialect.Postgres {
		schema = "current_schema()"
	}
	return ask[int](t, database, `SELECT COUNT(*) FROM
		information_schema.tables WHERE table_schema = `+schema+`
		AND table_name = '`+name+`'`) == 1
}

func TestAnAppsOwnFilesAreForItsDatabase(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		app := migrate.MustFromFS(fstest.MapFS{
			"migrations/0001_a.sql": {Data: []byte(people)}}, "app").
			On(on).Declare(migrate.Data{Name: "people",
			Key: []string{"id"}, Kind: migrate.Shared}).
			Add(migrate.Migration{ID: "0002_go",
				Fn: func(ctx context.Context, tx migrate.Tx) error {
					_, err := tx.ExecContext(ctx,
						`INSERT INTO people VALUES (7, 'go')`)
					return err
				}})
		merged := migrate.Merge(files("package",
			`CREATE TABLE rastrillo_other (id INT PRIMARY KEY);`), app)
		result := apply(t, database, merged)
		if len(result.Applied) != 3 {
			t.Errorf("Applied = %v", result.Applied)
		}
		if len(result.Problems) != 1 ||
			result.Problems[0].Table != "rastrillo_other" {
			t.Errorf("Problems = %+v, want one, about rastrillo_other",
				result.Problems)
		}
		if ask[string](t, database, `SELECT name FROM people`) != "go" {
			t.Error("the Go migration did not run")
		}
	})
}

func TestAFailureKeepsWhatWasDoneAndGoesOn(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		insert := `INSERT INTO people VALUES (1, 'a');`
		bad := files("app", people+insert+`INSERT INTO nowhere VALUES (1);`)
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), bad)
		if err == nil || !strings.Contains(err.Error(), "app/0001_step") {
			t.Fatalf("err = %v, want one naming app/0001_step", err)
		}
		if on == dialect.Postgres && tables(t, database, on, "people") {
			t.Error("Postgres kept half a migration")
		}
		// The next release mends the statement that failed.
		apply(t, database, files("app", people+insert+
			`INSERT INTO people VALUES (2, 'b');`))
		if rows := ask[int](t, database,
			`SELECT COUNT(*) FROM people`); rows != 2 {
			t.Errorf("people has %d rows, want 2", rows)
		}
	})
}

func TestAGoMigrationIsUndoneWhenItFails(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		set := func(fail bool) *migrate.Set {
			return appFiles("app", people).On(on).Add(migrate.Migration{
				ID: "0002_go",
				Fn: func(ctx context.Context, tx migrate.Tx) error {
					_, err := tx.ExecContext(ctx,
						`INSERT INTO people VALUES (1, 'a')`)
					if err == nil && fail {
						err = context.DeadlineExceeded
					}
					return err
				}})
		}
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), set(true))
		if err == nil {
			t.Fatal("no error")
		}
		apply(t, database, set(false))
		if rows := ask[int](t, database,
			`SELECT COUNT(*) FROM people`); rows != 1 {
			t.Errorf("people has %d rows, want 1", rows)
		}
	})
}

// A temporary table hides the real one from whoever has its connection.
func TestAMigrationGetsAConnectionOfItsOwn(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		database.SetMaxOpenConns(1)
		insert := `INSERT INTO people VALUES (1, 'a')`
		apply(t, database, files("app", people+insert))
		for _, query := range []string{
			strings.Replace(people, "TABLE", "TEMPORARY TABLE", 1), insert,
		} {
			if _, err := database.Exec(query); err != nil {
				t.Fatal(err)
			}
		}
		apply(t, database, files("app", people+insert,
			`UPDATE people SET name = 'b'`))
		database.SetMaxIdleConns(0) // which ends the temporary table
		if name := ask[string](t, database,
			`SELECT name FROM people`); name != "b" {
			t.Errorf("name = %s, so another table was changed", name)
		}
	})
}

// MySQL undoes a transaction that it ends for a deadlock, and saves each
// later statement on its own.
func TestAGoMigrationEndsWithItsTransaction(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		collide := servertest.Deadlock(t, database)
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), files("app").On(on).Add(
				migrate.Migration{ID: "0001_go",
					Fn: func(ctx context.Context, tx migrate.Tx) error {
						_ = collide(ctx, tx)
						_, _ = tx.ExecContext(ctx,
							`INSERT INTO deadlock_notes VALUES (1)`)
						return nil
					}}))
		if err == nil {
			t.Error("the migration counts as applied")
		}
		if rows := ask[int](t, database,
			`SELECT COUNT(*) FROM deadlock_notes`); rows != 0 {
			t.Error("what came after the deadlock was saved")
		}
	})
}

// No table on a server has the rowid that SQLite gives most of its own.
func TestServersHaveNoRowid(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		set := appFiles("app", people).On(on).Declare(migrate.Data{
			Name: "people", Kind: migrate.System, Key: []string{"rowid"},
			NotAudited: "a test"})
		problems := fmt.Sprint(apply(t, database, set).Problems)
		if !strings.Contains(problems, "rowid does not exist") {
			t.Errorf("Problems = %s, want one about rowid", problems)
		}
	})
}

func TestSQLiteRefusesAServersSet(t *testing.T) {
	for _, on := range []dialect.Dialect{dialect.MySQL, dialect.Postgres} {
		database := servertest.OpenSQLite(t)
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), migrate.Merge(
				migrate.MustFromFS(fstest.MapFS{
					"migrations/0001_a.sql": {Data: []byte(people)}},
					"lib"),
				migrate.MustFromFS(fstest.MapFS{
					"migrations/0001_a.sql": {Data: []byte(
						`CREATE TABLE mine (id INT)`)}}, "app").On(on)))
		if err == nil || !strings.Contains(err.Error(), `"app"`) {
			t.Errorf("%s: err = %v, want one naming app", on, err)
		}
	}
}

// Whoever waits for a connection gets the one that is given back, as it is.
func TestAMigrationDoesNotWaitForAnAppsConnection(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		database.SetMaxOpenConns(1)
		insert := `INSERT INTO people VALUES (1, 'a')`
		apply(t, database, files("app", people+insert))
		conn, err := database.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{
			strings.Replace(people, "TABLE", "TEMPORARY TABLE", 1), insert,
		} {
			if _, err := conn.ExecContext(ctx, query); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		go func() {
			_, err := migrate.Apply(ctx, migrate.Pool(database),
				files("app", people+insert, `UPDATE people SET name = 'b'`))
			done <- err
		}()
		for len(done) == 0 && database.Stats().WaitCount == 0 {
			time.Sleep(time.Millisecond)
		}
		conn.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		// The temporary table is still on the app's own connection.
		database.SetMaxIdleConns(0)
		if name := ask[string](t, database,
			`SELECT name FROM people`); name != "b" {
			t.Errorf("name = %s, so another table was changed", name)
		}
	})
}

// A file that has become empty, or a Go migration of the same name, is not
// what ran.
func TestServersKnowWhatKindOfMigrationRan(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		nothing := func(context.Context, migrate.Tx) error { return nil }
		apply(t, database, files("app", people))
		inGo := files("app").On(on).Add(
			migrate.Migration{ID: "0001_step", Fn: nothing})
		for name, set := range map[string]*migrate.Set{
			"empty": files("app", ""), "in Go": inGo,
			"empty and new": files("other", ""),
		} {
			_, err := migrate.Apply(t.Context(), migrate.Pool(database), set)
			if err == nil || !strings.Contains(err.Error(), "0001_step") {
				t.Errorf("%s: err = %v, want one naming 0001_step", name, err)
			}
		}
	})
}

func TestServersRefuseAnEmptyFileForAGoMigration(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		apply(t, database, files("app").On(on).Add(migrate.Migration{
			ID: "0001_step",
			Fn: func(context.Context, migrate.Tx) error { return nil }}))
		_, err := migrate.Apply(t.Context(), migrate.Pool(database),
			files("app", ""))
		if err == nil || !strings.Contains(err.Error(), "0001_step") {
			t.Errorf("err = %v, want one naming 0001_step", err)
		}
	})
}

// The ledger on MySQL holds 200 characters, and nothing may run before that
// is known.
func TestServersRefuseAnIDTheyCannotHold(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		for _, id := range []string{strings.Repeat("a", 197), "a\x00",
			"a\xff"} {
			ran := false
			fn := func(context.Context, migrate.Tx) error {
				ran = true
				return nil
			}
			_, err := migrate.Apply(t.Context(), migrate.Pool(database),
				files("app").On(on).Add(migrate.Migration{ID: "1", Fn: fn}).
					Add(migrate.Migration{ID: id, Fn: fn}))
			if err == nil || ran || !strings.Contains(err.Error(), "200") {
				t.Errorf("%.5q: ran = %v, %v, want one about 200", id, ran,
					err)
			}
		}
	})
}

// Were both allowed, a new database would run the function and an old one
// would have run the SQL.
func TestServersRefuseAMigrationOfTwoKinds(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		apply(t, database, files("app", people))
		_, err := migrate.Apply(t.Context(), migrate.Pool(database),
			files("app").On(on).Add(migrate.Migration{ID: "0001_step",
				SQL: people, Fn: func(context.Context, migrate.Tx) error {
					return nil
				}}))
		if err == nil || !strings.Contains(err.Error(), "0001_step") {
			t.Errorf("err = %v, want one naming 0001_step", err)
		}
	})
}

// Git may write a file's lines another way on another machine, and what
// the file stores must be the same.
func TestServersReadLinesTheSameWay(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		apply(t, database, files("app", strings.ReplaceAll(people+
			`INSERT INTO people VALUES (1, 'New
York');`, "\n", "\r\n")))
		if name := ask[string](t, database,
			`SELECT name FROM people`); name != "New\nYork" {
			t.Errorf("name = %q", name)
		}
	})
}

// A migration that hands on the error of a row it was refused.
func TestARefusalSaysWhyWhenItIsReturned(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		_, err := migrate.Apply(t.Context(), migrate.Pool(database),
			files("app").On(on).Add(migrate.Migration{ID: "0001_go",
				Fn: func(ctx context.Context, tx migrate.Tx) error {
					return tx.QueryRowContext(ctx, `COMMIT`).Scan(new(int))
				}}))
		if err == nil || errors.Is(err, context.Canceled) ||
			!strings.Contains(err.Error(), "a migration") &&
				!strings.Contains(err.Error(), "a Go migration") {
			t.Errorf("err = %v, want the reason", err)
		}
	})
}

// A server can stop answering when all is done but giving back the lock,
// or half way through saying so, and an app that starts must not wait for
// it for ever.
func TestALockThatCannotBeGivenBackHoldsUpNobody(t *testing.T) {
	servertest.Patience(t, 200*time.Millisecond)
	answer := make(chan struct{})
	defer close(answer)
	for _, last := range []int{0, 4} {
		dsn, ok := servertest.Address(t)
		if !ok {
			t.Skip("SQLite has no such lock")
		}
		dsn, wire := servertest.Through(t, dsn)
		database := throughWire(t, dsn)
		set := files("app").On(servertest.Server()).Add(migrate.Migration{
			ID: "0001_last", Fn: func(context.Context, migrate.Tx) error {
				wire.HoldLast(`release_lock|advisory_unlock`, last,
					func() { <-answer })
				return nil
			}})
		done := make(chan migrate.Result, 1)
		go func() {
			result, err := migrate.Apply(t.Context(),
				migrate.Pool(database), set)
			if err != nil {
				t.Error(err)
			}
			done <- result
		}()
		select {
		case result := <-done:
			if wire.Held() != 1 || len(result.Applied) != 1 ||
				len(result.Problems) != 1 ||
				!strings.Contains(result.Problems[0].Message, "lock") {
				t.Errorf("%+v, want it applied and one problem", result)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("it is still waiting for the last %d bytes", last)
		}
		if again := apply(t, database, set); again.Skipped != 1 {
			t.Errorf("the next one: %+v", again)
		}
	}
}

func throughWire(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	open := postgrespool.Open
	if servertest.Server() == dialect.MySQL {
		open = mysqlpool.Open
	}
	database, err := open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// A pooler can give the statements of one connection to several, and the
// lock then protects nothing.
func TestALockThatWasLostIsAProblem(t *testing.T) {
	database := servertest.OpenMySQL(t)
	result := apply(t, database, files("app").On(dialect.MySQL).Add(
		migrate.Migration{ID: "0001_loses", Fn: func(
			ctx context.Context, tx migrate.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT RELEASE_ALL_LOCKS()`).Scan(new(int))
		}}))
	if len(result.Problems) != 1 ||
		!strings.Contains(result.Problems[0].Message, "lock") {
		t.Errorf("Problems = %+v, want one about the lock", result.Problems)
	}
}

// A type can hold names and values, whose case counts, and no default is
// not an empty one.
func TestReadOnKeepsTypesAndDefaults(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		kind, want := `ENUM('draft','Sent')`, `enum('draft','Sent')`
		if on == dialect.Postgres {
			kind, want = `"Kind"`, `"Kind"`
			if _, err := database.Exec(
				`CREATE TYPE "Kind" AS ENUM ('draft')`); err != nil {
				t.Fatal(err)
			}
		}
		_, err := database.Exec(`CREATE TABLE posts (kind ` + kind + `,
			missing VARCHAR(9), blank VARCHAR(9) DEFAULT '',
			made VARCHAR(9) DEFAULT 'It''s')`)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := migrate.ReadOn(t.Context(), database, on)
		if err != nil || len(snap.Tables) != 1 {
			t.Fatalf("%+v, %v", snap, err)
		}
		columns := snap.Tables[0].Columns
		if columns[0].Type != want {
			t.Errorf("the type is %s, want %s", columns[0].Type, want)
		}
		if columns[1].Default != "" ||
			!strings.HasPrefix(columns[2].Default, "''") ||
			!strings.Contains(columns[3].Default, "s'") {
			t.Errorf("the defaults are %q, %q and %q", columns[1].Default,
				columns[2].Default, columns[3].Default)
		}
	})
}
