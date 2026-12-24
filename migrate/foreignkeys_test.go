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
		"CREATE TABLE parent (id INTEGER PRIMARY KEY, code); " +
		"INSERT INTO parent VALUES (1, 'a'); "
	// child's key cannot be checked until parent.code has a unique index.
	child     = "CREATE TABLE child (code REFERENCES parent (code)); "
	brokenRow = "INSERT INTO child VALUES ('gone'); "
	addsIndex = "CREATE UNIQUE INDEX codes ON parent (code);"
	keysOff   = "COMMIT; PRAGMA foreign_keys = OFF; BEGIN IMMEDIATE; "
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

// SQLite gives up on the whole database when it cannot check one key, so a
// rebuild between a key and its index stopped the app at every start. The
// last case is the price: nothing finds that key's own broken rows.
func TestAForeignKeyWithoutItsIndexDoesNotStopTheStart(t *testing.T) {
	for name, migrations := range map[string][]string{
		"index comes later": {rebuildOther, addsIndex},
		"index never comes": {rebuildOther},
		"its row is broken": {keysOff + brokenRow, rebuildOther, addsIndex},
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

// A table SQLite cannot check must not hide a broken row in another, and
// neither must a temporary table of the same name, nor a name that reads
// like SQLite's error.
func TestABrokenRowStopsEveryStartBesideAKeyWithoutItsIndex(t *testing.T) {
	for name, test := range map[string]struct{ table, hides string }{
		"plain":  {"ghost", ""},
		"hidden": {"ghost", "CREATE TEMP TABLE ghost (n); "},
		"named":  {"foreign key mismatch", ""},
	} {
		ghost := `CREATE TABLE "` + test.table + `" (id INTEGER PRIMARY ` +
			"KEY, owner REFERENCES parent (id)); "
		want := "table " + test.table + " row 5 has a foreign key " +
			"(definition #0) referencing missing row in parent"
		t.Run(name, func(t *testing.T) {
			first, second := start(t, tables+child+ghost,
				keysOff+`INSERT INTO "`+test.table+`" VALUES (5, 9);`,
				test.hides+rebuildOther)
			for when, err := range map[string]error{
				"first": first, "second": second,
			} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s start: %v\nwant it to say %q",
						when, err, want)
				}
			}
		})
	}
}
