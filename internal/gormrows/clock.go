package gormrows

import (
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// clock is now in UTC, and no finer than the database keeps it, or the time
// that a row has in hand would not be the one it is found by. GORM's for
// MySQL is as fine as the columns it makes. A field with a precision of its
// own may be less fine than that, and its app reads back what was stored.
func clock(now func() time.Time, on dialect.Dialect) func() time.Time {
	return func() time.Time {
		if on == dialect.Postgres {
			return now().UTC().Truncate(time.Microsecond)
		}
		return now().UTC()
	}
}
