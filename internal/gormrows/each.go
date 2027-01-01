package gormrows

import (
	"context"
	"database/sql"
	"maps"
	"reflect"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// answer is what the server said of one row. GORM puts it in told, which
// shares nothing with the app's row: what is still to be sent may have that
// row in it, or point to some of it.
type answer struct {
	one, told part
	columns   []string
}

// each makes the rows of list one at a time, and all of them or none: if one
// fails, so does the transaction they are in. Only an app that has turned off
// the one GORM puts round a Create, and is in none of its own, keeps those
// before it.
//
// It does what GORM does with one statement: it writes all there is to send,
// sends it in the order of list, and then tells the rows what became of them.
// So it makes a row that is in the list twice two times, if no unique column
// has the database find the first. GORM has such lists of what the app's rows
// belong to.
func (made *maker) each(tx *gorm.DB, list []part) {
	total := int64(0)
	defer func() {
		tx.RowsAffected = total
		if result := tx.Statement.Result; result != nil {
			result.RowsAffected = total
			result.Result = summed(total)
		}
	}()
	ready := make([]*whole, len(list))
	for at, one := range list {
		if tx.Error == nil {
			ready[at] = made.write(tx.Statement, one)
		}
	}
	var answers []answer
	for at, one := range list {
		told := one.blank()
		if tx.Error == nil {
			made.send(tx, one, told, ready[at])
		}
		if tx.Error == nil {
			of := answer{one: one, told: told}
			if tx.RowsAffected > 0 {
				of.columns = ready[at].columns
			}
			answers = append(answers, of)
			if made.on == dialect.Postgres && of.anothers(tx.Statement) {
				tx.AddError(errAnothers)
			}
		}
		if tx.Error != nil {
			total = 0
			return
		}
		total += tx.RowsAffected
	}
	for _, each := range answers {
		each.tell(tx.Statement)
	}
}

// blank is one with nothing in it yet.
func (one part) blank() part {
	if one.isMap() {
		row := map[string]any{}
		one.dest, one.value = row, reflect.ValueOf(row)
		return one
	}
	row := reflect.New(one.value.Type())
	one.dest, one.value = row.Interface(), row.Elem()
	return one
}

// tell gives the app's row what the server returned. On MySQL that is only
// the key: a map's always, as GORM does, and a struct's if it came without one.
func (from answer) tell(stmt *gorm.Statement) {
	if row, is := from.one.dest.(map[string]any); is {
		maps.Copy(row, from.told.dest.(map[string]any))
		return
	}
	if stmt.Schema == nil || !from.one.value.CanSet() || from.another(stmt) {
		return
	}
	set := func(name string) {
		field := stmt.Schema.LookUpField(name)
		if field != nil && field.Readable {
			field.ReflectValueOf(stmt.Context, from.one.value).Set(
				field.ReflectValueOf(stmt.Context, from.told.value))
		}
	}
	for _, name := range from.columns {
		set(name)
	}
	key := stmt.Schema.PrioritizedPrimaryField
	if len(from.columns) > 0 || key == nil {
		return
	}
	_, none := key.ValueOf(stmt.Context, from.told.value)
	if _, lacks := key.ValueOf(stmt.Context, from.one.value); lacks && !none {
		set(key.DBName)
	}
}

// another is whether the answer is of another row than the app has in hand.
// The app made that before, and GORM makes it again as what new rows belong
// to, though it may not write the key. They are not to belong to the new one.
// An app that asks for the whole row means that one.
func (from answer) another(stmt *gorm.Statement) bool {
	key := stmt.Schema.PrioritizedPrimaryField
	is := ruleOf(from.one.clauses)
	if key == nil || key.Creatable || !is.ignores || is.remakes {
		return false
	}
	_, lacks := key.ValueOf(stmt.Context, from.one.value)
	return !lacks
}

// naming keeps the names of the columns the server returned.
type naming struct {
	gorm.ConnPool
	columns *[]string
}

func (pool naming) QueryContext(
	ctx context.Context, query string, args ...any,
) (*sql.Rows, error) {
	rows, err := pool.ConnPool.QueryContext(ctx, query, args...)
	if err == nil {
		*pool.columns, _ = rows.Columns() // or GORM finds that it has none
	}
	return rows, err
}
