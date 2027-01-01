package mysqlpool

import (
	"cmp"
	"context"
	"database/sql/driver"
	"io"
)

// everyRow is what the driver's rows can do.
type everyRow interface {
	driver.RowsNextResultSet
	driver.RowsColumnTypeDatabaseTypeName
	driver.RowsColumnTypeNullable
	driver.RowsColumnTypePrecisionScale
	driver.RowsColumnTypeScanType
}

// rows end when their context does. The driver stops listening for that
// when they are closed, and only then reads what the server has still to
// say: always for QueryRow, which closes them after the first.
type rows struct {
	everyRow
	on *conn
}

func (on *conn) listening(
	inner driver.Rows, err error,
) (driver.Rows, error) {
	if whole, ok := inner.(everyRow); ok && err == nil {
		return rows{whole, on}, nil
	}
	return inner, on.heard(err)
}

func (from rows) Next(row []driver.Value) error {
	return from.on.heard(from.everyRow.Next(row))
}

func (from rows) NextResultSet() error {
	return from.on.heard(from.everyRow.NextResultSet())
}

// Close reads the rest while the driver listens, and has it close them then.
// An error in the rest is the caller's to know of: a later statement of the
// same query may have failed.
func (from rows) Close() error {
	err := from.rest()
	return cmp.Or(err, from.everyRow.Close())
}

func (from rows) rest() error {
	for {
		row, err := make([]driver.Value, len(from.Columns())), error(nil)
		for err == nil {
			err = from.Next(row)
		}
		if err != io.EOF {
			return err
		}
		if !from.HasNextResultSet() {
			return nil
		}
		if err := from.NextResultSet(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func (on *conn) QueryContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Rows, error) {
	if err := on.gone(); err != nil {
		return nil, err
	}
	return on.listening(on.everything.QueryContext(ctx, query, args))
}

// everyStatement is what the driver's prepared statements can do.
type everyStatement interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
	driver.NamedValueChecker
}

type statement struct {
	everyStatement
	on *conn
}

func (on *conn) PrepareContext(
	ctx context.Context, query string,
) (driver.Stmt, error) {
	if err := on.gone(); err != nil {
		return nil, err
	}
	inner, err := on.everything.PrepareContext(ctx, query)
	if whole, ok := inner.(everyStatement); ok && err == nil {
		return statement{whole, on}, nil
	}
	return inner, on.heard(err)
}

func (from statement) QueryContext(
	ctx context.Context, args []driver.NamedValue,
) (driver.Rows, error) {
	if err := from.on.gone(); err != nil {
		return nil, err
	}
	return from.on.listening(from.everyStatement.QueryContext(ctx, args))
}

func (from statement) ExecContext(
	ctx context.Context, args []driver.NamedValue,
) (driver.Result, error) {
	if err := from.on.gone(); err != nil {
		return nil, err
	}
	result, err := from.everyStatement.ExecContext(ctx, args)
	return result, from.on.heard(err)
}
