package servertest

import (
	"database/sql"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// RefuseDelete has the database refuse to delete a row of table that is, with
// OLD for the row, as condition says, until allow is called.
func RefuseDelete(
	t testing.TB, database *sql.DB, table, condition string,
) (allow func()) {
	t.Helper()
	create, drop := `CREATE TRIGGER refuse BEFORE DELETE ON `+table+`
		FOR EACH ROW BEGIN IF OLD.`+condition+` THEN
			SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'refused';
		END IF; END`, `DROP TRIGGER refuse`
	switch Server() {
	case dialect.SQLite:
		create = `CREATE TRIGGER refuse BEFORE DELETE ON ` + table + `
			WHEN OLD.` + condition + `
			BEGIN SELECT RAISE(ABORT, 'refused'); END`
	case dialect.Postgres:
		create = `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql
			AS $$ BEGIN IF OLD.` + condition + ` THEN
				RAISE EXCEPTION 'refused';
			END IF; RETURN OLD; END $$;
			CREATE TRIGGER refuse BEFORE DELETE ON ` + table + `
			FOR EACH ROW EXECUTE FUNCTION refuse()`
		drop = `DROP TRIGGER refuse ON ` + table
	}
	change := func(statement string) {
		t.Helper()
		if _, err := database.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	change(create)
	return func() { change(drop) }
}
