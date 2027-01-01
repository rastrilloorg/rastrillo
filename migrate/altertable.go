package migrate

import (
	"regexp"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

// column is one name, in backticks or not; plainNames has refused others.
const column = "(`[^`]+`|\\w+)"

// What ALTER TABLE does to a table either shows in how the table is made,
// or does no harm if done again. A clause is one of these, whole, or the
// statement is refused; TRUNCATE PARTITION, for one, is not.
var (
	// keyword is taken out first, or it could pass for the name when the
	// name itself is one that is not matched.
	keyword = regexp.MustCompile(
		`(?i)^(ADD|DROP|CHANGE|MODIFY|ALTER)\s+COLUMN\b\s*`)
	newName = regexp.MustCompile(`(?i)^RENAME\s+(?:TO\s+|AS\s+)?` +
		tableName + `$`)
	dropColumn = regexp.MustCompile(`(?i)^DROP\s+` + column + `$`)
	addColumn  = regexp.MustCompile(`(?i)^ADD\s+` + column + `\s+\w`)
	addList    = regexp.MustCompile(`(?i)^ADD\s+\((.*)\)$`)
	rename     = regexp.MustCompile(`(?i)^RENAME\s+COLUMN\s+` + column +
		`\s+TO\s+` + column + `$`)
	change = regexp.MustCompile(`(?i)^CHANGE\s+` + column + `\s+` +
		column + `\s+\w`)
	// The rest neither take a column away nor bring one.
	others = regexp.MustCompile(`(?i)^(?:` +
		`ADD\s+(?:CONSTRAINT|PRIMARY|UNIQUE|FULLTEXT|SPATIAL|INDEX|KEY|` +
		`FOREIGN|CHECK)\b.*|` +
		`DROP\s+(?:PRIMARY\s+KEY|(?:FOREIGN\s+KEY|INDEX|KEY|CHECK|` +
		`CONSTRAINT)\s+` + column + `)|` +
		`MODIFY\s+` + column + `\s+\w.*|` +
		`ALTER\s+(?:INDEX\s+|CHECK\s+|CONSTRAINT\s+)?` + column +
		`\s+\w.*|` +
		`RENAME\s+(?:INDEX|KEY)\s+` + column + `\s+TO\s+` + column + `|` +
		`(?:CONVERT\s+TO|DEFAULT|CHARACTER|CHARSET|COLLATE|COMMENT|` +
		`ROW_FORMAT|KEY_BLOCK_SIZE|STATS_\w+|ENGINE|` +
		`ALGORITHM|LOCK)\b.*)$`)
	// counts sets the table's counter, which look leaves out because every
	// insert moves it. Set again, it could give out an id a second time.
	counts = regexp.MustCompile(`(?i)\bAUTO_INCREMENT\s*=?\s*\d`)
)

// alters reads what follows the table's name in ALTER TABLE. renames is the
// name the table gets, if it gets one. ok is false when nothing would show
// whether the statement had run. That includes a column that goes and
// another that comes under its name: the table is made the same after it.
func alters(rest string) (renames []string, ok bool) {
	if counts.MatchString(rest) {
		return nil, false
	}
	var goes, comes []string
	for _, clause := range clauses(rest) {
		clause = keyword.ReplaceAllString(clause, "$1 ")
		gone, come, ok := columns(clause)
		if found := newName.FindStringSubmatch(clause); found != nil {
			renames = append(renames, found[1])
		} else if !ok {
			return nil, false
		}
		goes, comes = append(goes, gone...), append(comes, come...)
	}
	for _, name := range goes {
		if slices.Contains(comes, name) {
			return nil, false
		}
	}
	return renames, true
}

// columns are those a clause takes away and brings. ok is false if it is
// not a clause known here.
func columns(clause string) (goes, comes []string, ok bool) {
	for _, both := range []*regexp.Regexp{rename, change} {
		if found := both.FindStringSubmatch(clause); found != nil {
			old, now := plain(found[1]), plain(found[2])
			if old == now {
				return nil, nil, true
			}
			return []string{old}, []string{now}, true
		}
	}
	if found := dropColumn.FindStringSubmatch(clause); found != nil {
		return []string{plain(found[1])}, nil, true
	}
	if found := addColumn.FindStringSubmatch(clause); found != nil {
		return nil, []string{plain(found[1])}, true
	}
	if list := addList.FindStringSubmatch(clause); list != nil {
		for _, each := range clauses(list[1]) {
			_, come, ok := columns("ADD " + each)
			if !ok {
				return nil, nil, false
			}
			comes = append(comes, come...)
		}
		return nil, comes, true
	}
	return nil, nil, others.MatchString(clause)
}

// plain is a column's name as MySQL compares it.
func plain(name string) string {
	return strings.ToLower(strings.Trim(name, "`"))
}

// clauses cuts at each comma that is in no brackets.
func clauses(list string) []string {
	var out []string
	depth, start := 0, 0
	for at := 0; at < len(list); {
		length, _ := sqltext.MySQL.Next(list[at:])
		switch list[at : at+length] {
		case "(":
			depth++
		case ")":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, strings.TrimSpace(list[start:at]))
				start = at + 1
			}
		}
		at += length
	}
	return append(out, strings.TrimSpace(list[start:]))
}
