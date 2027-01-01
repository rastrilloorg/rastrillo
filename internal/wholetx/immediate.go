package wholetx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
)

// Immediate runs work in a transaction on SQLite, and takes the write lock
// before the first read. A plain BEGIN takes it at the first write, and that
// write then fails if another process wrote after the read. commit is the
// context of the COMMIT.
func Immediate(
	ctx, commit context.Context, database *sql.DB,
	work func(conn *sql.Conn) error,
) error {
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		if ctx.Err() != nil {
			neverBegan(ctx, conn)
		}
		return err
	}
	committed := false
	defer func() {
		if !committed {
			rollBack(ctx, conn)
		}
	}()
	if err := work(conn); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = conn.ExecContext(commit, "COMMIT")
	committed = err == nil
	return err
}

// rollBack runs even when ctx has ended, and throws the connection away
// if it fails: the pool would otherwise hand on its one writer with the
// write lock held.
func rollBack(ctx context.Context, conn *sql.Conn) {
	_, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if err != nil {
		conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

// neverBegan ends the transaction of a BEGIN that says it was cancelled,
// which can still have begun one. When it did not, there is nothing to
// roll back, and the connection is as good as before.
func neverBegan(ctx context.Context, conn *sql.Conn) {
	_, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if err != nil &&
		!strings.Contains(err.Error(), "no transaction is active") {
		conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}
