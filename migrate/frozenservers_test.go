package migrate_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// frozenOnServers is frozenChecksums for MySQL and Postgres. The same rule
// holds: once released, a file never changes. Half of each checksum is
// plenty to notice, and fits on a line.
var frozenOnServers = map[string]string{
	"mysql outbox/0001_baseline":       "dde6eba2968626da7086524f105b9d72",
	"mysql ratelimit/0002_baseline":    "82d55772452420c0a31c794b47620ca2",
	"mysql sessions/0002_baseline":     "4730a8478a3681e2fc96b9be56a6de97",
	"postgres outbox/0001_baseline":    "33aecd00f8fc887d355b7ed08182d27b",
	"postgres ratelimit/0002_baseline": "efce8b757ad4cacbf1b27b040a214d13",
	"postgres sessions/0002_baseline":  "00cb6459d55a7a278a3db9f8978b2bbf",
}

func TestServerMigrationsAreFrozen(t *testing.T) {
	seen := map[string]bool{}
	for _, on := range []dialect.Dialect{dialect.MySQL, dialect.Postgres} {
		for name, set := range serverPackages {
			list, err := set.AllOn(on)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, each := range list {
				id := on.String() + " " + each.ID
				seen[id] = true
				if got := migrate.ServerChecksum(
					migrate.PlainLines(each.SQL))[:32]; got !=
					frozenOnServers[id] {
					t.Errorf("%s: checksum is %s, was %q. If the file is "+
						"new, add it; otherwise put the file back and "+
						"write another one", id, got, frozenOnServers[id])
				}
			}
		}
	}
	for id := range frozenOnServers {
		if !seen[id] {
			t.Errorf("%s is frozen here and no longer shipped", id)
		}
	}
}

// Under any other collation two people, keys or buckets could be one.
func TestServerTextComparesByteForByte(t *testing.T) {
	servertest.Each(t, func(t *testing.T, database *sql.DB) {
		on, err := dialect.Of(database)
		if err != nil {
			t.Fatal(err)
		}
		if on == dialect.SQLite {
			t.Skip("SQLite always does")
		}
		apply(t, database, merged(serverPackages))
		query := `SELECT COUNT(*), COALESCE(SUM(collation_name <>
			'utf8mb4_0900_bin'), 0) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND collation_name IS NOT NULL`
		if on == dialect.Postgres {
			query = `SELECT COUNT(*), COUNT(*) FILTER (WHERE
				collation_name IS DISTINCT FROM 'C')
				FROM information_schema.columns WHERE data_type = 'text'
				AND table_schema = 'public' AND table_name IN
				('rastrillo_sessions', 'rastrillo_outbox',
				'rastrillo_ratelimit_hits')`
		}
		var all, wrong int
		err = database.QueryRow(query).Scan(&all, &wrong)
		if err != nil || all == 0 || wrong != 0 {
			t.Errorf("%d of %d text columns compare another way, %v",
				wrong, all, err)
		}
	})
}

// Another row format may be the server's default, and holds shorter keys.
func TestMySQLTablesSayHowTheyAreStored(t *testing.T) {
	database := servertest.OpenMySQL(t)
	apply(t, database, merged(serverPackages))
	var all, said int
	err := database.QueryRow(`SELECT COUNT(*), SUM(create_options LIKE
		'%row_format=DYNAMIC%') FROM information_schema.tables
		WHERE table_schema = DATABASE()`).Scan(&all, &said)
	if err != nil || all < 6 || said != all {
		t.Errorf("%d of %d tables say so, %v", said, all, err)
	}
}

// Another tool's files may be beside the app's own. They are nothing to do
// with it until it is opened on that database.
func TestFilesForAnotherDatabaseCanWait(t *testing.T) {
	set, err := migrate.FromFS(fstest.MapFS{
		"migrations/0001_people.sql":            {Data: []byte(people)},
		"migrations/postgres/001_import.up.sql": {Data: []byte(`SELECT 1`)},
	}, "app")
	if err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]*migrate.Set{"alone": set,
		"merged": migrate.Merge(migrate.Merge(set), files("other"))} {
		if all := set.All(); len(all) != 1 {
			t.Errorf("%s: %d migrations for SQLite, want 1", name, len(all))
		}
		_, err := set.AllOn(dialect.Postgres)
		if err == nil || !strings.Contains(err.Error(), "001_import") {
			t.Errorf("%s: err = %v, want one naming the file", name, err)
		}
	}
}

// An app on SQLite may have files for another database before it has any of
// its own, or beside a schema.sql.
func TestAnAppWithOnlyAnotherDatabasesFilesRunsOnSQLite(t *testing.T) {
	set := migrate.MustFromFS(fstest.MapFS{
		"migrations/schema.sql":             {Data: []byte(people)},
		"migrations/postgres/0001_mine.sql": {Data: []byte(people)},
	}, "app")
	for name, set := range map[string]*migrate.Set{"alone": set,
		"merged": migrate.Merge(migrate.Merge(set), files("other", people))} {
		if _, err := migrate.Apply(t.Context(),
			migrate.Pool(servertest.OpenSQLite(t)), set); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := set.AllOn(dialect.MySQL); err == nil {
			t.Errorf("%s: it can be used on MySQL", name)
		}
	}
}

// unreadable has a directory it cannot list.
type unreadable struct{ fstest.MapFS }

func (files unreadable) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "migrations/mysql" {
		return nil, fs.ErrPermission
	}
	return files.MapFS.ReadDir(name)
}

func (files unreadable) Open(name string) (fs.File, error) {
	if name == "migrations/mysql" {
		return nil, fs.ErrPermission
	}
	return files.MapFS.Open(name)
}

// flaky fails to list a directory the first time.
type flaky struct {
	fs.FS
	failed *bool
}

func (files flaky) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "migrations/mysql" && !*files.failed {
		*files.failed = true
		return nil, fs.ErrInvalid
	}
	return fs.ReadDir(files.FS, name)
}

func TestADirectoryThatWasReadTooLateIsAnError(t *testing.T) {
	set, err := migrate.FromFS(flaky{fstest.MapFS{
		"migrations/mysql/0001_mine.sql": {Data: []byte(people)}},
		new(bool)}, "app")
	if err != nil {
		t.Fatal(err)
	}
	if list, err := set.AllOn(dialect.MySQL); err == nil && len(list) == 0 {
		t.Error("the app's migration was left out without a word")
	}
}

func TestADirectoryThatCannotBeReadIsAnError(t *testing.T) {
	set, err := migrate.FromFS(unreadable{fstest.MapFS{
		"migrations/mysql/0001_mine.sql": {Data: []byte(people)}}}, "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.AllOn(dialect.MySQL); !errors.Is(
		err, fs.ErrPermission) {
		t.Errorf("err = %v, want that it may not be read", err)
	}
}

func TestADeclarationForAServerIsACopy(t *testing.T) {
	set := files("app").Declare(migrate.Data{Name: "people",
		Key: []string{"id"}, Fields: []migrate.Field{{Name: "a"}},
		Recorded: []string{"created"}})
	got := set.DeclarationsOn(dialect.MySQL)[0]
	got.Key[0], got.Fields[0].Name, got.Recorded[0] = "b", "b", "b"
	again := set.Declarations()[0]
	if again.Key[0] != "id" || again.Fields[0].Name != "a" ||
		again.Recorded[0] != "created" {
		t.Errorf("the set was changed through its copy: %+v", again)
	}
}

// On says what one app's own files are for. A set that has other files, or
// a package's, would lose them.
func TestOnKeepsFilesThatNameTheirDatabase(t *testing.T) {
	made := fstest.MapFS{"migrations/postgres/0001_people.sql": {
		Data: []byte(people)}}
	list, err := migrate.MustFromFS(made, "app").On(dialect.Postgres).
		AllOn(dialect.Postgres)
	if err != nil || len(list) != 1 {
		t.Errorf("the set has %d migrations, %v, want 1", len(list), err)
	}
	for name, set := range map[string]*migrate.Set{
		"new":  migrate.MustFromFS(made, "app"),
		"used": migrate.MustFromFS(made, "app").On(dialect.Postgres)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Postgres's files are now MySQL's", name)
				}
			}()
			set.On(dialect.MySQL)
		}()
	}
}

// An app may write a declaration without the names of its fields, and that
// stops compiling when there is one it cannot give.
func TestADeclarationHasOnlyFieldsAnAppCanGive(t *testing.T) {
	for _, field := range reflect.VisibleFields(
		reflect.TypeFor[migrate.Data]()) {
		if !field.IsExported() {
			t.Errorf("Data has the field %s", field.Name)
		}
	}
}

func TestOnTakesOnlyAnAppsOwnFiles(t *testing.T) {
	for name, set := range map[string]*migrate.Set{
		"a package's":  serverPackages["sessions"],
		"a merged set": migrate.Merge(files("app", people)),
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: On took it", name)
				}
			}()
			set.On(dialect.Postgres)
		}()
		list, err := set.AllOn(dialect.SQLite)
		if err != nil || len(list) == 0 {
			t.Errorf("%s: SQLite has %d migrations left, %v",
				name, len(list), err)
		}
	}
}

// sealed cannot list the directory an app's own files are in.
type sealed struct{ fs.FS }

func (files sealed) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "migrations" {
		return nil, fs.ErrPermission
	}
	return fs.ReadDir(files.FS, name)
}

func TestAnAppsOwnFilesThatCannotBeListedAreAnError(t *testing.T) {
	files := sealed{fstest.MapFS{
		"migrations/0001_mine.sql": {Data: []byte(people)}}}
	for _, on := range []dialect.Dialect{dialect.MySQL, dialect.Postgres} {
		set, err := migrate.FromFS(files, "app")
		if err != nil {
			t.Fatal(err)
		}
		_, err = migrate.Merge(set.On(on)).AllOn(on)
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%v: err = %v, want why it could not be read", on, err)
		}
	}
}
