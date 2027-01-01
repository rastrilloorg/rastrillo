package gormrows

import (
	"errors"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// owning are the fields that what belongs to a row refers to it by: its key,
// and any other that a relation of the model names.
func owning(stmt *gorm.Statement) (fields []*schema.Field) {
	named := slices.Clone(stmt.Schema.PrimaryFields)
	for _, relation := range stmt.Schema.Relationships.Relations {
		for _, each := range relation.References {
			if each.OwnPrimaryKey {
				named = append(named, each.PrimaryKey)
			}
		}
	}
	for _, field := range stmt.Schema.Fields { // always in the same order
		if slices.Contains(named, field) {
			fields = append(fields, field)
		}
	}
	return fields
}

// askOwning has Postgres return those fields of the rows in list, which are
// sent one at a time, also if the app asks for others only. A row may be
// there already, and have others than the app has in hand.
func (made *maker) askOwning(stmt *gorm.Statement, list []part) {
	if made.on != dialect.Postgres || stmt.Schema == nil ||
		len(list) == 0 || list[0].isMap() {
		return
	}
	clauses := list[0].clauses // all of them have these
	asks := clauses[returning]
	asked, is := asks.Expression.(clause.Returning)
	if !is || len(asked.Columns) == 0 || asked.Columns[0].Name == "*" {
		return
	}
	for _, field := range owning(stmt) {
		if field.Readable && !slices.ContainsFunc(asked.Columns,
			func(one clause.Column) bool {
				return one == clause.Column{Name: field.DBName}
			}) {
			asked.Columns = append(asked.Columns,
				clause.Column{Name: field.DBName})
		}
	}
	asks.Expression = asked
	clauses[returning] = asks
}

var errAnothers = errors.New("rastrillo: a row has the id, or what else a " +
	"relation goes by, of another that it is a copy of: the app left that " +
	"out of what is sent, and the database did not return the row's own, so " +
	"what belongs to it would be saved as the other's; create the rows with " +
	"no id and with Omit(clause.Associations), and then what belongs to " +
	"those that were made")

// anothers is whether the app's row has in one of those fields what was not
// sent, nor returned to it, so that it may be another row's.
func (from answer) anothers(stmt *gorm.Statement) bool {
	if stmt.Schema == nil || from.one.isMap() || from.another(stmt) {
		return false
	}
	told := from.one.value.CanSet()
	return slices.ContainsFunc(owning(stmt), func(field *schema.Field) bool {
		if told && field.Readable &&
			slices.Contains(from.columns, field.DBName) ||
			slices.ContainsFunc(from.one.values.Columns,
				func(sent clause.Column) bool {
					return sent.Name == field.DBName
				}) {
			return false
		}
		_, lacks := field.ValueOf(stmt.Context, from.one.value)
		return !lacks
	})
}
