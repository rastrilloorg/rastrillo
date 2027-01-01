// Package dialect tells Rastrillo's packages which database they were
// given, and holds the few things that differ between SQLite, MySQL and
// Postgres in several of them. It is not a query builder: a package
// writes its own SQL, and where one statement cannot serve all three it
// has them side by side.
//
// It links no driver, so an app on one database does not carry the
// others'.
package dialect

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

// Dialect is one of the databases Rastrillo works on. The zero value is
// SQLite.
type Dialect int

const (
	SQLite Dialect = iota
	MySQL
	Postgres
)

func (on Dialect) String() string {
	switch on {
	case SQLite:
		return "sqlite"
	case MySQL:
		return "mysql"
	case Postgres:
		return "postgres"
	}
	return fmt.Sprintf("dialect(%d)", int(on))
}

// Marker is implemented by the drivers of the pools db/mysqlpool and
// db/postgrespool open.
type Marker interface{ RastrilloDialect() string }

// Of names the database behind a pool. A MySQL or Postgres pool must
// come from db/mysqlpool or db/postgrespool, which set the time zone,
// strictness and character set the packages rely on; one opened another
// way is an error, since a wrong setting would only show as wrong data. So
// is one whose driver is wrapped, for tracing say. Any other driver is taken
// to be SQLite's, wrapped or not.
func Of(database *sql.DB) (Dialect, error) {
	if database == nil {
		return SQLite, errors.New("rastrillo/dialect: no database")
	}
	named := database.Driver()
	marker, ok := named.(Marker)
	if !ok {
		if by := opener(reflect.ValueOf(named), 8); by != "" {
			return SQLite, fmt.Errorf("rastrillo/dialect: open this "+
				"database with %s, so its connections have the settings "+
				"Rastrillo's packages rely on", by)
		}
		return SQLite, nil
	}
	for _, on := range []Dialect{SQLite, MySQL, Postgres} {
		if on.String() == marker.RastrilloDialect() {
			return on, nil
		}
	}
	return SQLite, fmt.Errorf("rastrillo/dialect: unknown database %q",
		marker.RastrilloDialect())
}

// Table is the name a framework table has on this database. MySQL and
// Postgres databases are often shared with another app, which may well
// have a table called sessions, so there every name starts with
// rastrillo_. SQLite keeps the names it has always had.
func (on Dialect) Table(name string) string {
	if on == SQLite || strings.HasPrefix(name, "rastrillo_") {
		return name
	}
	return "rastrillo_" + name
}

// In is a list of count placeholders, for the right side of IN. An
// empty list matches nothing, and so does NULL.
func (on Dialect) In(count int) string {
	if count == 0 {
		return "(NULL)"
	}
	return "(" + strings.Repeat("?, ", count-1) + "?)"
}

// Bind turns the ? placeholders of query into the ones the database
// reads: $1, $2 and so on for Postgres. Question marks in quotes and
// comments are left alone.
func (on Dialect) Bind(query string) string {
	if on != Postgres || !strings.Contains(query, "?") {
		return query
	}
	count := 0
	return outsideQuotes(query, on.rules(), func(rest string) (string, int) {
		if rest[0] != '?' {
			return "", 0
		}
		count++
		return fmt.Sprintf("$%d", count), 1
	})
}

// special is a table or another name as SQL takes them.
var special = regexp.MustCompile(
	`^(?:\{([a-z][a-z0-9_]*)\}|\[([a-z][a-z0-9_]*)\])`)

// SQL is query for this database: a table in braces, as in {sessions},
// becomes the name Table gives it, a name in brackets, as in [key], is
// quoted, for the words one of the databases reserves, and the
// placeholders are Bind's. What is in quotes or a comment is left alone.
//
// On MySQL it panics if that depends on the connection's sql_mode, as it may
// with a backslash in quotes: '\', '{name}' is two strings under
// NO_BACKSLASH_ESCAPES, and otherwise one and some SQL. Pass such text as an
// argument.
func (on Dialect) SQL(query string) string {
	out := on.named(query, on.rules())
	if on == MySQL && strings.Contains(query, `\`) {
		for _, modes := range [][2]bool{{false, true}, {true, false},
			{true, true}} {
			if on.named(query, sqltext.MySQLQuoting(
				modes[0], modes[1])) != out {
				panic("dialect: what is in quotes here depends on MySQL's " +
					"sql_mode; pass text that has a backslash as an " +
					"argument: " + query)
			}
		}
	}
	return on.Bind(out)
}

// named is query with the names in it as SQL says.
func (on Dialect) named(query string, rules sqltext.Rules) string {
	return outsideQuotes(query, rules, func(rest string) (string, int) {
		if rest[0] != '{' && rest[0] != '[' {
			return "", 0
		}
		found := special.FindStringSubmatch(rest)
		switch {
		case found == nil:
			return "", 0
		case found[1] != "":
			return on.Table(found[1]), len(found[0])
		case on == MySQL:
			return "`" + found[2] + "`", len(found[0])
		}
		return `"` + found[2] + `"`, len(found[0])
	})
}

// outsideQuotes rewrites query with replace, which is asked at every word
// and sign that is not in quotes or a comment, and answers with some text
// and the length of what it stands for, or 0 to leave it as it is.
func outsideQuotes(
	query string, rules sqltext.Rules,
	replace func(rest string) (string, int),
) string {
	var out strings.Builder
	for query != "" {
		length, kind := rules.Next(query)
		text := query[:length]
		if kind == sqltext.Code {
			if put, stands := replace(query); stands > 0 {
				text, length = put, stands
			}
		}
		out.WriteString(text)
		query = query[length:]
	}
	return out.String()
}

func (on Dialect) rules() sqltext.Rules {
	switch on {
	case MySQL:
		return sqltext.MySQL
	case Postgres:
		return sqltext.Postgres
	}
	return sqltext.SQLite
}
