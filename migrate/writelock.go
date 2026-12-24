package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/walopen"
)

const (
	// patience is how long one migration of another start may take.
	patience = 30 * time.Second

	pause = 20 * time.Millisecond
)

// waitForLock runs statement, which takes the write lock, and tries again
// while another process has that lock. A start that finds another one
// migrating waits for as long as that one gets on: each new row in the
// ledger gives it another 30 seconds.
//
// It tries by itself and not through SQLite's busy timeout, which goes on
// after ctx has ended.
func waitForLock(
	ctx context.Context, conn *sql.Conn, statement string,
) (err error) {
	var timeout int
	err = conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout)
	if err != nil {
		return err
	}
	// Before the change: a context that ends just then makes the driver
	// report an error for a statement that has run.
	defer func() {
		detached := context.WithoutCancel(ctx)
		restoreErr := setBusyTimeout(detached, conn, timeout)
		if restoreErr != nil {
			evict(conn)
			if err == nil {
				err = restoreErr
			}
		}
	}()
	if err := setBusyTimeout(ctx, conn, 0); err != nil {
		return err
	}
	return keepTrying(ctx, conn, statement)
}

func keepTrying(
	ctx context.Context, conn *sql.Conn, statement string,
) error {
	recorded := ledgerRows(ctx, conn)
	deadline := time.Now().Add(patience)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Detached, because the driver can report that ctx ended for a
		// statement that has run, and the transaction would stay open. With
		// a busy timeout of 0 it does not block.
		_, err := conn.ExecContext(context.WithoutCancel(ctx), statement)
		if !walopen.Locked(err) {
			return err
		}
		if now := ledgerRows(ctx, conn); now > recorded {
			recorded, deadline = now, time.Now().Add(patience)
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("another process holds the database's write "+
				"lock, and has finished no migration for %s. Wait until it "+
				"is done, or stop it, and start this app again: %w",
				patience, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

func setBusyTimeout(
	ctx context.Context, conn *sql.Conn, milliseconds int,
) error {
	_, err := conn.ExecContext(ctx,
		fmt.Sprintf("PRAGMA busy_timeout = %d", milliseconds))
	return err
}

// ledgerRows is how many migrations have been recorded, and 0 when the
// ledger cannot be read, which is no progress: another process may not have
// made it yet.
func ledgerRows(ctx context.Context, conn *sql.Conn) (count int) {
	_ = conn.QueryRowContext(ctx,
		"SELECT count(*) FROM rastrillo_migrations").Scan(&count)
	return count
}
