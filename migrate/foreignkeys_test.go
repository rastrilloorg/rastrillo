package migrate

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Each ends in a rename, which is what makes Apply check foreign keys.
const (
	rebuildOther = "CREATE TABLE next (body); DROP TABLE other; " +
		"ALTER TABLE next RENAME TO other;"
	tables = "CREATE TABLE other (body); " +
		"CREATE TABLE parent (id INTEGER PRIMARY KEY, code, area); " +
		"INSERT INTO parent VALUES (1, 'a', 'x'); "
	// child's key cannot be checked until parent.code has a unique index.
	child      = "CREATE TABLE child (code REFERENCES parent (code)); "
	goodRow    = "INSERT INTO child VALUES ('a'); "
	brokenRow  = "INSERT INTO child VALUES ('gone'); "
	addsIndex  = "CREATE UNIQUE INDEX codes ON parent (code);"
	keysOff    = "COMMIT; PRAGMA foreign_keys = OFF; BEGIN IMMEDIATE; "
	unrelated  = "CREATE TABLE more (n);"
	compositeK = "FOREIGN KEY (code, area) REFERENCES parent (code, area)"
)

// start applies migrations to a new database, twice, as an app does that is
// started again. It returns both errors.
func start(t *testing.T, migrations ...string) (first, second error) {
	t.Helper()
	app := openPool(t, filepath.Join(t.TempDir(), "app.db"))
	schema := set("app")
	for index, migration := range migrations {
		schema.Add(Migration{SQL: migration,
			ID: fmt.Sprintf("%04d_step", index+1)})
	}
	_, first = Apply(t.Context(), app, schema)
	_, second = Apply(t.Context(), app, schema)
	return first, second
}

// SQLite refuses to check a database in which one key's parent columns have
// no unique index, so a rebuild between the key and its index stopped the
// app at every start.
func TestAForeignKeyWithoutItsIndexDoesNotStopTheStart(t *testing.T) {
	for name, migrations := range map[string][]string{
		"index comes later": {rebuildOther, unrelated, addsIndex},
		"index never comes": {rebuildOther, unrelated},
		"rebuild is last":   {rebuildOther},
		"parent goes later": {rebuildOther, "DROP TABLE parent;"},
		"child goes later": {rebuildOther,
			"DROP TABLE child;" + addsIndex},
		"broken and never told": {keysOff + brokenRow, rebuildOther},
	} {
		t.Run(name, func(t *testing.T) {
			keysOn := append([]string{tables + child}, migrations...)
			if first, second := start(t, keysOn...); first != nil ||
				second != nil {
				t.Errorf("first start: %v\nsecond start: %v", first, second)
			}
		})
	}
}

// One key SQLite cannot check must not hide a row that breaks another, nor
// its own row once its index is there. The refusal has to come at every
// start: the app would else run with that row from the second one on.
func TestABrokenRowStopsEveryStartBesideAKeyWithoutItsIndex(t *testing.T) {
	const ghost = "CREATE TABLE ghost (id INTEGER PRIMARY KEY," +
		" owner REFERENCES parent (id)); "
	for name, test := range map[string]struct {
		migrations []string
		want       string
	}{
		"in another table": {[]string{tables + child + ghost,
			keysOff + "INSERT INTO ghost VALUES (5, 9);", rebuildOther},
			"table ghost row 5 has a foreign key (definition #0) " +
				"referencing missing row in parent"},
		"in another key of the same table": {[]string{tables,
			keysOff + "CREATE TABLE both (code REFERENCES parent (code)," +
				" owner REFERENCES parent); " +
				"INSERT INTO both VALUES ('a', 9);", rebuildOther},
			`table both has a row with a foreign key ("owner") ` +
				"referencing missing row in parent"},
		"in a key whose index comes later": {[]string{
			tables + child, keysOff + brokenRow, rebuildOther, unrelated,
			addsIndex, "CREATE TABLE last (n);"},
			`table child has a row with a foreign key ("code") ` +
				"referencing missing row in parent"},
		"in a key of two columns whose index comes later": {[]string{
			tables + "CREATE TABLE pair (code, area, " + compositeK + ");",
			keysOff + "INSERT INTO pair VALUES ('a', 'y');", rebuildOther,
			"CREATE UNIQUE INDEX pairs ON parent (area, code);"},
			`table pair has a row with a foreign key ("code", "area") ` +
				"referencing missing row in parent"},
		"in a table without rowid": {[]string{
			tables + child + `CREATE TABLE "a ""b" (owner PRIMARY KEY ` +
				"REFERENCES parent) WITHOUT ROWID;",
			keysOff + `INSERT INTO "a ""b" VALUES (9);`, rebuildOther},
			`table a "b has a foreign key (definition #0) ` +
				"referencing missing row in parent"},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := start(t, test.migrations...)
			for when, err := range map[string]error{
				"first": first, "second": second,
			} {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Errorf("%s start: %v\nwant it to say %q",
						when, err, test.want)
				}
			}
		})
	}
}

// Such rows are an app's own affair where no rebuild has run: it has
// started with them before.
func TestWithoutARebuildABrokenRowStartsAsBefore(t *testing.T) {
	first, second := start(t, tables+child, keysOff+brokenRow, addsIndex)
	if first != nil || second != nil {
		t.Errorf("first start: %v\nsecond start: %v", first, second)
	}
}

// What the check makes for a key must not stay, nor stop a migration that
// comes later from being applied.
func TestTheKeyCheckLeavesNothingBehind(t *testing.T) {
	app := openPool(t, filepath.Join(t.TempDir(), "app.db"))
	if _, err := Apply(t.Context(), app, set("app",
		Migration{ID: "0001_tables", SQL: tables + child},
		Migration{ID: "0002_other", SQL: keysOff + goodRow + rebuildOther},
		Migration{ID: "0003_index", SQL: addsIndex},
	)); err != nil {
		t.Fatal(err)
	}
	var names string
	if err := app.Writer().QueryRow("SELECT group_concat(name, ' ') FROM " +
		"(SELECT name FROM sqlite_master ORDER BY name)").
		Scan(&names); err != nil {
		t.Fatal(err)
	}
	const want = "child codes other parent rastrillo_migrations " +
		"sqlite_autoindex_rastrillo_migrations_1"
	if names != want {
		t.Errorf("the schema holds %q, want %q", names, want)
	}
}
