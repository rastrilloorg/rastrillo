package sqlitesettings

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// others are SQLite's pragmas that are no setting of one connection: they
// report or do something once, belong to the database file or the process,
// or, like encoding, cannot change once there are tables.
const others = "application_id auto_vacuum collation_list compile_options " +
	"data_version database_list default_cache_size encoding " +
	"foreign_key_check foreign_key_list freelist_count function_list " +
	"hard_heap_limit incremental_vacuum index_info index_list index_xinfo " +
	"integrity_check journal_mode module_list optimize page_count " +
	"page_size pragma_list quick_check schema_version shrink_memory " +
	"table_info table_list table_xinfo temp_store_directory user_version " +
	"wal_checkpoint"

// other holds a value for each setting that is not the default.
var other = map[string]string{
	"analysis_limit": "9", "automatic_index": "0", "busy_timeout": "9",
	"cache_size": "-99", "cache_spill": "0", "journal_mode": "OFF",
	"journal_size_limit": "99", "locking_mode": "EXCLUSIVE",
	"max_page_count": "99", "mmap_size": "99", "secure_delete": "1",
	"short_column_names": "0", "soft_heap_limit": "99999999",
	"synchronous": "0", "temp_store": "2", "threads": "2",
	"trusted_schema": "0", "wal_autocheckpoint": "9",
}

func open(t *testing.T, path string) (*sql.DB, *sql.Conn) {
	t.Helper()
	pool, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	pool.SetMaxOpenConns(1)
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return pool, conn
}

// A driver upgrade can bring a pragma, and one that is a setting has to
// join the list.
func TestEveryPragmaIsAccountedFor(t *testing.T) {
	_, conn := open(t, ":memory:")
	defer conn.Close()
	var all string
	if err := conn.QueryRowContext(t.Context(),
		"SELECT group_concat(DISTINCT name) FROM pragma_pragma_list").
		Scan(&all); err != nil {
		t.Fatal(err)
	}
	known := append(strings.Fields(others), settable...)
	for name := range strings.SplitSeq(all, ",") {
		if !slices.Contains(known, name) {
			t.Errorf("%s is neither in settable nor in others", name)
		}
	}
}

func TestRenewUndoesEverySetting(t *testing.T) {
	for _, path := range []string{
		":memory:", filepath.Join(t.TempDir(), "app.db"),
	} {
		pool, conn := open(t, path)
		if _, err := conn.ExecContext(t.Context(),
			"PRAGMA secure_delete = FAST; CREATE TABLE notes (n)",
		); err != nil {
			t.Fatal(err)
		}
		before, err := Read(t.Context(), conn)
		if err != nil {
			t.Fatal(err)
		}
		if before.values["secure_delete"] != "2" {
			t.Errorf("secure_delete FAST reads %q, want 2",
				before.values["secure_delete"])
		}
		changeAll(t, conn, before)
		conn, err = before.Renew(t.Context(), pool, conn)
		if err != nil {
			t.Fatal(err)
		}
		after, err := Read(t.Context(), conn)
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range before.values {
			if got := after.values[name]; got != want {
				t.Errorf("%s: %s is %q, want %q", path, name, got, want)
			}
		}
		if _, err := conn.ExecContext(t.Context(),
			"SELECT * FROM notes"); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		conn.Close()
	}
}

func changeAll(t *testing.T, conn *sql.Conn, before Settings) {
	t.Helper()
	for name, was := range before.values {
		value := other[name]
		if value == "" {
			value = "1"
		}
		if err := write(t.Context(), conn, name, value); err != nil {
			t.Fatal(err)
		}
		now, err := read(t.Context(), conn, name)
		if err != nil {
			t.Fatal(err)
		}
		if now == was {
			t.Errorf("%s stays %s after setting %s", name, was, value)
		}
	}
}
