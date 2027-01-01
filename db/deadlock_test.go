package db_test

import (
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
)

// deadlocks has the server report one for a row after another is there.
var deadlocks = map[string][]string{
	"mysql": {`CREATE TRIGGER deadlocks BEFORE INSERT ON noteds
		FOR EACH ROW IF NEW.note = 'deadlock' AND EXISTS (
			SELECT 1 FROM noteds WHERE note = 'first') THEN
			SIGNAL SQLSTATE '40001' SET MYSQL_ERRNO = 1213;
		END IF`},
	"postgres": {`CREATE FUNCTION deadlocks() RETURNS trigger AS $$ BEGIN
			IF NEW.note = 'deadlock' AND EXISTS (
				SELECT 1 FROM noteds WHERE note = 'first') THEN
				RAISE EXCEPTION 'deadlock' USING ERRCODE = '40P01';
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER deadlocks BEFORE INSERT ON noteds
			FOR EACH ROW EXECUTE FUNCTION deadlocks()`},
}

// The server may have a deadlock at the second of several rows, and the first
// is not to be there twice, or alone.
func TestADeadlockAfterTheFirstRowIsTriedAgain(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for _, statement := range deadlocks[database.G.Name()] {
			if _, err := database.Writer().Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
		for _, drops := range []bool{false, true} {
			runs := 0
			err := database.Exclusive(t.Context(), "notes",
				func(tx *gorm.DB) error {
					runs++
					second := "deadlock"
					if runs == 2 {
						second = "fine"
					}
					err := tx.Clauses(unlessThere).Create([]noted{
						noteOf("first"), noteOf(second)}).Error
					if drops {
						return nil
					}
					return err
				})
			left := notesIn(t, database)
			if drops && database.G.Name() == "postgres" {
				// It only knows that something has failed.
				if err == nil || runs != 1 || left != "" {
					t.Errorf("dropped: %d runs, %v, and there are %q", runs,
						err, left)
				}
			} else if err != nil || runs != 2 || left != "first fine" {
				t.Errorf("dropped is %v: %d runs, %v, and there are %q",
					drops, runs, err, left)
			}
		}
	})
}
