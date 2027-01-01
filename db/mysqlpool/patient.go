package mysqlpool

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// everything is what the driver's connections can do, and database/sql asks
// for. A wrapper that lacked one would be slower, or behave another way.
type everything interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.NamedValueChecker
	driver.Pinger
	driver.QueryerContext
	driver.SessionResetter
	driver.Validator
}

// conn has a transaction end some time after its context has, even if the
// server says nothing. The driver itself would wait for ever.
type conn struct {
	everything
	// timeouts is whether a lock that takes too long ends a transaction.
	timeouts bool
	readOnly bool
	// begun is whether database/sql has a transaction here, and ended why
	// the server has none any more.
	begun bool
	ended error
}

func patient(inner driver.Conn, timeouts bool) driver.Conn {
	if whole, ok := inner.(everything); ok {
		return &conn{everything: whole, timeouts: timeouts}
	}
	return inner
}

// heard hands on an answer's error. After a failover the old primary may
// still answer, and refuse to write. The error is the caller's, as part of
// what it asked for may be done, but nobody is given the connection again.
func (on *conn) heard(err error) error {
	var told *mysql.MySQLError
	if errors.As(err, &told) {
		switch told.Number {
		case 1290, 1792, 1836: // an option, a transaction, the server
			on.readOnly = true
		case 1205: // a lock took too long
			on.end(err, on.timeouts)
		case 1206, 1213: // too many locks, a deadlock
			on.end(err, true)
		}
	}
	return err
}

func (on *conn) end(why error, ends bool) {
	if ends && on.begun && on.ended == nil {
		on.ended = why
	}
}

// gone refuses what is sent after the server has ended the transaction. MySQL
// itself would save each such statement on its own, for a caller that dropped
// the error or has yet to hear of it. The first error is only quoted, since
// the caller may have done more than can be done again.
func (on *conn) gone() error {
	if on.ended == nil {
		return nil
	}
	return fmt.Errorf("rastrillo/mysqlpool: MySQL ended this transaction "+
		"earlier, and nothing in it is saved: %v", on.ended)
}

func (on *conn) IsValid() bool {
	return !on.readOnly && on.everything.IsValid()
}

func (on *conn) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Result, error) {
	if err := on.gone(); err != nil {
		return nil, err
	}
	result, err := on.everything.ExecContext(ctx, query, args)
	return result, on.heard(err)
}

func (on *conn) BeginTx(
	ctx context.Context, options driver.TxOptions,
) (driver.Tx, error) {
	if _, err := on.everything.BeginTx(ctx, options); err != nil {
		return nil, err
	}
	on.begun, on.ended = true, nil
	return transaction{ctx, on}, nil
}

type transaction struct {
	ctx context.Context
	on  *conn
}

func (tx transaction) Commit() error {
	if err := tx.on.gone(); err != nil {
		return errors.Join(err, tx.end("ROLLBACK"))
	}
	return tx.end("COMMIT")
}

func (tx transaction) Rollback() error { return tx.end("ROLLBACK") }

// end is what the driver does, except that a statement hears when its
// context ends, and closes the connection.
func (tx transaction) end(how string) error {
	ctx, cancel := wholetx.Outlive(tx.ctx)
	defer cancel()
	tx.on.begun, tx.on.ended = false, nil
	_, err := tx.on.ExecContext(ctx, how, nil)
	if errors.Is(err, driver.ErrBadConn) {
		return mysql.ErrInvalidConn // as the driver has it: do not retry
	}
	return err
}
