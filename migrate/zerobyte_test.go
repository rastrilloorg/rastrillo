package migrate

import (
	"strings"
	"testing"
	"testing/fstest"
)

// SQLite reads SQL up to the first zero byte, so the rest of the file
// would never run, and the ledger would say that it had.
func TestAPendingMigrationWithAZeroByteStopsTheStart(t *testing.T) {
	database := openDB(t)
	broken := filesOf(t, "CREATE TABLE a (x);\n\x00CREATE TABLE b (x);")
	_, err := Apply(t.Context(), database, broken)
	if err == nil || !strings.Contains(err.Error(), "app/0002_more:") ||
		!strings.Contains(err.Error(), "zero byte on line 2") {
		t.Errorf("Apply = %v, want an error that names app/0002_more "+
			"and the line", err)
	}
	var made int
	err = database.Writer().QueryRow(`SELECT count(*) FROM sqlite_master
		WHERE name IN ('a', 'b')`).Scan(&made)
	if err != nil || made != 0 {
		t.Errorf("%d of the file's tables were made (%v), want none",
			made, err)
	}
	fixed := filesOf(t, "CREATE TABLE a (x);\nCREATE TABLE b (x);")
	if _, err := Apply(t.Context(), database, fixed); err != nil {
		t.Errorf("Apply once the byte is gone: %v", err)
	}
}

// A database with tables and no ledger is compared with a replay of the
// files. One that stopped at the byte would match a database that lacks
// the rest, and record the whole file as run.
func TestADatabaseIsNotAdoptedByAMigrationWithAZeroByte(t *testing.T) {
	database := openDB(t)
	writer := database.Writer()
	_, err := writer.Exec("CREATE TABLE first (x); CREATE TABLE a (x);")
	if err != nil {
		t.Fatal(err)
	}
	broken := filesOf(t, "CREATE TABLE a (x);\n\x00CREATE TABLE b (x);")
	_, err = Apply(t.Context(), database, broken)
	if err == nil || !strings.Contains(err.Error(), "app/0002_more:") ||
		!strings.Contains(err.Error(), "zero byte on line 2") {
		t.Errorf("Apply = %v, want an error that names app/0002_more "+
			"and the line", err)
	}
	var stamped int
	err = writer.QueryRow("SELECT count(*) FROM rastrillo_migrations").
		Scan(&stamped)
	if err != nil || stamped != 0 {
		t.Errorf("%d migrations are recorded (%v), want none", stamped, err)
	}
}

// generate and check read the schema from a replay. One that was cut short
// would leave out what the file goes on to make.
func TestAReplayRefusesAZeroByte(t *testing.T) {
	files := filesOf(t, "CREATE TABLE a (x);\n\x00CREATE TABLE b (x);")
	replayed, err := Replay(t.Context(), files.All())
	if err == nil {
		_ = replayed.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "app/0002_more:") ||
		!strings.Contains(err.Error(), "zero byte on line 2") {
		t.Errorf("Replay = %v, want an error that names app/0002_more "+
			"and the line", err)
	}
}

// An app that already ran such a file has to go on starting: a file that
// is put right no longer matches the checksum in its ledger.
func TestAMigrationWithAZeroByteThatRanDoesNotStopTheStart(t *testing.T) {
	database := openDB(t)
	body := "CREATE TABLE a (x);\n\x00"
	if _, err := database.Writer().Exec(LedgerDDL); err != nil {
		t.Fatal(err)
	}
	for id, sql := range map[string]string{
		"app/0001_init": "CREATE TABLE first (x);", "app/0002_more": body,
	} {
		_, err := database.Writer().Exec(`INSERT INTO rastrillo_migrations
			(id, applied_at, checksum) VALUES (?, '', ?)`, id, Checksum(sql))
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := Apply(t.Context(), database, filesOf(t, body))
	if err != nil || result.Skipped != 2 {
		t.Errorf("Apply = %+v, %v, want both skipped", result, err)
	}
}

// filesOf is an app's migrations with second as the body of 0002_more.
func filesOf(t *testing.T, second string) *Set {
	t.Helper()
	files, err := FromFS(fstest.MapFS{
		"migrations/0001_init.sql": {Data: []byte("CREATE TABLE first (x);")},
		"migrations/0002_more.sql": {Data: []byte(second)},
	}, "app")
	if err != nil {
		t.Fatal(err)
	}
	return Merge(files)
}
