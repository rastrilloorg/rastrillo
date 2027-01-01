package migrate

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

// statement is one statement of a MySQL migration. tables is nil when it
// changes rows, and otherwise names the tables whose shape it can change.
type statement struct {
	text, bare string
	tables     []string
	// session says it reads what an earlier statement left on the
	// connection, or leaves something there.
	session bool
}

const tableName = "((?:`[^`]+`|\\w+)(?:\\.(?:`[^`]+`|\\w+))?)"

// The statements that change a schema and can be resumed: each does all
// of its work or none, and names the tables it changes. The rest, such
// as views and triggers, are refused, since nothing would show whether
// one had run.
var (
	createTable = regexp.MustCompile(`(?i)^CREATE\s+TABLE\s+` +
		`(?:IF\s+NOT\s+EXISTS\s+)?` + tableName)
	alterTable = regexp.MustCompile(`(?i)^ALTER\s+TABLE\s+` + tableName)
	onTable    = regexp.MustCompile(`(?i)^(?:CREATE\s+(?:UNIQUE\s+|` +
		`FULLTEXT\s+|SPATIAL\s+)?|DROP\s+)INDEX\s+(?:` + "`[^`]+`" +
		`|\w+)(?:\s+USING\s+\w+)?\s+ON\s+` + tableName)
	dropTable = regexp.MustCompile(`(?i)^DROP\s+TABLE\s+` +
		`(?:IF\s+EXISTS\s+)?(.+)$`)
	renameTable = regexp.MustCompile(`(?i)^RENAME\s+TABLE\s+(.+)$`)
	between     = regexp.MustCompile(`(?i)\s*,\s*|\s+TO\s+`)
	ending      = regexp.MustCompile(`(?i)\s+(?:RESTRICT|CASCADE)\s*$`)
	oneTable    = regexp.MustCompile("^" + tableName + "$")
	leftover    = regexp.MustCompile(`(?i)\b(?:LAST_INSERT_ID|` +
		`FOUND_ROWS|ROW_COUNT|CONNECTION_ID|PS_CURRENT_THREAD_ID)\s*\(`)
	selects     = regexp.MustCompile(`(?i)\bSELECT\b|\bVALUES\s+ROW\b`)
	quoted      = regexp.MustCompile("`[^`]*`")
	changesRows = regexp.MustCompile(
		`(?i)^\(*\s*(?:INSERT|UPDATE|DELETE|REPLACE|WITH|SELECT)\b`)
)

// statements takes a migration apart, or refuses all of it if one of its
// statements could not be resumed.
func statements(sql string, rules sqltext.Rules) ([]statement, error) {
	var out []statement
	for _, piece := range split(sql, rules) {
		if piece.bare == "" && !piece.conditional {
			continue
		}
		tables, ok := changes(piece.bare)
		if !ok || piece.conditional {
			return nil, fmt.Errorf("statement %d cannot be used in a "+
				"MySQL migration, because if it stopped there nothing "+
				"would show whether it had run: use CREATE, ALTER or "+
				"DROP TABLE, RENAME TABLE for one table, CREATE or DROP "+
				"INDEX, or a change to rows, all on InnoDB, with names "+
				"that have more than a to z, digits and _ in backticks",
				len(out)+1)
		}
		out = append(out, statement{text: piece.text, bare: piece.bare,
			tables:  tables,
			session: piece.variable || leftover.MatchString(piece.bare)})
	}
	return out, nil
}

// resumable is statements for a file, which goes on where it stopped on
// another connection.
func resumable(sql string, rules sqltext.Rules) ([]statement, error) {
	list, err := statements(sql, rules)
	for index, each := range list {
		if each.session {
			return nil, fmt.Errorf("statement %d uses a variable, "+
				"LAST_INSERT_ID or the like, which are not the same if "+
				"the migration stops and goes on later: do it in a Go "+
				"migration, which starts again from its beginning",
				index+1)
		}
	}
	return list, err
}

// changes names the tables a statement changes the shape of, none if it
// changes rows. ok is false for a statement that is neither.
func changes(bare string) (tables []string, ok bool) {
	if changesRows.MatchString(bare) {
		return nil, true
	}
	if !plainNames(bare) {
		return nil, false
	}
	if table, rest, ok := named(createTable, bare); ok {
		// Before 8.0.21 the table and its rows are two steps.
		return []string{table}, onlyInnoDB(bare) &&
			!selects.MatchString(bare) && !copiesTable(rest)
	}
	if table, rest, ok := named(alterTable, bare); ok {
		renames, ok := alters(rest)
		return append([]string{table}, renames...), ok && onlyInnoDB(bare)
	}
	if table, _, ok := named(onTable, bare); ok {
		return []string{table}, true
	}
	return dropsOrRenames(bare)
}

// plainNames is whether every name without backticks is one that \w+ takes
// whole. MySQL allows é and $ in one too, and half of such a name could
// pass for a keyword.
func plainNames(bare string) bool {
	return !strings.ContainsFunc(quoted.ReplaceAllString(bare, " "),
		func(char rune) bool { return char > unicode.MaxASCII || char == '$' })
}

// named is the table a statement of this kind names, and what follows it.
// A name that goes on after what was read is another one.
func named(kind *regexp.Regexp, bare string) (table, rest string, ok bool) {
	found := kind.FindStringSubmatch(bare)
	if found == nil {
		return "", "", false
	}
	rest = bare[len(found[0]):]
	ok = rest == "" || rest[0] == ' ' || rest[0] == '('
	rest = strings.TrimSpace(rest)
	return found[1], rest, ok && !strings.HasPrefix(rest, ".")
}

// copiesTable is whether what follows a new table's name goes on with the
// rows of another. TABLE is no name there unless it is in backticks.
func copiesTable(rest string) bool {
	for rest != "" {
		length, _ := sqltext.MySQL.Next(rest)
		if strings.EqualFold(rest[:length], "TABLE") {
			return true
		}
		rest = rest[length:]
	}
	return false
}

// dropsOrRenames is changes for the statements that name a list.
func dropsOrRenames(bare string) (tables []string, ok bool) {
	most := math.MaxInt
	found := dropTable.FindStringSubmatch(bare)
	if found == nil {
		// Two tables that swap names can look the same before and after.
		most, found = 2, renameTable.FindStringSubmatch(bare)
	}
	if found == nil {
		return nil, false
	}
	list := between.Split(ending.ReplaceAllString(found[1], ""), -1)
	if len(list) > most {
		return nil, false
	}
	for _, table := range list {
		if !oneTable.MatchString(table) {
			return nil, false
		}
		tables = append(tables, table)
	}
	return tables, true
}

// piece is one statement: as written, and without its comments, with its
// strings emptied and its quoted names in backticks, so that nothing in any
// of them is taken for SQL, whatever the sql_mode.
type piece struct {
	text, bare string
	// conditional says it has a comment MySQL runs as SQL, and variable
	// that it uses one of the connection's own.
	conditional, variable bool
}

// split cuts at each semicolon that is not in quotes or a comment.
func split(sql string, rules sqltext.Rules) []piece {
	var out []piece
	var now piece
	var bare strings.Builder
	start := 0
	end := func(at int) {
		now.text = strings.TrimSpace(sql[start:at])
		now.bare = strings.TrimSpace(bare.String())
		out = append(out, now)
		now = piece{}
		bare.Reset()
	}
	for at := 0; at < len(sql); {
		length, kind := rules.Next(sql[at:])
		part := sql[at : at+length]
		switch {
		case kind == sqltext.Comment || strings.TrimSpace(part) == "":
			if !strings.HasSuffix(bare.String(), " ") {
				bare.WriteByte(' ')
			}
			now.conditional = now.conditional ||
				strings.HasPrefix(part, "/*!")
		case kind == sqltext.Text:
			bare.WriteString("''")
		case kind == sqltext.Name:
			bare.WriteString(inBackticks(part))
		case kind == sqltext.Code && part == ";":
			end(at)
			start = at + 1
		default:
			now.variable = now.variable || part == "@"
			bare.WriteString(part)
		}
		at += length
	}
	end(len(sql))
	return out
}
