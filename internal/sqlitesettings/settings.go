// Package sqlitesettings puts back what a migration sets on a connection,
// such as "PRAGMA busy_timeout".
package sqlitesettings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// settable are the settings SQLite keeps for each connection and can both
// read and write. The heap limits are not here: they belong to the whole
// process. cache_size comes before cache_spill, which reads as at least
// the size of the cache, and journal_mode comes last, because query_only
// would refuse it.
var settable = []string{
	"analysis_limit", "automatic_index", "busy_timeout", "cache_size",
	"cache_spill", "case_sensitive_like", "cell_size_check",
	"checkpoint_fullfsync", "count_changes", "defer_foreign_keys",
	"empty_result_callbacks", "foreign_keys", "full_column_names",
	"fullfsync", "ignore_check_constraints", "journal_size_limit",
	"legacy_alter_table", "locking_mode", "max_page_count", "mmap_size",
	"query_only", "read_uncommitted", "recursive_triggers",
	"reverse_unordered_selects", "secure_delete", "short_column_names",
	"synchronous", "temp_store", "threads", "trusted_schema",
	"wal_autocheckpoint", "writable_schema", "journal_mode",
}

// Settings are what a connection had set when Read looked, by name.
type Settings map[string]string

// Read returns the settings of conn.
func Read(ctx context.Context, conn *sql.Conn) (Settings, error) {
	found := Settings{}
	for _, name := range settable {
		value, err := read(ctx, conn, name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		found[name] = value
	}
	return found, nil
}

// Restore puts the settings in before back on conn. A journal mode that is
// now WAL stays: WAL belongs to the database file, and a migration may
// have chosen it for good.
func (before Settings) Restore(ctx context.Context, conn *sql.Conn) error {
	for _, name := range settable {
		want, known := before[name]
		if !known {
			continue
		}
		value, err := read(ctx, conn, name)
		if err == nil && value != want &&
			!(name == "journal_mode" && value == "wal") {
			err = write(ctx, conn, name, want)
		}
		if err != nil {
			return fmt.Errorf("put back %s: %w", name, err)
		}
	}
	return nil
}

func read(
	ctx context.Context, conn *sql.Conn, name string,
) (value string, err error) {
	query := "PRAGMA " + name
	if name == "case_sensitive_like" {
		// SQLite sets this one and does not say what it is.
		query = "SELECT 'a' NOT LIKE 'A'"
	}
	err = conn.QueryRowContext(ctx, query).Scan(&value)
	return value, err
}

func write(
	ctx context.Context, conn *sql.Conn, name, value string,
) error {
	if name == "secure_delete" && value == "2" {
		// It reads as 2, and SQLite takes a 2 for a plain "on".
		value = "FAST"
	}
	_, err := conn.ExecContext(ctx, "PRAGMA "+name+" = "+value)
	return err
}
