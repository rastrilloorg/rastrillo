package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

func TestPostgresMigrationsStayInTheirTransaction(t *testing.T) {
	database := servertest.OpenPostgres(t)
	for _, ending := range []string{
		`COMMIT`, `ROLLBACK`, `end`, `/* a */ Abort`, `BEGIN; COMMIT`,
		`PREPARE TRANSACTION 'a'`, `SELECT $$;$$; COMMIT`,
		`SELECT E'\'; '; COMMIT`, "-- a\rCOMMIT",
		`SELECT E'it''s\'; '; COMMIT`, `/* /* */ ; */ COMMIT AND CHAIN`,
		"SELECT E'a'\n 'b\\''; COMMIT",
		"SELECT E'a' -- c\n -- d\n 'b\\''; COMMIT",
	} {
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), files("app", people+ending+
				`; INSERT INTO people VALUES (1, 'a')`))
		if err == nil || !strings.Contains(err.Error(), "transaction") {
			t.Errorf("%s: err = %v, want a refusal", ending, err)
		}
		if there := ask[bool](t, database,
			`SELECT to_regclass('people') IS NOT NULL`); there {
			t.Fatalf("%s: a statement ran before the refusal", ending)
		}
	}
	for _, ending := range []string{`COMMIT`, "-- a\rCOMMIT"} {
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), files("app").On(dialect.Postgres).Add(
				migrate.Migration{ID: "0001_go",
					Fn: func(ctx context.Context, tx migrate.Tx) error {
						_, err := tx.ExecContext(ctx, people+ending)
						return err
					}}))
		if err == nil || !strings.Contains(err.Error(), "transaction") {
			t.Errorf("Go, %q: err = %v, want a refusal", ending, err)
		}
		if there := ask[bool](t, database,
			`SELECT to_regclass('people') IS NOT NULL`); there {
			t.Fatalf("Go, %q: what it wrote was kept", ending)
		}
	}
}

// Whatever the reading of a file misses, the server is given one statement
// at a time, and refuses two.
func TestPostgresNeverRunsTwoStatementsAtOnce(t *testing.T) {
	database := servertest.OpenPostgres(t)
	const hides = `SELECT 'a\'' ; COMMIT; --'`
	for name, set := range map[string]*migrate.Set{
		"a file": files("app", people+
			`SET standard_conforming_strings = off;`+hides),
		"Exec": goes(func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.ExecContext(ctx, hides)
			return err
		}),
		"Exec, with a value": goes(
			func(ctx context.Context, tx migrate.Tx) error {
				_, err := tx.ExecContext(ctx, hides, 1)
				return err
			}),
		"Query": goes(func(ctx context.Context, tx migrate.Tx) error {
			rows, err := tx.QueryContext(ctx, hides)
			if err == nil {
				rows.Close()
			}
			return err
		}),
		"QueryRow": goes(func(ctx context.Context, tx migrate.Tx) error {
			_ = tx.QueryRowContext(ctx, hides)
			return nil
		}),
	} {
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), set)
		if err == nil || !strings.Contains(err.Error(), "multiple") {
			t.Errorf("%s: err = %v, want the server's refusal", name, err)
		}
		if tables(t, database, dialect.Postgres, "people") {
			t.Fatalf("%s: what came before was kept", name)
		}
	}
}

// goes makes a table, has strings read the old way, and then does run.
func goes(run func(context.Context, migrate.Tx) error) *migrate.Set {
	return files("app").On(dialect.Postgres).Add(migrate.Migration{
		ID: "0001_go",
		Fn: func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.ExecContext(ctx, people+
				`SET standard_conforming_strings = off`)
			if err != nil {
				return err
			}
			return run(ctx, tx)
		}})
}

// These can drop a write of Rastrillo's without an error.
func TestPostgresRefusesWhatDropsWrites(t *testing.T) {
	database := servertest.OpenPostgres(t)
	set := files("app", `CREATE TABLE rastrillo_things (id INT);`)
	apply(t, database, set)
	_, err := database.Exec(`CREATE FUNCTION keep() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
		CREATE TRIGGER fine AFTER INSERT ON rastrillo_things
		FOR EACH ROW EXECUTE FUNCTION keep();
		CREATE TABLE mine (id INT);
		CREATE TRIGGER fine BEFORE INSERT ON mine
		FOR EACH ROW EXECUTE FUNCTION keep()`)
	if err != nil {
		t.Fatal(err)
	}
	apply(t, database, set)
	for made, undo := range map[string]string{
		`CREATE TRIGGER bad BEFORE DELETE ON rastrillo_things FOR EACH ROW
			EXECUTE FUNCTION keep()`: `DROP TRIGGER bad ON rastrillo_things`,
		`CREATE RULE bad AS ON DELETE TO rastrillo_things
			DO INSTEAD NOTHING`: `DROP RULE bad ON rastrillo_things`,
	} {
		if _, err := database.Exec(made); err != nil {
			t.Fatal(err)
		}
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), set)
		if err == nil || !strings.Contains(err.Error(), "rastrillo_things") {
			t.Errorf("%s: err = %v, want one naming the table", made, err)
		}
		if _, err := database.Exec(undo); err != nil {
			t.Fatal(err)
		}
	}
	apply(t, database, set)
}

// A temporary table hides the real one of its name.
func TestPostgresTemporaryTablesEndWithTheirMigration(t *testing.T) {
	database := servertest.OpenPostgres(t)
	apply(t, database, files("app", people+
		`INSERT INTO people VALUES (1, 'a');`,
		`CREATE TEMPORARY TABLE people AS SELECT * FROM people;
		CREATE TEMPORARY TABLE rastrillo_migrations
			(id TEXT, applied_at TEXT, checksum TEXT);`,
		`UPDATE people SET name = 'b';`))
	if name := ask[string](t, database,
		`SELECT name FROM people`); name != "b" {
		t.Errorf("name = %s, want what the last migration wrote", name)
	}
	if rows := ask[int](t, database,
		`SELECT COUNT(*) FROM rastrillo_migrations`); rows != 3 {
		t.Errorf("%d migrations are recorded, want 3", rows)
	}
}

func TestPostgresTakesFunctionsWhole(t *testing.T) {
	database := servertest.OpenPostgres(t)
	apply(t, database, files("app", people+`
		CREATE FUNCTION one() RETURNS int LANGUAGE SQL BEGIN ATOMIC
			SELECT CASE WHEN true THEN 1 END; SELECT 1; END;
		CREATE FUNCTION two() RETURNS int LANGUAGE plpgsql AS $body$
			BEGIN RETURN 2; END; $body$;
		INSERT INTO people VALUES (one(), 'COMMIT;'), (two(), 'b');`))
	if rows := ask[int](t, database,
		`SELECT COUNT(*) FROM people`); rows != 2 {
		t.Errorf("people has %d rows, want 2", rows)
	}
}

func TestPostgresSettingsEndWithTheirMigration(t *testing.T) {
	database := servertest.OpenPostgres(t)
	database.SetMaxOpenConns(1)
	apply(t, database, files("app",
		`SET TIME ZONE 'Asia/Tokyo'; SET search_path TO nowhere;`,
		people+`INSERT INTO people VALUES (1, current_setting('TimeZone'))`))
	for _, query := range []string{
		`SELECT name FROM people`, `SELECT current_setting('TimeZone')`,
	} {
		if zone := ask[string](t, database, query); zone != "UTC" {
			t.Errorf("%s = %q, want UTC", query, zone)
		}
	}
}

func TestPostgresKeysLeaveOutIncludedColumns(t *testing.T) {
	database := servertest.OpenPostgres(t)
	_, err := database.Exec(`CREATE TABLE a (id INT, b INT, c INT,
		PRIMARY KEY (id) INCLUDE (b));
		CREATE INDEX a_c ON a (c) INCLUDE (b)`)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := migrate.ReadOn(context.Background(), database,
		dialect.Postgres)
	if err != nil {
		t.Fatal(err)
	}
	table := snap.Tables[0]
	if table.Columns[1].PK != 0 {
		t.Error("b is read as part of the primary key")
	}
	if got := table.Indexes[0].Columns; len(got) != 1 || got[0] != "c" {
		t.Errorf("a_c is read as an index of %v", got)
	}
}

// An app may choose its schema in a hook, and another app may have the
// usual one, with a ledger of its own there.
func TestPostgresKeepsToTheSchemaAHookChose(t *testing.T) {
	database := servertest.OpenPostgres(t)
	apply(t, database, files("other", people))
	config, err := pgx.ParseConfig(servertest.Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	config.Database = ask[string](t, database, `SELECT current_database()`)
	config.AfterConnect = func(ctx context.Context, conn *pgconn.PgConn) error {
		return conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS mine;
			SET search_path = 'mine'`).Close()
	}
	mine, err := postgrespool.OpenConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer mine.Close()
	insert := `INSERT INTO people VALUES (1, 'a');`
	for range 2 {
		apply(t, mine, files("app", people+insert,
			`SET search_path = 'public';`,
			`UPDATE people SET id = id + 1;`))
	}
	if id := ask[int](t, mine, `SELECT id FROM mine.people`); id != 2 {
		t.Errorf("id = %d, want 2", id)
	}
	for schema, want := range map[string]int{"mine": 3, "public": 1} {
		if rows := ask[int](t, database, `SELECT COUNT(*) FROM `+schema+
			`.rastrillo_migrations`); rows != want {
			t.Errorf("%s has %d migrations, want %d", schema, rows, want)
		}
	}
}

// What drops writes may come with a migration too.
func TestPostgresRefusesWhatAMigrationMadeToDropWrites(t *testing.T) {
	database := servertest.OpenPostgres(t)
	_, err := migrate.Apply(t.Context(), migrate.Pool(database), files("app",
		`CREATE FUNCTION keep() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN RETURN NULL; END $$;
		CREATE TRIGGER keep BEFORE DELETE ON rastrillo_locks
		FOR EACH ROW EXECUTE FUNCTION keep()`))
	if err == nil || !strings.Contains(err.Error(), "rastrillo_locks") {
		t.Errorf("err = %v, want one naming rastrillo_locks", err)
	}
}

// A migration whose row was dropped would run again at the next boot.
func TestPostgresNeedsTheLedgersRow(t *testing.T) {
	database := servertest.OpenPostgres(t)
	_, err := migrate.Apply(t.Context(), migrate.Pool(database),
		files("app", people+`CREATE RULE keep AS ON INSERT
			TO rastrillo_migrations DO INSTEAD NOTHING`))
	if err == nil || !strings.Contains(err.Error(), "the ledger") {
		t.Errorf("err = %v, want one about the ledger", err)
	}
	if there := ask[int](t, database,
		`SELECT count(to_regclass('people'))`); there != 0 {
		t.Error("the migration was kept all the same")
	}
}

// A login's own schema comes first as soon as there is one, on every
// connection, and the ledger is not in it.
func TestPostgresRefusesToMoveFromItsSchema(t *testing.T) {
	database := servertest.OpenPostgres(t)
	insert := `INSERT INTO people VALUES (1, 'a');`
	apply(t, database, files("app", people+insert))
	for range 2 {
		_, err := migrate.Apply(t.Context(), migrate.Pool(database),
			files("app", people+insert, `DO $$ BEGIN EXECUTE
				'CREATE SCHEMA IF NOT EXISTS ' || quote_ident(current_user);
				END $$;
				UPDATE public.people SET id = id + 1`))
		if err == nil || !strings.Contains(err.Error(), "public") {
			t.Errorf("err = %v, want one naming public", err)
		}
	}
	if id := ask[int](t, database, `SELECT id FROM people`); id != 1 {
		t.Errorf("id = %d, want 1, as it was", id)
	}
}

// What a login starts with counts from its next connection on.
func TestPostgresRefusesAnotherStart(t *testing.T) {
	database := servertest.OpenPostgres(t)
	insert := `INSERT INTO people VALUES (1, 'a');`
	apply(t, database, files("app", people+insert))
	for _, change := range []string{
		`ALTER ROLE CURRENT_USER IN DATABASE %I SET search_path = sales`,
		`ALTER DATABASE %I SET search_path = sales, public`} {
		for range 2 {
			_, err := migrate.Apply(t.Context(), migrate.Pool(database),
				files("app", people+insert, `CREATE SCHEMA sales;
					DO $$ BEGIN EXECUTE format('`+change+`',
						current_database()); END $$;
					UPDATE public.people SET id = id + 1`))
			if err == nil || !strings.Contains(err.Error(), "public") {
				t.Errorf("%s: err = %v, want one naming public", change, err)
			}
		}
		if id := ask[int](t, database,
			`SELECT id FROM public.people`); id != 1 {
			t.Errorf("%s: id = %d, want 1, as it was", change, id)
		}
	}
}

// The lock is lost with its connection, while a migration's transaction
// may still be about to commit. Its row is then not in the ledger yet.
func TestPostgresWaitsForAMigrationUnderWay(t *testing.T) {
	database := servertest.OpenPostgres(t)
	const key = 0x72617374726c70
	apply(t, database, files("app"))
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, locked := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, int64(key))
	_, err = tx.Exec(`INSERT INTO rastrillo_migrations
		VALUES ('app/0001_go', 'now', $1)`, migrate.ServerChecksum(""))
	if locked != nil || err != nil {
		t.Fatal(locked, err)
	}
	done := make(chan error, 1)
	set := files("app").On(dialect.Postgres).Add(migrate.Migration{
		ID: "0001_go", Fn: func(context.Context, migrate.Tx) error {
			t.Error("what was under way ran again")
			return nil
		}})
	go func() {
		result, err := migrate.Apply(t.Context(), migrate.Pool(database), set)
		if result.Skipped != 1 {
			t.Errorf("%d were skipped, want 1", result.Skipped)
		}
		done <- err
	}()
	servertest.Waiting(t, database, 1, func() bool { return len(done) > 0 })
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// And a migration's transaction has the lock that is waited for.
func TestPostgresMigrationsSayTheyAreUnderWay(t *testing.T) {
	database := servertest.OpenPostgres(t)
	apply(t, database, files("app").On(dialect.Postgres).Add(
		migrate.Migration{ID: "0001_go", Fn: func(
			ctx context.Context, _ migrate.Tx,
		) error {
			var got bool
			err := database.QueryRowContext(ctx,
				`SELECT pg_try_advisory_xact_lock($1)`,
				int64(0x72617374726c70)).Scan(&got)
			if got {
				t.Error("nothing says that a migration is under way")
			}
			return err
		}}))
}

// A schema's name may have capitals, and another may be the same but for
// them.
func TestPostgresKeepsToASchemaWithCapitals(t *testing.T) {
	const index = `CREATE INDEX people_name ON people (name)`
	database := servertest.OpenPostgres(t)
	_, err := database.Exec(`CREATE SCHEMA "Shop"; CREATE SCHEMA shop;
		CREATE TABLE shop.theirs (id INT);
		CREATE TABLE shop.people (id INT, name TEXT UNIQUE);
		DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path =
			"Shop"', current_database()); END $$`)
	if err != nil {
		t.Fatal(err)
	}
	apply(t, database, files("app", people+index))
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(),
		`SET search_path = "Shop"`); err != nil {
		t.Fatal(err)
	}
	snap, err := migrate.ReadOn(t.Context(), conn, dialect.Postgres)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, table := range snap.Tables {
		names = append(names, table.Name)
		if table.Name != "people" {
			continue
		}
		want := []migrate.Index{{Name: "people_name",
			Columns: []string{"name"}}}
		if !reflect.DeepEqual(table.Indexes, want) ||
			table.Columns[0].PK != 1 || table.Columns[1].PK != 0 {
			t.Errorf("people is %+v, want the index %+v", table, want)
		}
	}
	if got := strings.Join(names, " "); !strings.Contains(got, "people") ||
		strings.Contains(got, "theirs") {
		t.Errorf("the tables are %s", got)
	}
	_, err = conn.ExecContext(t.Context(), `CREATE RULE keep AS ON INSERT
		TO rastrillo_locks DO INSTEAD NOTHING`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = migrate.Apply(t.Context(), migrate.Pool(database),
		files("app", people+index))
	if err == nil || !strings.Contains(err.Error(), "rastrillo_locks") {
		t.Errorf("err = %v, want one about the rule", err)
	}
}

// Another app or release waits until all of a set has run.
func TestPostgresKeepsOthersOutUntilTheEnd(t *testing.T) {
	database := servertest.OpenPostgres(t)
	other := make(chan error, 1)
	first := func(context.Context, migrate.Tx) error {
		go func() {
			_, err := migrate.Apply(t.Context(), migrate.Pool(database),
				files("other", people))
			other <- err
		}()
		servertest.Waiting(t, database, 1,
			func() bool { return len(other) > 0 })
		return nil
	}
	second := func(ctx context.Context, tx migrate.Tx) error {
		time.Sleep(200 * time.Millisecond)
		var there int
		err := tx.QueryRowContext(ctx,
			`SELECT count(to_regclass('people'))`).Scan(&there)
		if there != 0 {
			t.Error("the other set ran in between")
		}
		return err
	}
	apply(t, database, files("app").On(dialect.Postgres).
		Add(migrate.Migration{ID: "0001_first", Fn: first}).
		Add(migrate.Migration{ID: "0002_second", Fn: second}))
	if err := <-other; err != nil {
		t.Error(err)
	}
}

// A backfill reads once for each row it changes, and may change the table
// it reads.
func TestAGoMigrationUsesItsStatementsAgain(t *testing.T) {
	database := servertest.OpenPostgres(t)
	var prepared, columns int
	apply(t, database, files("app").On(dialect.Postgres).Add(
		migrate.Migration{ID: "0001_fill", Fn: func(
			ctx context.Context, tx migrate.Tx) error {
			if _, err := tx.ExecContext(ctx, people); err != nil {
				return err
			}
			const all = `SELECT * FROM people`
			for range 50 {
				rows, err := tx.QueryContext(ctx, all)
				if err != nil {
					return err
				}
				rows.Close()
				_, err = tx.ExecContext(ctx,
					`UPDATE people SET name = $1`, "ada")
				_, again := tx.ExecContext(ctx,
					`UPDATE people SET name = 'grace'`)
				err = errors.Join(rows.Err(), err, again)
				if err != nil {
					return err
				}
			}
			prepared = migrate.Prepared(tx)
			_, err := tx.ExecContext(ctx,
				`ALTER TABLE people ADD COLUMN age INT`)
			if err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, all)
			if err != nil {
				return err
			}
			defer rows.Close()
			names, err := rows.Columns()
			columns = len(names)
			return errors.Join(err, rows.Err())
		}}))
	if prepared != 5 || columns != 3 {
		t.Errorf("it keeps %d statements, and sees %d columns", prepared,
			columns)
	}
}

// A name can mean another table once a migration has made one, however it
// did, and a statement prepared earlier would still write to the old one.
func TestAGoMigrationWritesToTheTableThereIsNow(t *testing.T) {
	const update = `UPDATE people SET name = $1`
	query := func(ctx context.Context, tx migrate.Tx, query string) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		rows.Next()
		return errors.Join(rows.Close(), rows.Err())
	}
	const into = `SELECT * INTO shop.people FROM public.people`
	for name, make := range map[string]func(
		context.Context, migrate.Tx) error{
		"Exec": func(ctx context.Context, tx migrate.Tx) error {
			_, err := tx.ExecContext(ctx, into)
			return err
		},
		"Query": func(ctx context.Context, tx migrate.Tx) error {
			return query(ctx, tx, into)
		},
		"Query of a schema change": func(
			ctx context.Context, tx migrate.Tx) error {
			return query(ctx, tx, `CREATE TABLE shop.people AS
				TABLE public.people`)
		},
		"Exec, with one of its own": func(
			ctx context.Context, tx migrate.Tx) error {
			_, own := tx.PrepareContext(ctx, update)
			_, err := tx.ExecContext(ctx, into)
			return errors.Join(own, err)
		},
	} {
		database := servertest.OpenPostgres(t)
		_, err := database.Exec(`CREATE SCHEMA shop;
			CREATE TABLE public.people (id INT, name TEXT);
			INSERT INTO public.people VALUES (1, 'old');
			DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path =
				shop, public', current_database()); END $$`)
		if err != nil {
			t.Fatal(err)
		}
		apply(t, database, files("app").On(dialect.Postgres).Add(
			migrate.Migration{ID: "0001_move", Fn: func(
				ctx context.Context, tx migrate.Tx) error {
				_, first := tx.ExecContext(ctx, update, "before")
				made := make(ctx, tx)
				_, second := tx.ExecContext(ctx, update, "after")
				return errors.Join(first, made, second)
			}}))
		got := ask[string](t, database, `SELECT (SELECT name FROM
			public.people) || ', ' || (SELECT name FROM shop.people)`)
		if !strings.HasSuffix(got, ", after") ||
			strings.HasPrefix(got, "after") {
			t.Errorf("%s: the two tables have %s", name, got)
		}
	}
}

// A statement that a migration prepared for itself stays open, and says
// nothing about the table as it is after a change.
func TestAGoMigrationSeesNewColumnsBesideItsOwnStatement(t *testing.T) {
	database := servertest.OpenPostgres(t)
	const all = `SELECT * FROM people`
	var columns []int
	apply(t, database, files("app").On(dialect.Postgres).Add(
		migrate.Migration{ID: "0001_people", SQL: people}).Add(
		migrate.Migration{ID: "0002_more", Fn: func(
			ctx context.Context, tx migrate.Tx) error {
			own, err := tx.PrepareContext(ctx, all)
			if err != nil {
				return err
			}
			defer own.Close()
			_, err = tx.ExecContext(ctx,
				`ALTER TABLE people ADD COLUMN age INT`)
			if err != nil {
				return err
			}
			again, err := tx.PrepareContext(ctx, all)
			if err != nil {
				return err
			}
			defer again.Close()
			for _, query := range []func() (*sql.Rows, error){
				func() (*sql.Rows, error) { return tx.QueryContext(ctx, all) },
				func() (*sql.Rows, error) { return again.QueryContext(ctx) },
			} {
				rows, err := query()
				if err != nil {
					return err
				}
				names, err := rows.Columns()
				columns = append(columns, len(names))
				err = errors.Join(err, rows.Close(), rows.Err())
				if err != nil {
					return err
				}
			}
			return nil
		}}))
	if !slices.Equal(columns, []int{3, 3}) {
		t.Errorf("columns = %v", columns)
	}
}

// Nothing says when such a statement runs, so nothing could be made ready
// again after it.
func TestAGoMigrationCannotPrepareASchemaChange(t *testing.T) {
	database := servertest.OpenPostgres(t)
	for _, query := range []string{`CREATE TABLE people (id INT)`,
		`SELECT 1 AS id INTO people`} {
		_, err := migrate.Apply(t.Context(), migrate.Pool(database),
			files("app").On(dialect.Postgres).Add(migrate.Migration{
				ID: "0001_make", Fn: func(
					ctx context.Context, tx migrate.Tx) error {
					stmt, err := tx.PrepareContext(ctx, query)
					if err != nil {
						return err
					}
					_, err = stmt.ExecContext(ctx)
					return err
				}}))
		if err == nil || !strings.Contains(err.Error(), "ExecContext") {
			t.Errorf("%s: err = %v, want what to use", query, err)
		}
	}
}

// A migration may go round more statements than are remembered.
func TestManyStatementsAreUsedAgain(t *testing.T) {
	database := servertest.OpenPostgres(t)
	const texts, rounds = 150, 30
	kept := 0
	apply(t, database, files("app").On(dialect.Postgres).Add(
		migrate.Migration{ID: "0001_fill", Fn: func(
			ctx context.Context, tx migrate.Tx) error {
			if _, err := tx.ExecContext(ctx, people); err != nil {
				return err
			}
			for range rounds {
				for each := range texts {
					_, err := tx.ExecContext(ctx, fmt.Sprintf(
						`UPDATE people SET name = 'n%d'`, each))
					if err != nil {
						return err
					}
				}
			}
			kept = migrate.Prepared(tx)
			return nil
		}}))
	if kept > texts*rounds/2 {
		t.Errorf("it keeps %d statements after %d", kept, texts*rounds)
	}
}

// How a statement ends is no part of it.
func TestAStatementIsKeptOnceHoweverItEnds(t *testing.T) {
	database := servertest.OpenPostgres(t)
	kept := 0
	apply(t, database, files("app").On(dialect.Postgres).Add(
		migrate.Migration{ID: "0001_fill", Fn: func(
			ctx context.Context, tx migrate.Tx) error {
			if _, err := tx.ExecContext(ctx, people); err != nil {
				return err
			}
			for range 50 {
				_, err := tx.ExecContext(ctx,
					"UPDATE people SET name = 'grace';\n-- done\n")
				if err != nil {
					return err
				}
			}
			kept = migrate.Prepared(tx)
			return nil
		}}))
	if kept > 4 {
		t.Errorf("it keeps %d statements", kept)
	}
}
