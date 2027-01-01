package migrate_test

import (
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// Apps on SQLite must see what they saw before the servers came.
func TestSQLiteResultsStayAsTheyWere(t *testing.T) {
	database := servertest.OpenSQLite(t)
	result, err := migrate.Apply(t.Context(), migrate.Pool(database),
		migrate.Merge())
	if err != nil || !result.Adopted {
		t.Errorf("an empty set gives %+v, %v, want adopted", result, err)
	}
	apply(t, database, appFiles("app", people))
	_, err = database.Exec(`CREATE TABLE rastrillo_locks (id INT);
		CREATE TABLE rastrillo_migration_steps (id INT)`)
	if err != nil {
		t.Fatal(err)
	}
	result, err = migrate.Apply(t.Context(), migrate.Pool(database),
		appFiles("app", people))
	if err != nil || len(result.Problems) != 3 {
		t.Errorf("%v, %v; want a problem for each undeclared table",
			result.Problems, err)
	}
}
