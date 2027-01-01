package gormrows

import (
	"errors"
	"reflect"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// rule is what the way several rows are sent depends on.
type rule struct {
	ignores, updates, conditional, asks bool
	// remakes is if it asks for all of each row and updates none. GORM then
	// makes a list of structs anew, of the rows the server returned.
	remakes bool
}

func ruleOf(clauses map[string]clause.Clause) rule {
	conflict, is := clauses[onConflict].Expression.(clause.OnConflict)
	returned, asks := clauses[returning]
	asked, known := returned.Expression.(clause.Returning)
	columns := asked.Columns
	return rule{
		ignores:     is && !changes(conflict),
		updates:     is && changes(conflict),
		conditional: is && len(conflict.Where.Exprs) > 0,
		asks:        asks,
		remakes: known && (len(columns) == 0 ||
			len(columns) == 1 && columns[0].Name == "*") &&
			(conflict.DoNothing ||
				!conflict.UpdateAll && len(conflict.DoUpdates) == 0),
	}
}

// changes is whether conflict changes rows that are there. DoNothing goes
// before what there would be to do.
func changes(conflict clause.OnConflict) bool {
	return !conflict.DoNothing && len(conflict.DoUpdates) > 0
}

// own is a copy of clauses whose lists no other has: GORM adds to them where
// they are, and the app's code may change them.
func own(clauses map[string]clause.Clause) map[string]clause.Clause {
	copied := make(map[string]clause.Clause, len(clauses))
	for name, each := range clauses {
		switch is := each.Expression.(type) {
		case clause.OnConflict:
			is.Columns = slices.Clone(is.Columns)
			is.DoUpdates = slices.Clone(is.DoUpdates)
			is.Where.Exprs = slices.Clone(is.Where.Exprs)
			is.TargetWhere.Exprs = slices.Clone(is.TargetWhere.Exprs)
			each.Expression = is
		case clause.Returning:
			is.Columns = slices.Clone(is.Columns)
			each.Expression = is
		}
		copied[name] = each
	}
	return copied
}

var errLate = errors.New("rastrillo: a value changed OnConflict or " +
	"Returning as it was written, which is too late; use Clauses, or the " +
	"field's CreateClauses")

// text is some of a statement as it is sent.
type text struct {
	sql  string
	vars []any
}

// settle writes what is to happen to rows of list that are there already,
// and what is returned, before any of their values. A value is the app's
// code, and could change that for the rows after it. So is one in the rule,
// which may change what comes after it there, for all the rows.
func (made *maker) settle(stmt *gorm.Statement, list []part) {
	_, rest := around(stmt)
	for at := range list {
		if at > 0 && !list[at].isMap() {
			list[at].rules = list[0].rules // they have the same clauses
			continue
		}
		one := list[at]
		one.put(stmt)
		stmt.SQL.Reset()
		stmt.Vars = nil
		for _, name := range rest {
			stmt.Clauses = own(one.clauses)
			stmt.AddClause(one.values)
			if _, is := stmt.Clauses[name]; is {
				stmt.WriteByte(' ')
				stmt.Build(name)
			}
		}
		list[at].rules = text{stmt.SQL.String(), stmt.Vars}
		if stmt.DB.Error != nil {
			return
		}
	}
}

// write is the whole statement for one, and the clauses GORM is to go by
// when it reads the answer. The app's code may use stmt meanwhile, but not
// change what settle was about: it is shown a copy, which must stay as it is.
// What it changes inside an expression is not seen: the app's own rule has
// changed then, as in GORM, and these rows go by what was written, but for
// what an argument only points to.
func (made *maker) write(stmt *gorm.Statement, one part) *whole {
	one.put(stmt)
	first, _ := around(stmt)
	stmt.Clauses = own(one.clauses)
	stmt.SQL.Reset()
	stmt.Vars = nil
	// Postgres's arguments have numbers, and those of the rules have theirs.
	if made.on == dialect.Postgres {
		stmt.Vars = slices.Clone(one.rules.vars)
	}
	stmt.AddClauseIfNotExists(clause.Insert{})
	stmt.AddClause(one.values)
	stmt.Build(first...)
	if stmt.DB.Error == nil && !same(one.clauses, stmt.Clauses) {
		stmt.AddError(errLate)
	}
	stmt.WriteString(one.rules.sql)
	if made.on != dialect.Postgres {
		stmt.Vars = append(stmt.Vars, one.rules.vars...)
	}
	settled := own(one.clauses)
	for _, name := range []string{onConflict, returning} {
		delete(stmt.Clauses, name)
		if part, is := settled[name]; is {
			stmt.Clauses[name] = part
		}
	}
	return &whole{text: text{stmt.SQL.String(), stmt.Vars},
		clauses: stmt.Clauses}
}

// whole is a statement that is ready to be sent.
type whole struct {
	text
	clauses map[string]clause.Clause
	// columns are those the server returned.
	columns []string
}

// around is the names of the clauses up to the values, and of the rest.
func around(stmt *gorm.Statement) (first, rest []string) {
	values := slices.Index(stmt.BuildClauses, "VALUES") + 1
	return stmt.BuildClauses[:values], stmt.BuildClauses[values:]
}

// same is whether two, for all that shows, still says what one does of rows
// that are there already, and of what to return.
func same(one, two map[string]clause.Clause) bool {
	for _, name := range []string{onConflict, returning} {
		first, second := one[name], two[name]
		rule, is := first.Expression.(clause.OnConflict)
		other, also := second.Expression.(clause.OnConflict)
		if is && also {
			if !sameRule(rule, other) {
				return false
			}
			first.Expression, second.Expression = nil, nil
		}
		first.Builder, second.Builder = nil, nil // GORM's, and a func
		if !equal(first, second) {
			return false
		}
	}
	return true
}

func sameRule(one, two clause.OnConflict) bool {
	if !slices.EqualFunc(one.DoUpdates, two.DoUpdates,
		func(first, second clause.Assignment) bool {
			return first.Column == second.Column &&
				equal(first.Value, second.Value)
		}) ||
		!slices.EqualFunc(one.Where.Exprs, two.Where.Exprs, sameExpr) ||
		!slices.EqualFunc(one.TargetWhere.Exprs, two.TargetWhere.Exprs,
			sameExpr) {
		return false
	}
	one.DoUpdates, two.DoUpdates = nil, nil
	one.Where.Exprs, two.Where.Exprs = nil, nil
	one.TargetWhere.Exprs, two.TargetWhere.Exprs = nil, nil
	return equal(one, two)
}

func sameExpr(one, two clause.Expression) bool { return equal(one, two) }

// equal goes by the type of what has a func in it, which is equal to nothing,
// not even itself.
func equal(one, two any) bool {
	return reflect.DeepEqual(one, two) || !reflect.DeepEqual(one, one) &&
		reflect.TypeOf(one) == reflect.TypeOf(two)
}
