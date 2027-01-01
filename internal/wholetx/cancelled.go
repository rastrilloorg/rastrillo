package wholetx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
)

// OnlyCancelled is whether err, and each of those it joins, is of work that
// was cancelled.
func OnlyCancelled(err error) bool {
	return only(err, context.Canceled, sql.ErrTxDone)
}

// only is whether err, and each of those it joins, is one of these. It is not
// if there is none.
func only(err error, these ...error) bool {
	switch why := err.(type) {
	case interface{ Unwrap() error }:
		return only(why.Unwrap(), these...)
	case interface{ Unwrap() []error }:
		return len(why.Unwrap()) > 0 && !slices.ContainsFunc(why.Unwrap(),
			func(each error) bool { return !only(each, these...) })
	}
	return slices.ContainsFunc(these,
		func(one error) bool { return errors.Is(err, one) })
}

// dropped is the context's error if work failed for nothing more than that
// its connection was gone, as a driver has it once a statement is cancelled.
// Nothing was committed by then.
func dropped(ctx context.Context, err error) error {
	why := ctx.Err()
	if why != nil && errors.Is(err, driver.ErrBadConn) &&
		only(err, why, sql.ErrTxDone, driver.ErrBadConn) {
		return why
	}
	return err
}

// stopped is the context's error if err, of a transaction's statement, is
// only of that. database/sql ends the transaction too, and may say so first.
func stopped(ctx context.Context, err error) error {
	why := ctx.Err()
	if why == nil || !only(err, why, sql.ErrTxDone) {
		return nil
	}
	return why
}
