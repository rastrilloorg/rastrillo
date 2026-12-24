package walopen_test

import (
	"database/sql"
	"os"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
)

// writers open the database as an app does, write to it, and keep it open,
// so that its -wal and -shm are there.
var writers = map[string]func(t *testing.T, path string) error{
	"db.Open": func(t *testing.T, path string) error {
		database, err := db.Open(path, nil)
		if err != nil {
			return err
		}
		t.Cleanup(func() { database.Close() })
		return write(database.Writer())
	},
	"rastrillo.OpenDB": func(t *testing.T, path string) error {
		database, err := rastrillo.OpenDB(path, nil)
		if err != nil {
			return err
		}
		t.Cleanup(func() { database.Close() })
		return write(database)
	},
}

func write(database *sql.DB) error {
	_, err := database.Exec("CREATE TABLE IF NOT EXISTS notes (body)")
	return err
}

// A name that is no file must not become one.
func TestADatabaseThatIsNoNewFileMakesNone(t *testing.T) {
	for name, open := range writers {
		for path, opens := range map[string]bool{
			":memory:":                          true,
			"file::memory:":                     true,
			"file:app.db?mode=memory":           true,
			"file:/app.db?vfs=memdb":            true,
			"file:app.db?mode=rw":               false,
			"file:app.db?mode=ro":               false,
			"missing/app.db":                    false,
			"file:missing/app.db?cache=private": false,
		} {
			t.Run(name+"/"+path, func(t *testing.T) {
				t.Chdir(t.TempDir())
				if err := open(t, path); (err == nil) != opens {
					t.Errorf("opened: %v, want %t", err, opens)
				}
				if left := filesIn(t, "."); len(left) != 0 {
					t.Errorf("made %q, want no file", left)
				}
			})
		}
	}
}

// SQLite refuses to open the database of another host. By then there must
// be no file of that name here.
func TestADatabaseOfAnotherHostMakesNoFile(t *testing.T) {
	for name, open := range writers {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("elsewhere", 0o700); err != nil {
				t.Fatal(err)
			}
			if err := open(t, "file://elsewhere/app.db"); err == nil {
				t.Error("opened, want an error")
			}
			if left := filesIn(t, "elsewhere"); len(left) != 0 {
				t.Errorf("made %q, want no file", left)
			}
		})
	}
}
