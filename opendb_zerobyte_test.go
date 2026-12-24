package rastrillo

import (
	"path/filepath"
	"strings"
	"testing"
)

// These have no ledger to say that one ran, so the rest of it would go
// missing at every start.
func TestAnOptionsMigrationWithAZeroByteStopsTheStart(t *testing.T) {
	database, err := OpenDB(filepath.Join(t.TempDir(), "app.db"), []string{
		"CREATE TABLE IF NOT EXISTS a (x);",
		"CREATE TABLE IF NOT EXISTS b (x);\n\x00CREATE TABLE c (x);",
	})
	if err == nil {
		_ = database.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "migration 1:") ||
		!strings.Contains(err.Error(), "zero byte on line 2") {
		t.Errorf("OpenDB = %v, want an error that names migration 1 and "+
			"the line", err)
	}
}
