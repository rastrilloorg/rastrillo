// Package sqlitesettings keeps what a migration sets on a connection, such
// as "PRAGMA busy_timeout", from staying there. SQLite keeps a setting
// until the connection closes, and an app writes through one connection
// for as long as it runs.
package sqlitesettings

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
)

// patience bounds the time that Renew takes, because it goes on when the
// caller's context is over.
const patience = 5 * time.Second

// settable are the settings SQLite keeps for each connection and can both
// read and write. hard_heap_limit is not here: it belongs to the whole
// process, and SQLite only lets it go down. cache_size comes before
// cache_spill, which reads as at least the size of the cache.
var settable = []string{
	"analysis_limit", "automatic_index", "busy_timeout", "cache_size",
	"cache_spill", "case_sensitive_like", "cell_size_check",
	"checkpoint_fullfsync", "count_changes", "defer_foreign_keys",
	"empty_result_callbacks", "foreign_keys", "full_column_names",
	"fullfsync", "ignore_check_constraints", "journal_size_limit",
	"legacy_alter_table", "locking_mode", "max_page_count", "mmap_size",
	"query_only", "read_uncommitted", "recursive_triggers",
	"reverse_unordered_selects", "secure_delete", "short_column_names",
	"soft_heap_limit", "synchronous", "temp_store", "threads",
	"trusted_schema", "wal_autocheckpoint", "writable_schema",
}

// Settings are what a connection had set when Read looked.
type Settings struct {
	inMemory bool
	values   map[string]string
}

// Read returns the settings of conn.
func Read(ctx context.Context, conn *sql.Conn) (Settings, error) {
	var file string
	err := conn.QueryRowContext(ctx,
		"SELECT file FROM pragma_database_list WHERE name = 'main'").
		Scan(&file)
	if err != nil {
		return Settings{}, fmt.Errorf("find the database's file: %w", err)
	}
	found := Settings{inMemory: file == "", values: map[string]string{}}
	for _, name := range found.toKeep() {
		value, err := read(ctx, conn, name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Settings{}, fmt.Errorf("read %s: %w", name, err)
		}
		found.values[name] = value
	}
	return found, nil
}

// toKeep adds journal_mode for a database in memory only. In a file, WAL
// belongs to the database, and a migration may have chosen it for good.
func (settings Settings) toKeep() []string {
	if settings.inMemory {
		return append([]string{"journal_mode"}, settable...)
	}
	return settable
}

// Renew replaces conn, the one connection of pool, with a new one, and
// gives that the settings in before that the pool's own options do not. It
// returns the connection to go on with. A database in memory goes when
// its connection does, so there the settings are put back on conn itself.
//
// It does not end with ctx, which may be why the migration failed. If it
// fails, no connection with a migration's settings is left in the pool.
func (before Settings) Renew(
	ctx context.Context, pool *sql.DB, conn *sql.Conn,
) (*sql.Conn, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
	defer cancel()
	if !before.inMemory {
		Drop(conn)
		fresh, err := pool.Conn(ctx)
		if err != nil {
			return conn, fmt.Errorf("connect again: %w", err)
		}
		conn = fresh
	}
	if err := before.Restore(ctx, conn); err != nil {
		Drop(conn)
		return conn, err
	}
	return conn, nil
}

// Drop closes conn for good, where Close would give it back to its pool as
// it is. An ErrBadConn is how database/sql is told so.
func Drop(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// Restore puts the settings in before back on conn, all but
// hard_heap_limit. Renew is surer, because it needs no list.
func (before Settings) Restore(ctx context.Context, conn *sql.Conn) error {
	for _, name := range before.toKeep() {
		want, known := before.values[name]
		if !known {
			continue
		}
		value, err := read(ctx, conn, name)
		if err == nil && value != want {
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
