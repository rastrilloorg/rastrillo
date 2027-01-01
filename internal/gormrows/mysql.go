package gormrows

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// ignored is what MySQL reports as the new row's id when there was one
// already. No table counts this far, and 0 is what a table that does not
// count its rows always reports.
const ignored uint64 = 0xF1E1D1C1B1A19181

// conflictsOnMySQL has an INSERT say if its row was there already. Its id,
// too: MySQL gives that only for a row it has changed. DoNothing does
// nothing, as on the others, where GORM's for MySQL goes by the updates.
func conflictsOnMySQL(orm *gorm.DB) error {
	update := orm.ClauseBuilders[onConflict]
	if update == nil {
		return errors.New("rastrillo: the dialector is not GORM's for MySQL")
	}
	orm.ClauseBuilders[onConflict] = func(
		part clause.Clause, builder clause.Builder,
	) {
		stmt, ok := builder.(*gorm.Statement)
		conflict, is := part.Expression.(clause.OnConflict)
		if ok && is && conditional(conflict) {
			stmt.AddError(errCondition) // and GORM sends nothing
			return
		}
		if !ok || !is || stmt.Schema == nil && !conflict.DoNothing {
			update(part, builder)
			return
		}
		var key *schema.Field
		if stmt.Schema != nil {
			key = stmt.Schema.PrioritizedPrimaryField
		}
		if changes(conflict) {
			update(part, builder)
			if key != nil && key.AutoIncrement && !sets(conflict, key) {
				builder.WriteByte(',')
				builder.WriteQuoted(key.DBName)
				builder.WriteString("=LAST_INSERT_ID(")
				builder.WriteQuoted(key.DBName)
				builder.WriteByte(')')
			}
			return
		}
		if name := someColumn(stmt, key); name != "" {
			keepRow(builder, name)
			return
		}
		stmt.AddError(fmt.Errorf("rastrillo: DoNothing on MySQL needs a "+
			"column, and the row has none: %w", gorm.ErrModelValueRequired))
	}
	return nil
}

// someColumn is one the table has: the key, or without a model one that the
// row has something for.
func someColumn(stmt *gorm.Statement, key *schema.Field) string {
	if key != nil {
		return key.DBName
	}
	if stmt.Schema != nil && len(stmt.Schema.DBNames) > 0 {
		return stmt.Schema.DBNames[0]
	}
	values, _ := stmt.Clauses["VALUES"].Expression.(clause.Values)
	if len(values.Columns) > 0 {
		return values.Columns[0].Name
	}
	return ""
}

// keepRow gives the row what it has in column name, whichever way the IF
// goes.
func keepRow(builder clause.Builder, name string) {
	builder.WriteString("ON DUPLICATE KEY UPDATE ")
	builder.WriteQuoted(name)
	builder.WriteString("=IF(LAST_INSERT_ID(" +
		strconv.FormatUint(ignored, 10) + ")=0,")
	builder.WriteQuoted(name)
	builder.WriteByte(',')
	builder.WriteQuoted(name)
	builder.WriteByte(')')
}

var errCondition = errors.New("rastrillo: MySQL cannot update a row that " +
	"is there only on a condition, by a Where or TargetWhere of OnConflict; " +
	"read the row and decide in Exclusive")

// conditional is whether GORM would leave out a condition on MySQL, unless
// nothing was to be done in any case.
func conditional(conflict clause.OnConflict) bool {
	return len(conflict.TargetWhere.Exprs) > 0 ||
		len(conflict.Where.Exprs) > 0 && !conflict.DoNothing
}

func sets(conflict clause.OnConflict, key *schema.Field) bool {
	for _, assignment := range conflict.DoUpdates {
		if name := assignment.Column.Name; name == key.DBName ||
			name == key.Name {
			return true
		}
	}
	return false
}

// unclearOnMySQL is whether one count and one id would not do for list. GORM
// counts up from the first id, and only for rows that came without one. With
// maps it does so for all of them, whatever ids they came with, and without a
// model it does not know which column that is. A row that is in the list again
// has one by then, and would leave its second to the next.
func unclearOnMySQL(tx *gorm.DB, whole part, list []part) bool {
	in, is := tx.Statement.Schema, ruleOf(whole.clauses)
	if in == nil || is.ignores || ignoring(whole.clauses) {
		return true
	}
	key := in.PrioritizedPrimaryField
	if key == nil || !key.AutoIncrement || !key.Readable {
		return false // no row is told an id
	}
	if list[0].isMap() {
		return true
	}
	var with, without, again bool
	seen := map[any]bool{}
	for _, one := range list {
		_, zero := key.ValueOf(tx.Statement.Context, one.value)
		with, without = with || !zero, without || zero
		if one.value.CanAddr() {
			row := one.value.Addr().Interface()
			again, seen[row] = again || seen[row], true
		}
	}
	return without && (with || again || is.updates || gaps(tx, key))
}

// ignoring is whether it is INSERT IGNORE, which leaves out rows and does not
// say which.
func ignoring(clauses map[string]clause.Clause) bool {
	insert, _ := clauses["INSERT"].Expression.(clause.Insert)
	return strings.Contains(strings.ToUpper(insert.Modifier), "IGNORE")
}

// gaps is whether the ids MySQL gives to several rows are further apart
// than GORM takes them to be. A server with a replica that also takes writes
// may be set up so. It is asked each time, since the next connection may be
// to another server.
func gaps(tx *gorm.DB, key *schema.Field) bool {
	step, err := stepOf(tx.Statement.Context,
		direct(tx.Statement.ConnPool))
	return tx.AddError(err) == nil && step != key.AutoIncrementIncrement
}

// stepOf does not use QueryRow: GORM's prepared statements give an empty
// sql.Row when they fail, and Scan panics on it.
func stepOf(ctx context.Context, pool gorm.ConnPool) (step int64, err error) {
	rows, err := pool.QueryContext(ctx, `SELECT @@auto_increment_increment`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		err = errors.Join(err, rows.Scan(&step))
	}
	return step, errors.Join(err, rows.Err())
}

// telling hands on how many rows were made or updated.
type telling struct {
	gorm.ConnPool
	many int64
}

func (pool telling) ExecContext(
	ctx context.Context, query string, args ...any,
) (sql.Result, error) {
	result, err := pool.ConnPool.ExecContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	if id, err := result.LastInsertId(); err == nil && uint64(id) == ignored {
		return none{}, nil
	}
	return updated{result, pool.many}, nil
}

// updated is because MySQL counts a row twice if it was there and changes.
type updated struct {
	sql.Result
	many int64
}

func (rows updated) RowsAffected() (int64, error) {
	count, err := rows.Result.RowsAffected()
	return min(count, rows.many), err
}

type none struct{}

func (none) LastInsertId() (int64, error) { return 0, nil }
func (none) RowsAffected() (int64, error) { return 0, nil }
