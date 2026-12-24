// Package zerobyte stops SQL that SQLite would run only in part.
package zerobyte

import (
	"fmt"
	"strings"
)

// Refuse returns an error for SQL that holds a zero byte. SQLite takes
// that for the end of the SQL and reports no error, so the statements
// after it would go missing without a word.
func Refuse(sql string) error {
	before, _, found := strings.Cut(sql, "\x00")
	if !found {
		return nil
	}
	return fmt.Errorf("contains a zero byte on line %d, and SQLite "+
		"would skip everything after it; remove it and try again",
		1+strings.Count(before, "\n"))
}
