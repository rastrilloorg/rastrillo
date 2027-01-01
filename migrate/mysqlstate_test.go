package migrate_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// openWith opens an empty database on connections with these settings.
func openWith(
	t *testing.T, params map[string]string, more ...func(*driver.Config),
) *sql.DB {
	t.Helper()
	return openAt(t, servertest.MySQL(t), params, more...)
}

func openAt(
	t *testing.T, dsn string, params map[string]string,
	more ...func(*driver.Config),
) *sql.DB {
	t.Helper()
	config, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.Params = params
	for _, change := range more {
		change(config)
	}
	database, err := mysqlpool.OpenConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestMySQLRenamesColumnsAndIndexes(t *testing.T) {
	database := servertest.OpenMySQL(t)
	apply(t, database, files("app", people+
		`CREATE INDEX named ON people (name);
		ALTER TABLE people RENAME COLUMN name TO full_name,
			RENAME INDEX named TO by_name, RENAME TO folk;`))
	if got := ask[string](t, database, `SELECT column_name FROM
		information_schema.statistics WHERE table_schema = DATABASE()
		AND table_name = 'folk' AND index_name = 'by_name'`,
	); got != "full_name" {
		t.Errorf("by_name is on %q", got)
	}
}

// Under these modes " starts a name, and a backslash is an ordinary character
// in text and to LIKE. A migration is read and run as the app means it.
func TestMySQLMigratesAsTheAppQuotes(t *testing.T) {
	const both = "ANSI,NO_BACKSLASH_ESCAPES"
	like := `UPDATE people SET name = 'yes' WHERE name LIKE `
	inGo := func(query string, args ...any) *migrate.Set {
		return files("app").On(mysql).Add(migrate.Migration{ID: "0002_go",
			Fn: func(ctx context.Context, tx migrate.Tx) error {
				_, err := tx.ExecContext(ctx, query, args...)
				return err
			}})
	}
	file := func(query string) *migrate.Set {
		return appFiles("other", query).On(mysql)
	}
	for name, test := range map[string]struct {
		set   *migrate.Set
		modes map[string]string
	}{
		"a name, in a file": {file(`UPDATE people SET name = "id"`),
			map[string]string{"": "id|id", "ANSI_QUOTES": "1|2",
				"NO_BACKSLASH_ESCAPES": "id|id", both: "1|2"}},
		"a name, in Go": {inGo(`UPDATE people SET name = "id"`),
			map[string]string{"": "id|id", "ANSI_QUOTES": "1|2"}},
		"a backslash, in a file": {
			file(`UPDATE people SET name = '\'; DELETE FROM people; -- ';`),
			map[string]string{both: "", "NO_BACKSLASH_ESCAPES": "",
				"": "'; DELETE FROM people; -- |'; DELETE FROM people; -- "}},
		"a backslash, in Go": {inGo(`UPDATE people SET name = 'a\tb'`),
			map[string]string{"": "a\tb|a\tb", both: `a\tb|a\tb`}},
		"a pattern, in a file": {file(like + `CONCAT('a', CHAR(92), '%')`),
			map[string]string{"": `a\b|yes`, both: "yes|a%"}},
		"a pattern, in Go": {inGo(like+`?`, `a\%`),
			map[string]string{"": `a\b|yes`, both: "yes|a%"}},
		"a schema": {file(`ALTER TABLE "people" ADD COLUMN "a;\" INT;
				UPDATE people SET name = "a;\" WHERE "a;\" IS NULL;`),
			map[string]string{both: "NULL"}},
	} {
		for mode, want := range test.modes {
			database := openWith(t, map[string]string{
				"sql_mode": "'" + mode + "'"})
			apply(t, database, files("first", `CREATE TABLE people (
				id INT PRIMARY KEY, name VARCHAR(40));`))
			_, err := database.Exec(
				`INSERT INTO people VALUES (1, ?), (2, ?)`, `a\b`, "a%")
			if err != nil {
				t.Fatal(err)
			}
			_, err = migrate.Apply(t.Context(), migrate.Pool(database),
				test.set)
			if err != nil {
				t.Errorf("%s under %q: %v", name, mode, err)
				continue
			}
			got := ask[string](t, database, `SELECT COALESCE(GROUP_CONCAT(
				name ORDER BY id SEPARATOR '|'), IF(COUNT(*), 'NULL', ''))
				FROM people`)
			if got != want {
				t.Errorf("%s under %q: the names are %q, want %q", name,
					mode, got, want)
			}
		}
	}
}

// What MySQL says of a table is another thing under another mode, so a schema
// statement that stopped is not taken for done because that has changed.
func TestMySQLDoesNotTakeAModeForAChange(t *testing.T) {
	set := files("app", people+`ALTER TABLE people ADD COLUMN age INT`)
	for _, modes := range [][2]string{{"", "ANSI_QUOTES"},
		{"", "NO_DIR_IN_CREATE"}, {"ANSI_QUOTES", "ANSI"},
		{"ANSI", "ANSI_QUOTES"}} {
		dsn := servertest.MySQL(t)
		in := func(mode string) *sql.DB {
			return openAt(t, dsn,
				map[string]string{"sql_mode": "'" + mode + "'"})
		}
		_, err := migrate.Apply(stopAt(3), migrate.Pool(in(modes[0])), set)
		if !errors.Is(err, errStop) {
			t.Fatalf("err = %v, want a stop before the change", err)
		}
		_, err = migrate.Apply(t.Context(), migrate.Pool(in(modes[1])), set)
		if err == nil || !strings.Contains(err.Error(), modes[1]) {
			t.Errorf("%q: err = %v, want a refusal", modes, err)
		}
		again := in(modes[0])
		if apply(t, again, set); !hasAge(t, again) {
			t.Errorf("%q: the change was taken for done", modes)
		}
	}
}

// The rest of a file must mean what its start did. Here, one statement is to
// delete what the one before it copied.
func TestMySQLFinishesAFileAsItBegan(t *testing.T) {
	const plain = "NO_BACKSLASH_ESCAPES"
	like := ` FROM documents WHERE path LIKE CONCAT('a', CHAR(92), '%');`
	divided := ` FROM documents WHERE path = CONCAT('a', 1 / 3);`
	type settings = map[string]string
	for name, test := range map[string]struct {
		which       string
		first, then settings
		moved       string
	}{
		"a mode goes": {like, settings{"sql_mode": "'" + plain + "'"},
			settings{"sql_mode": "''"}, `a\b`},
		"a mode comes": {like, settings{"sql_mode": "''"},
			settings{"sql_mode": "'" + plain + "'"}, `a%`},
		"another setting": {divided, settings{"div_precision_increment": "2"},
			settings{"div_precision_increment": "4"}, `a0.33`},
	} {
		dsn := servertest.MySQL(t)
		database := openAt(t, dsn, test.first)
		apply(t, database, files("first", `CREATE TABLE documents (
			path VARCHAR(40)); CREATE TABLE archive (path VARCHAR(40));`))
		_, err := database.Exec(
			`INSERT INTO documents VALUES (?), (?), (?), (?)`,
			`a\b`, "a%", "a0.33", "a0.3333")
		if err != nil {
			t.Fatal(err)
		}
		set := files("other", "INSERT INTO archive SELECT *"+test.which+
			"DELETE"+test.which)
		_, err = migrate.Apply(stopAt(4), migrate.Pool(database), set)
		if !errors.Is(err, errStop) {
			t.Fatalf("%s: err = %v, want a stop between the two", name, err)
		}
		_, err = migrate.Apply(t.Context(),
			migrate.Pool(openAt(t, dsn, test.then)), set)
		if err == nil || !strings.Contains(err.Error(), "settings") {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
		apply(t, openAt(t, dsn, test.first), set)
		got := ask[string](t, database, `SELECT CONCAT_WS('|',
			(SELECT GROUP_CONCAT(path) FROM archive),
			(SELECT COUNT(*) FROM documents), (SELECT COUNT(*) FROM documents
				JOIN archive USING (path)))`)
		if want := test.moved + "|3|0"; got != want {
			t.Errorf("%s: archived, left, both: %s, want %s", name, got, want)
		}
	}
}

// A file whose first statement failed has done nothing, so the next release
// may do anything about it, under any settings.
func TestMySQLForgetsAFileThatDidNothing(t *testing.T) {
	inGo := files("app").On(mysql).Add(migrate.Migration{ID: "0001_step",
		Fn: func(context.Context, migrate.Tx) error { return nil }})
	for name, next := range map[string]*migrate.Set{
		"corrected": files("app", people), "gone": files("app"),
		"another's": files("new", people), "in Go": inGo,
	} {
		dsn := servertest.MySQL(t)
		_, err := migrate.Apply(t.Context(),
			migrate.Pool(openAt(t, dsn, nil)),
			files("app", `ALTER TABLE nowhere ADD COLUMN age INT;`))
		if err == nil {
			t.Fatal("no error")
		}
		_, err = migrate.Apply(t.Context(), migrate.Pool(openAt(t, dsn,
			map[string]string{"sql_mode": "'ANSI'"})), next)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Rows in such a table stay changed when their transaction is undone.
func TestMySQLNeedsTablesThatCanBeUndone(t *testing.T) {
	database := servertest.OpenMySQL(t)
	_, err := database.Exec(`CREATE TABLE old (id INT) ENGINE = MyISAM`)
	if err != nil {
		t.Fatal(err)
	}
	pool, ctx := migrate.Pool(database), context.Background()
	for _, statement := range []string{
		`INSERT INTO old VALUES (1)`, `ALTER TABLE old ADD COLUMN a INT`,
	} {
		_, err := migrate.Apply(ctx, pool, files("app", statement))
		if err == nil || !strings.Contains(err.Error(), "InnoDB") {
			t.Errorf("%s: err = %v, want a refusal", statement, err)
		}
	}
	_, err = migrate.Apply(ctx, pool, files("app").On(mysql).Add(
		migrate.Migration{ID: "0001_go",
			Fn: func(ctx context.Context, tx migrate.Tx) error {
				_, err := tx.ExecContext(ctx,
					`INSERT INTO old VALUES (2)`)
				return err
			}}))
	if err == nil || !strings.Contains(err.Error(), "InnoDB") {
		t.Errorf("a Go migration: err = %v, want a refusal", err)
	}
	// All of a file is looked at before any of it runs.
	_, err = migrate.Apply(ctx, pool, files("app",
		people+`INSERT INTO old VALUES (1)`))
	if err == nil || !strings.Contains(err.Error(), "InnoDB") {
		t.Errorf("a second statement: err = %v, want a refusal", err)
	}
	if tables(t, database, mysql, "people") {
		t.Error("the first statement ran before the refusal")
	}
	if _, err := database.Exec(`ALTER TABLE old ENGINE = InnoDB`); err != nil {
		t.Fatal(err)
	}
	apply(t, database, files("app", `INSERT INTO old VALUES (3);`))
	if rows := ask[int](t, database,
		`SELECT COUNT(*) FROM old`); rows != 1 {
		t.Errorf("old has %d rows, want 1", rows)
	}
}

// halfDone leaves the app's first migration after its first statement.
func halfDone(t *testing.T) *sql.DB {
	t.Helper()
	database := servertest.OpenMySQL(t)
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		files("app", people+`INSERT INTO nowhere VALUES (1);`))
	if err == nil {
		t.Fatal("no error")
	}
	return database
}

func TestMySQLWillNotLeaveAMigrationHalfDone(t *testing.T) {
	ran := false
	goes := migrate.Migration{ID: "0001_step",
		Fn: func(context.Context, migrate.Tx) error {
			ran = true
			return nil
		}}
	renamed := migrate.Migration{ID: "0001_other", SQL: people}
	for name, set := range map[string]*migrate.Set{
		"gone":           files("app").On(mysql).Add(renamed),
		"now written Go": files("app").On(mysql).Add(goes),
		"gone with its namespace": files("another",
			`CREATE TABLE b (id INT);`),
	} {
		database := halfDone(t)
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), set)
		if err == nil || !strings.Contains(err.Error(), "app/0001_step") {
			t.Errorf("%s: err = %v, want one naming it", name, err)
		}
	}
	if ran {
		t.Error("the Go migration ran on what the SQL one left")
	}
}

// stopAt has a migration's process end at a checkpoint, counted from 1.
func stopAt(point int) context.Context {
	passed := 0
	return migrate.WithPause(context.Background(), func() error {
		if passed++; passed == point {
			return errStop
		}
		return nil
	})
}

const aged = `ALTER TABLE people ADD COLUMN age INT;`

func hasAge(t *testing.T, database *sql.DB) bool {
	t.Helper()
	return ask[int](t, database, `SELECT COUNT(*) FROM
		information_schema.columns WHERE table_schema = DATABASE()
		AND table_name = 'people' AND column_name = 'age'`) == 1
}

// How a connection shows a table is no sign that the table changed.
func TestMySQLTellsTablesApartWhateverTheSettings(t *testing.T) {
	dsn := servertest.MySQL(t)
	first := openAt(t, dsn, nil)
	set := files("app", people+aged)
	_, err := migrate.Apply(stopAt(3), migrate.Pool(first), set)
	if !errors.Is(err, errStop) || hasAge(t, first) {
		t.Fatalf("err = %v, want a stop before the change", err)
	}
	second := openAt(t, dsn, map[string]string{
		"sql_quote_show_create": "0", "show_create_table_verbosity": "1"})
	apply(t, second, set)
	if !hasAge(t, second) {
		t.Error("the change was taken for done")
	}
}

func TestMySQLAsksWhenTheServerShowsTablesAnotherWay(t *testing.T) {
	database := servertest.OpenMySQL(t)
	set := files("app", people+aged)
	pool := migrate.Pool(database)
	if _, err := migrate.Apply(stopAt(3), pool, set); !errors.Is(
		err, errStop) {
		t.Fatal(err)
	}
	_, err := database.Exec(`UPDATE rastrillo_migration_steps
		SET shown_by = 'version=8.0.17'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = migrate.Apply(context.Background(), pool, set)
	if err == nil || !strings.Contains(err.Error(), "version=8.0.17") {
		t.Errorf("err = %v, want one that says what it stopped on", err)
	}
}

// Another migration may change the same table, so what stopped goes first.
func TestMySQLFinishesWhatStoppedFirst(t *testing.T) {
	database := servertest.OpenMySQL(t)
	set := files("app", people+aged)
	_, err := migrate.Apply(stopAt(3), migrate.Pool(database), set)
	if !errors.Is(err, errStop) || hasAge(t, database) {
		t.Fatalf("err = %v, want a stop before the change", err)
	}
	if pending := ask[int](t, database, `SELECT COUNT(*)
		FROM rastrillo_migration_steps
		WHERE next_sum <> '' AND before_sum <> ''`); pending != 1 {
		t.Fatalf("%d statements are pending, want one", pending)
	}
	apply(t, database, migrate.Merge(files("new",
		`ALTER TABLE people ADD COLUMN size INT;`), set))
	if !hasAge(t, database) {
		t.Error("the change was taken for done")
	}
	if sized := ask[int](t, database, `SELECT COUNT(*)
		FROM information_schema.columns WHERE table_schema = DATABASE()
		AND table_name = 'people' AND column_name = 'size'`); sized != 1 {
		t.Error("the other change was not made")
	}
}

// Nothing runs if a file that has run was edited, for what comes after may
// have been written for the edited one.
func TestAnEditedMigrationStopsWhatIsBeforeIt(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, err := dialect.Of(database)
		if err != nil {
			t.Fatal(err)
		}
		if on == dialect.SQLite {
			return // it goes in order, as it always has
		}
		apply(t, database, files("app", people))
		schema, steps := "current_schema()", `SELECT ''`
		if on == dialect.MySQL {
			_, err = migrate.Apply(stopAt(1), migrate.Pool(database),
				files("app", people, aged))
			if !errors.Is(err, errStop) || hasAge(t, database) {
				t.Fatalf("err = %v, want a stop before the change", err)
			}
			schema, steps = "DATABASE()", `SELECT CONCAT_WS('|', id, done,
				done_sum, next_sum, before_sum, shown_by)
				FROM rastrillo_migration_steps`
		}
		before := ask[string](t, database, steps)
		edited := files("app", people+"\nCREATE TABLE more (id INT);", aged)
		_, err = migrate.Apply(context.Background(), migrate.Pool(database),
			migrate.Merge(files("new", `CREATE TABLE fresh (id INT);`),
				edited))
		if err == nil || !strings.Contains(err.Error(), "different SQL") {
			t.Errorf("err = %v, want one about the edited file", err)
		}
		if ran := ask[int](t, database, `SELECT COUNT(*)
			FROM information_schema.columns WHERE table_schema = `+schema+`
			AND (table_name IN ('fresh', 'more') OR column_name = 'age')`,
		); ran != 0 {
			t.Errorf("something ran: there are %d more columns", ran)
		}
		if after := ask[string](t, database, steps); after != before {
			t.Errorf("how far it got was %s and is %s", before, after)
		}
	})
}

// A change to the spaces in a string changes what is stored.
func TestMySQLComparesWhatHasRunExactly(t *testing.T) {
	database := servertest.OpenMySQL(t)
	begin := "CREATE TABLE `two  words` (word TEXT);" +
		"INSERT INTO `two  words` VALUES ('New  York');"
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		files("app", begin+`INSERT INTO nowhere VALUES (1);`))
	if err == nil {
		t.Fatal("no error")
	}
	_, err = migrate.Apply(context.Background(), migrate.Pool(database),
		files("app", strings.Replace(begin, "New  York", "New York", 1)))
	if err == nil || !strings.Contains(err.Error(), "already run") {
		t.Errorf("err = %v, want a refusal", err)
	}
	rest := "ALTER TABLE `two  words` ADD COLUMN id INT;"
	_, err = migrate.Apply(stopAt(2), migrate.Pool(database),
		files("app", begin+rest))
	if !errors.Is(err, errStop) {
		t.Fatalf("err = %v, want a stop after the change", err)
	}
	apply(t, database, files("app", begin+rest))
}

func TestMySQLResumesWithLinesEndedAnotherWay(t *testing.T) {
	database := servertest.OpenMySQL(t)
	file := "CREATE TABLE a (\n\tid INT);\nINSERT INTO a\nVALUES (1);"
	_, err := migrate.Apply(stopAt(5), migrate.Pool(database),
		files("app", file))
	if !errors.Is(err, errStop) {
		t.Fatalf("err = %v, want a stop", err)
	}
	apply(t, database, files("app",
		strings.ReplaceAll(file, "\n", "\r\n")))
	if rows := ask[int](t, database, `SELECT COUNT(*) FROM a`); rows != 1 {
		t.Errorf("a has %d rows, want 1", rows)
	}
}

// The rows a statement changes may be in a table it does not name.
func TestMySQLFollowsAStatementToItsTables(t *testing.T) {
	database := servertest.OpenMySQL(t)
	other := servertest.OpenMySQL(t)
	elsewhere := ask[string](t, other, `SELECT DATABASE()`)
	for _, made := range []struct {
		on    *sql.DB
		query string
	}{
		{other, `CREATE TABLE far (id INT) ENGINE = MyISAM`},
		{other, `CREATE TABLE orders (id INT)`},
		{other, `CREATE TRIGGER notes AFTER INSERT ON orders
			FOR EACH ROW INSERT INTO far VALUES (NEW.id)`},
		{database, `CREATE TABLE log (id INT) ENGINE = MyISAM`},
		{database, `CREATE TABLE safe (id INT)`},
		{database, `CREATE TABLE watched (id INT)`},
		{database, `CREATE TRIGGER notes AFTER INSERT ON watched
			FOR EACH ROW INSERT INTO log VALUES (NEW.id)`},
		{database, `CREATE VIEW seen AS SELECT id FROM log`},
	} {
		if _, err := made.on.Exec(made.query); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		"INSERT INTO `" + elsewhere + "`.far VALUES (1)",
		"INSERT INTO " + elsewhere + ".orders VALUES (1)",
		`INSERT INTO watched VALUES (1)`, `INSERT INTO seen VALUES (1)`,
	} {
		_, err := migrate.Apply(context.Background(),
			migrate.Pool(database), files("app", statement))
		if err == nil || !strings.Contains(err.Error(), "InnoDB") {
			t.Errorf("%s: err = %v, want a refusal", statement, err)
		}
	}
	apply(t, database, files("app",
		`INSERT INTO safe VALUES (1); CREATE TABLE far (id INT);
		INSERT INTO far VALUES (1);`))
}

// What a login may not read, it cannot rely on.
func TestMySQLNeedsToSeeWhatAFunctionDoes(t *testing.T) {
	dsn := servertest.MySQL(t)
	database := openAt(t, dsn, nil)
	config, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	login := "test_" + strings.ToLower(rand.Text()[:20])
	for _, query := range []string{
		`CREATE FUNCTION first_id() RETURNS INT DETERMINISTIC RETURN 1`,
		`CREATE USER ` + login,
		"GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, EXECUTE ON `" +
			config.DBName + "`.* TO " + login,
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	defer database.Exec(`DROP USER ` + login)
	limited := openAt(t, dsn, nil, func(config *driver.Config) {
		config.User = login
	})
	_, err = migrate.Apply(context.Background(), migrate.Pool(limited),
		files("app", people+`INSERT INTO people VALUES (first_id(), 'a')`))
	if err == nil || !strings.Contains(err.Error(), "first_id") {
		t.Errorf("err = %v, want one naming the function", err)
	}
	apply(t, database, files("app",
		people+`INSERT INTO people VALUES (first_id(), 'a')`))
}

func TestMySQLNeedsItsOwnTablesInInnoDB(t *testing.T) {
	database := servertest.OpenMySQL(t)
	_, err := database.Exec(
		`CREATE TABLE rastrillo_locks (id INT PRIMARY KEY) ENGINE = MyISAM`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = migrate.Apply(context.Background(), migrate.Pool(database),
		files("app", people))
	if err == nil || !strings.Contains(err.Error(), "rastrillo_locks") {
		t.Errorf("err = %v, want one naming the table", err)
	}
}

// A migration may write from several goroutines, and one refusal counts
// however many others were fine.
func TestAGoMigrationKeepsARefusalAmongOthers(t *testing.T) {
	database := servertest.OpenMySQL(t)
	set := appFiles("app", people).On(mysql).Add(migrate.Migration{
		ID: "0002_go",
		Fn: func(ctx context.Context, tx migrate.Tx) error {
			var all sync.WaitGroup
			for number := range 20 {
				all.Go(func() {
					if number == 7 {
						_ = tx.QueryRowContext(ctx, `DROP TABLE people`)
						return
					}
					_, _ = tx.ExecContext(ctx,
						`INSERT INTO people VALUES (?, 'a')`, number)
				})
			}
			all.Wait()
			return nil
		}})
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		set)
	if err == nil || !strings.Contains(err.Error(), "Go migration") {
		t.Errorf("err = %v, want the refusal", err)
	}
}

// kill ends the connection that is migrating, as a dead process does.
func TestMySQLResumesOnAnotherConnection(t *testing.T) {
	servertest.MySQL(t)
	const statements = 7
	want := ""
	for point := range 2*statements + 2 + 3 + 1 {
		database := servertest.OpenMySQL(t)
		if _, err := database.Exec(`CREATE TABLE spare (id INT)`); err != nil {
			t.Fatal(err)
		}
		passed := 0
		ctx := migrate.WithPause(context.Background(), func() error {
			passed++
			if passed != point {
				return nil
			}
			_, err := database.Exec(`KILL ` + ask[string](t, database,
				`SELECT IS_USED_LOCK(CONCAT('rastrillo_migrations:',
					MD5(DATABASE())))`))
			if err != nil {
				t.Fatalf("point %d: %v", point, err)
			}
			return errStop
		})
		set := files("app", fiveSteps)
		_, err := migrate.Apply(ctx, migrate.Pool(database), set)
		if point == 0 && err != nil {
			t.Fatal(err)
		}
		if point > 0 && !errors.Is(err, errStop) {
			t.Fatalf("point %d: err = %v, want the stop", point, err)
		}
		apply(t, database, set)
		got := everything(t, database)
		if point == 0 {
			want = got
		} else if got != want {
			t.Errorf("point %d left\n%s\nwant\n%s", point, got, want)
		}
	}
}

// everything is how each table is made, and the rows of the one app table
// left with what the ledger says ran.
func everything(t *testing.T, database *sql.DB) string {
	t.Helper()
	var out strings.Builder
	tables := strings.Split(ask[string](t, database, `SELECT
		GROUP_CONCAT(table_name ORDER BY table_name) FROM
		information_schema.tables WHERE table_schema = DATABASE()`), ",")
	for _, table := range tables {
		var name, made string
		err := database.QueryRow("SHOW CREATE TABLE `"+table+"`").
			Scan(&name, &made)
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString(made + "\n")
	}
	return out.String() + ask[string](t, database, `SELECT GROUP_CONCAT(
		CONCAT_WS(' ', id, name, age, COALESCE(sold, 'none'))) FROM folk`) +
		ask[string](t, database, `SELECT CONCAT(GROUP_CONCAT(id, checksum),
		(SELECT COUNT(*) FROM rastrillo_migration_steps))
		FROM rastrillo_migrations`)
}

// The server can save a statement's changes while its answer is lost.
func TestMySQLResumesWhenACommitIsNotConfirmed(t *testing.T) {
	servertest.MySQL(t)
	servertest.Patience(t, 200*time.Millisecond)
	answer := make(chan struct{})
	defer close(answer)
	want := ""
	saved := []string{ // the commits of two statements and of the ledger
		`SELECT COUNT(*) FROM people JOIN rastrillo_migration_steps
			ON done = 2 AND name = 'a'`,
		`SELECT COUNT(*) FROM people JOIN rastrillo_migration_steps
			ON done = 4 AND age = 1`,
		`SELECT COUNT(*) FROM rastrillo_migrations`,
	}
	for lost := range 4 {
		dsn, _ := servertest.Address(t)
		database := throughWire(t, dsn)
		if _, err := database.Exec(`CREATE TABLE spare (id INT)`); err != nil {
			t.Fatal(err)
		}
		set := files("app", fiveSteps)
		if lost > 0 {
			at, wire := servertest.Through(t, dsn)
			ctx, cancel := context.WithCancel(t.Context())
			commits := 0
			var next func()
			next = func() {
				if commits++; commits == lost {
					cancel()
					<-answer
				}
				wire.Hold(`commit\x00?$`, next)
			}
			wire.Hold(`commit\x00?$`, next)
			_, err := migrate.Apply(ctx,
				migrate.Pool(throughWire(t, at)), set)
			if err == nil || wire.Held() != lost {
				t.Fatalf("commit %d: err = %v after %d", lost, err,
					wire.Held())
			}
			// What it could not confirm is there.
			if got := ask[int](t, database, saved[lost-1]); got != 1 {
				t.Errorf("commit %d was not saved", lost)
			}
		}
		apply(t, database, set)
		if got := everything(t, database); lost == 0 {
			want = got
		} else if got != want {
			t.Errorf("commit %d left\n%s\nwant\n%s", lost, got, want)
		}
	}
}
