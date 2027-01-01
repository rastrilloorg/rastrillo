package eventlog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

const writerQuery = `SELECT writer FROM eventlog_writer WHERE id = 1`

// LocalWriter returns this database's durable writer identity, minting
// and persisting one (16 random bytes, base64url) on first use — the
// per-instance identity every mergeable store binds its appends to. A
// hardcoded writer would poison history the first time two edges
// merge; this one is stable for the database's whole life. Safe under
// the single-writer SQLite pool both db paths enforce; a concurrent
// mint from another connection loses the INSERT and reads back the
// winner's identity.
func LocalWriter(ctx context.Context, db *sql.DB) (string, error) {
	if err := sqliteonly.Check(db, "eventlog"); err != nil {
		return "", err
	}
	var writer string
	err := db.QueryRowContext(ctx, writerQuery).Scan(&writer)
	if err == nil {
		return writer, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf(
			"rastrillo/eventlog: read writer identity: %w", err)
	}

	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf(
			"rastrillo/eventlog: mint writer identity: %w", err)
	}
	minted := base64.RawURLEncoding.EncodeToString(raw[:])
	if _, err := db.ExecContext(ctx,
		`INSERT OR IGNORE INTO eventlog_writer (id, writer)
		VALUES (1, ?)`, minted); err != nil {
		return "", fmt.Errorf(
			"rastrillo/eventlog: persist writer identity: %w", err)
	}
	// Read back rather than returning minted: if another connection won
	// the INSERT, its identity is the durable one.
	err = db.QueryRowContext(ctx, writerQuery).Scan(&writer)
	if err != nil {
		return "", fmt.Errorf(
			"rastrillo/eventlog: reread writer identity: %w", err)
	}
	return writer, nil
}
