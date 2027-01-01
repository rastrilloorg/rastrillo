package migrate

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// thing is a table whose rows stay changed when a transaction is rolled
// back, or something that a statement can reach such a table through.
type thing struct {
	schema, name string
	// here says it is in the database being migrated.
	here bool
	// kind is the table's engine, and body what is behind the rest, empty
	// if this login may not see it.
	kind, body string
}

const notOurs = ` NOT IN ('mysql', 'sys', 'performance_schema',
	'information_schema')`

const stuckTables = `SELECT table_schema, table_name,
	table_schema = DATABASE(), engine, '' FROM information_schema.tables
	WHERE table_type = 'BASE TABLE' AND engine <> 'InnoDB'
	AND table_schema` + notOurs

// A view, a trigger on a table, or a function.
const waysThrough = `SELECT table_schema, table_name,
	table_schema = DATABASE(), '', COALESCE(view_definition, '')
	FROM information_schema.views WHERE table_schema` + notOurs + `
	UNION ALL SELECT event_object_schema, event_object_table,
	event_object_schema = DATABASE(), '', COALESCE(action_statement, '')
	FROM information_schema.triggers WHERE event_object_schema` + notOurs + `
	UNION ALL SELECT routine_schema, routine_name,
	routine_schema = DATABASE(), '', COALESCE(routine_definition, '')
	FROM information_schema.routines WHERE routine_schema` + notOurs

func things(ctx context.Context, tx Tx, query string) ([]thing, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []thing
	for rows.Next() {
		var each thing
		err := rows.Scan(&each.schema, &each.name, &each.here, &each.kind,
			&each.body)
		if err != nil {
			return nil, err
		}
		out = append(out, each)
	}
	return out, rows.Err()
}

// in is whether text can mean it: a thing of another database has that
// one's name beside its own, or is behind something that is there too.
func (each thing) in(text string) bool {
	return says(text, each.name) && (each.here || says(text, each.schema))
}

func says(text, name string) bool {
	return regexp.MustCompile(`(?i)(?:^|[^\w$])` +
		regexp.QuoteMeta(name) + `(?:[^\w$]|$)`).MatchString(text)
}

// undoable refuses statements that change what a rollback would not undo.
type undoable struct {
	asked  bool
	tables []thing
	ways   []thing
}

func (check *undoable) ask(ctx context.Context, tx Tx) (err error) {
	if check.asked {
		return nil
	}
	if check.tables, err = things(ctx, tx, stuckTables); err != nil {
		return err
	}
	if check.ways, err = things(ctx, tx, waysThrough); err != nil {
		return err
	}
	check.asked = true
	return nil
}

// refuse follows a statement to all that it can change. A name is enough,
// even one that is a column's here, since the cost of a wrong guess is
// only that the person has to do it another way.
func (check *undoable) refuse(
	ctx context.Context, tx Tx, each statement,
) error {
	if err := check.ask(ctx, tx); err != nil {
		return err
	}
	reached := each.bare
	ways := slices.Clone(check.ways)
	for {
		index := slices.IndexFunc(ways, func(way thing) bool {
			return way.in(reached)
		})
		if index < 0 {
			break
		}
		way := ways[index]
		if way.body == "" {
			return fmt.Errorf("it uses %s, and this login may not see what "+
				"that does; grant it SHOW VIEW and SHOW_ROUTINE, or do "+
				"without", way.name)
		}
		// Names in there are of its own database.
		reached += " " + way.schema + " " + way.body
		ways = slices.Delete(ways, index, index+1)
	}
	for _, table := range check.tables {
		if table.in(reached) {
			return fmt.Errorf("the table %s uses %s, which cannot undo a "+
				"change; before you migrate, run ALTER TABLE %s ENGINE = "+
				"InnoDB", table.name, table.kind, table.name)
		}
	}
	return nil
}

// ownInnoDB refuses tables of the framework's that were there already and
// that locks and rollbacks would do nothing for.
func ownInnoDB(ctx context.Context, tx Tx) error {
	tables, err := things(ctx, tx, stuckTables+` AND table_schema =
		DATABASE() AND LEFT(table_name, 10) = 'rastrillo_'`)
	for _, table := range tables {
		err = errors.Join(err, fmt.Errorf("migrate: the table %s uses %s, "+
			"and Rastrillo needs InnoDB", table.name, table.kind))
	}
	return err
}
