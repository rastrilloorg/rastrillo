package migrate

import (
	"reflect"
)

// WithPause lets a test stop a MySQL migration between two statements.
var WithPause = withPause

// ServerChecksum is what the ledger on MySQL and Postgres holds.
var ServerChecksum = serverChecksum

// PlainLines is a file as it is run and counted there.
var PlainLines = plainLines

// Prepared is how many statements a Go migration's transaction keeps
// until it ends. database/sql does not say, so this looks inside.
func Prepared(tx Tx) int {
	return reflect.ValueOf(tx.(*guarded).tx).Elem().
		FieldByName("stmts").FieldByName("v").Len()
}
