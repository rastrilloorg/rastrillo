// Package sqliteonly refuses a MySQL or Postgres database for a package
// whose SQL is still SQLite's alone.
package sqliteonly

import (
	"database/sql"
	"fmt"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Check is nil when database is SQLite, or nil, which each package has
// its own answer to. name is the package, for the error.
func Check(database *sql.DB, name string) error {
	if database == nil {
		return nil
	}
	on, err := dialect.Of(database)
	if err != nil {
		return fmt.Errorf("rastrillo/%s: %w", name, err)
	}
	if on != dialect.SQLite {
		return fmt.Errorf("rastrillo/%s: this package only works on "+
			"SQLite so far, and its database is %s", name, on)
	}
	return nil
}

// Must is Check for a constructor that returns no error. A server there
// is a mistake in how the app is put together, so it panics.
func Must(database *sql.DB, name string) {
	if err := Check(database, name); err != nil {
		panic(err)
	}
}
