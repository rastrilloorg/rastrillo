package gormrows

import (
	"fmt"
	"reflect"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
)

// part is what one statement makes: many rows, or one of them.
type part struct {
	// dest and value are what GORM has for the rows.
	dest    any
	value   reflect.Value
	clauses map[string]clause.Clause
	values  clause.Values
	many    int
	rules   text
}

// put has stmt be about one.
func (one part) put(stmt *gorm.Statement) {
	stmt.Dest, stmt.ReflectValue = one.dest, one.value
}

func (one part) isMap() bool {
	_, is := one.dest.(map[string]any)
	return is
}

// nilMap refuses a map that is nil, for GORM panics when it puts the row's id
// in it.
func nilMap(tx *gorm.DB) {
	switch one := tx.Statement.Dest.(type) {
	case map[string]any:
		if one == nil {
			tx.AddError(fmt.Errorf("rastrillo: the map is nil: %w",
				gorm.ErrInvalidData))
		}
	case *map[string]any:
		if one != nil && *one == nil {
			*one = map[string]any{}
		}
	}
}

// given is what the app has asked Create to make.
type given struct {
	stmt *gorm.Statement
	// now is the time all the rows have, as in one statement of GORM's.
	now time.Time
	// clauses are as they were before GORM converted anything.
	clauses map[string]clause.Clause
}

func rowsIn(tx *gorm.DB) given {
	return given{tx.Statement, tx.NowFunc(), tx.Statement.Clauses}
}

// parts takes a Create apart: all of it, and each row if it has a list.
//
// GORM turns the app's rows into values once, for it fills in defaults and
// times as it does. Maps it leaves as they are, and each is asked for its own
// columns, since what a map leaves out would otherwise be NULL.
func (rows given) parts() (whole part, list []part) {
	stmt := rows.stmt
	maps, are := mapsOf(stmt)
	whole = rows.convert(stmt.Dest, stmt.ReflectValue)
	if are {
		for _, each := range maps {
			list = append(list, rows.convert(each, reflect.ValueOf(each)))
		}
		whole.many = len(list)
		return whole, list
	}
	many := whole.value
	if many.Kind() != reflect.Slice && many.Kind() != reflect.Array ||
		len(whole.values.Values) != many.Len() {
		return whole, nil
	}
	whole.many = many.Len()
	for at := range many.Len() {
		one := whole
		one.many = 1
		one.value = reflect.Indirect(many.Index(at))
		if one.value.CanAddr() {
			one.dest = one.value.Addr().Interface()
		}
		one.values.Values = whole.values.Values[at : at+1]
		list = append(list, one)
	}
	return whole, list
}

// mapsOf is the maps in a list, of which none is nil afterwards.
func mapsOf(stmt *gorm.Statement) (list []map[string]any, are bool) {
	list, are = stmt.Dest.([]map[string]any)
	if at, ok := stmt.Dest.(*[]map[string]any); ok && at != nil {
		list, are = *at, true
	}
	for at, each := range list {
		if each == nil { // as for nilMap
			list[at] = map[string]any{}
		}
	}
	return list, are
}

// convert has GORM turn dest into values. With UpdateAll it also chooses the
// columns to update, and there may be none. GORM does it to the statement
// itself, since that is where Save says that times are to be set, once.
func (rows given) convert(dest any, value reflect.Value) part {
	stmt, app := rows.stmt, rows.stmt.DB.Config
	config := *app
	config.NowFunc = func() time.Time { return rows.now }
	stmt.DB.Config = &config
	defer func() { stmt.DB.Config = app }()
	stmt.Dest, stmt.ReflectValue = dest, value
	stmt.Clauses = own(rows.clauses)
	values := callbacks.ConvertToCreateValues(stmt)
	return part{dest: dest, value: value, clauses: stmt.Clauses,
		values: values, many: 1}
}

// uneven is whether several rows cannot be one statement: if there is no
// column to give them anything in, or if they are maps that have different
// ones.
func uneven(list []part) bool {
	if len(list) < 2 {
		return false
	}
	first := list[0].values.Columns
	return len(first) == 0 || slices.ContainsFunc(list,
		func(one part) bool {
			return !slices.Equal(one.values.Columns, first)
		})
}
