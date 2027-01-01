// Package gormrows has GORM's Create say which rows it made, and tell each
// its own id, on MySQL and Postgres.
//
// GORM sends several rows as one statement, and goes by the answer. MySQL's
// has one count and one id for all of them, and Postgres leaves out rows that
// were there already without saying which. Where that is not enough, rows are
// sent one at a time. If one fails, the transaction they are in fails, for
// the app may not take some of them for all or for none.
//
// Rastrillo's MySQL connections count the rows an UPDATE matched, as SQLite
// and Postgres do. MySQL then also counts one for an INSERT that found its
// row there, so DoNothing would seem to have made it.
//
// An app's own code runs as GORM writes a statement: a field may ask the
// database for its value, or add to the statement. It finds everything as
// GORM has it, once for each row, and before any row is sent. What is written
// is then sent from a copy of the statement, and only the copy is changed.
package gormrows

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/dialect"
)

const (
	onConflict = "ON CONFLICT"
	returning  = "RETURNING"
)

// Correct changes how orm, which is on a server, creates rows.
func Correct(orm *gorm.DB, on dialect.Dialect) error {
	create := orm.Callback().Create()
	made := &maker{plain: create.Get("gorm:create"), on: on}
	raw := orm.Callback().Raw()
	exec := raw.Get("gorm:raw")
	if made.plain == nil || exec == nil {
		return errors.New("rastrillo: the dialector is not one of GORM's")
	}
	if on == dialect.MySQL {
		if err := conflictsOnMySQL(orm); err != nil {
			return err
		}
	}
	orm.NowFunc = clock(orm.NowFunc, on)
	return errors.Join(keepWhy(orm),
		// Before GORM begins, for if it panicked then nothing would end.
		create.Before("*").Register("rastrillo:nil", nilMap),
		create.Replace("gorm:create", made.create),
		raw.Replace("gorm:raw", made.goBack(exec)))
}

type maker struct {
	plain func(*gorm.DB)
	on    dialect.Dialect
}

// create does what GORM's own does, in the same order, but may write and send
// a statement for each row.
func (made *maker) create(tx *gorm.DB) {
	stmt := tx.Statement
	if tx.Error != nil || tx.DryRun || stmt.SQL.Len() > 0 {
		made.plain(tx)
		return
	}
	made.bring(stmt)
	whole, list := rowsIn(tx).parts()
	defer whole.put(stmt)
	if tx.Error != nil {
		return
	}
	apart := made.unclear(tx, whole, list)
	if apart {
		made.askOwning(stmt, list)
	} else {
		list = []part{whole}
	}
	if tx.Error == nil {
		made.settle(stmt, list)
	}
	switch {
	case tx.Error != nil:
	case apart:
		made.each(tx, list)
	default:
		one := list[0]
		if ready := made.write(stmt, one); tx.Error == nil {
			made.send(tx, one, one, ready)
		}
	}
	if apart && tx.Error != nil || errors.Is(tx.Error, errCondition) ||
		errors.Is(tx.Error, errLate) {
		// Some rows may be there, or a hook may have made something, or the
		// row may belong to one that is there.
		made.fail(stmt.Context, stmt.ConnPool, tx.Error)
	}
}

// bring adds what the model's own fields have to say, and on Postgres the
// columns it is to return.
func (made *maker) bring(stmt *gorm.Statement) {
	if stmt.Schema == nil {
		return
	}
	if !stmt.Unscoped {
		for _, part := range stmt.Schema.CreateClauses {
			stmt.AddClause(part)
		}
	}
	if _, asked := stmt.Clauses[returning]; asked ||
		made.on != dialect.Postgres {
		return
	}
	var columns []clause.Column
	for _, field := range stmt.Schema.FieldsWithDefaultDBValue {
		if field.Readable {
			columns = append(columns, clause.Column{Name: field.DBName})
		}
	}
	if len(columns) > 0 {
		stmt.AddClause(clause.Returning{Columns: columns})
	}
}

// unclear is whether the answer to one statement for all of list would not do.
func (made *maker) unclear(tx *gorm.DB, whole part, list []part) bool {
	if uneven(list) {
		return true
	}
	if made.on == dialect.MySQL {
		return len(list) > 1 && unclearOnMySQL(tx, whole, list)
	}
	return unclearOnPostgres(whole, list)
}

// send has GORM send the statement for one, and put the answer in told.
func (made *maker) send(tx *gorm.DB, one, told part, ready *whole) {
	stmt := tx.Statement
	one.put(stmt)
	tx.RowsAffected = 0
	stmt.SQL.Reset()
	stmt.SQL.WriteString(ready.sql)
	stmt.Vars, stmt.Clauses = ready.vars, ready.clauses
	// A value the driver has yet to ask for may still have tx.
	sending := tx.Session(&gorm.Session{}).Clauses()
	told.put(sending.Statement)
	sending.Statement.ConnPool = direct(stmt.ConnPool)
	if made.on == dialect.MySQL {
		sending.Statement.ConnPool = telling{sending.Statement.ConnPool,
			int64(one.many)}
	} else {
		sending.Statement.ConnPool = naming{sending.Statement.ConnPool,
			&ready.columns}
	}
	sending.Statement.Unscoped = true // or GORM would ask the fields again
	made.plain(sending)
	tx.RowsAffected = sending.RowsAffected
	if tx.Error == nil {
		tx.Error = sending.Error
	} else if sending.Error != nil {
		tx.Error = errors.Join(sending.Error, tx.Error)
	}
}

// summed is the result of several statements.
type summed int64

func (total summed) RowsAffected() (int64, error) { return int64(total), nil }
func (summed) LastInsertId() (int64, error) {
	return 0, errors.New("rastrillo: the rows were sent one at a time, " +
		"and each has its own id")
}

// unclearOnPostgres is whether GORM would tell what the server answers to the
// wrong rows. It leaves out those that were there already, and GORM then
// tells the first that lacks something. To maps it adds others. Where it
// makes a list anew, the rows that were not made are gone from it, as on
// SQLite, and nothing is then saved as belonging to them.
func unclearOnPostgres(whole part, list []part) bool {
	is := ruleOf(whole.clauses)
	if len(list) == 0 || !is.asks {
		return false
	}
	return list[0].isMap() || !is.remakes && (is.ignores || is.conditional)
}
