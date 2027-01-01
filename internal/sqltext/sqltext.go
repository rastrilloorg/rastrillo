// Package sqltext tells SQL from what is quoted or commented out in it,
// as each database does. It knows no more of the language than that.
package sqltext

import (
	"regexp"
	"strings"
)

// Kind is what a piece of SQL is.
type Kind int

const (
	Code    Kind = iota // a word, or one byte of anything else
	Name                // a quoted name
	Text                // a string
	Comment             // a comment
)

// Rules are how one database quotes. The zero value is SQLite's.
type Rules struct {
	// backslash escapes what follows it in every string.
	backslash bool
	// doubleText has "a" be a string and not a name.
	doubleText bool
	// hash starts a comment, and -- only with a space after it.
	hash bool
	// postgres has E'\'', $tag$ $tag$ and comments within comments.
	postgres bool
}

var (
	SQLite   = Rules{}
	MySQL    = Rules{backslash: true, doubleText: true, hash: true}
	Postgres = Rules{postgres: true}
)

// MySQLQuoting is MySQL's under a sql_mode that has "a" be a name, if names,
// or a backslash only a backslash, if plain.
func MySQLQuoting(names, plain bool) Rules {
	return Rules{backslash: !plain, doubleText: !names, hash: true}
}

var (
	word      = regexp.MustCompile(`^[\w$\x{80}-\x{10ffff}]+`)
	dollarTag = regexp.MustCompile(`^\$(?:[A-Za-z_\x{80}-\x{10ffff}]` +
		`[\w\x{80}-\x{10ffff}]*)?\$`)
	dashes = regexp.MustCompile(`^--(?:\s|$)`)
)

// Next is the length and kind of what sql starts with. What never ends
// takes the rest.
func (rules Rules) Next(sql string) (int, Kind) {
	if length := rules.comment(sql); length > 0 {
		return length, Comment
	}
	switch first := sql[0]; {
	case first == '`' && !rules.postgres:
		return through(sql, 1, "`"), Name
	case first == '"' && !rules.doubleText:
		return through(sql, 1, `"`), Name
	case first == '\'', first == '"':
		return closing(sql, rules.backslash), Text
	case first == '$' && rules.postgres:
		if tag := dollarTag.FindString(sql); tag != "" {
			return through(sql, len(tag), tag), Text
		}
	}
	length := len(word.FindString(sql))
	if rules.postgres && length == 1 && strings.ContainsAny(sql[:1], "eE") &&
		strings.HasPrefix(sql[1:], "'") {
		return escaped(sql), Text
	}
	return max(length, 1), Code
}

func (rules Rules) comment(sql string) int {
	switch {
	case rules.hash && sql[0] == '#',
		rules.hash && dashes.MatchString(sql),
		!rules.hash && strings.HasPrefix(sql, "--"):
		if at := strings.IndexByte(sql, '\r'); rules.postgres && at >= 0 {
			return min(at+1, through(sql, 1, "\n"))
		}
		return through(sql, 1, "\n")
	case !strings.HasPrefix(sql, "/*"):
		return 0
	case !rules.postgres:
		return through(sql, 2, "*/")
	}
	depth := 0
	for at := 0; at < len(sql); at++ {
		switch {
		case strings.HasPrefix(sql[at:], "/*"):
			depth++
			at++
		case strings.HasPrefix(sql[at:], "*/"):
			depth--
			at++
		}
		if depth == 0 {
			return at + 1
		}
	}
	return len(sql)
}

// goesOn is what may be between two strings that Postgres takes for one.
var goesOn = regexp.MustCompile(`^(?:[ \t\f\v]|--[^\r\n]*)*[\r\n]` +
	`(?:[ \t\f\v\r\n]|--[^\r\n]*[\r\n])*'`)

// escaped is the length of an E” string and those that go on from it,
// which have no E but are read the same way.
func escaped(sql string) int {
	length := 1 + closing(sql[1:], true)
	for {
		more := goesOn.FindString(sql[length:])
		if more == "" {
			return length
		}
		length += len(more) - 1
		length += closing(sql[length:], true)
	}
}

func through(sql string, from int, end string) int {
	at := strings.Index(sql[from:], end)
	if at < 0 {
		return len(sql)
	}
	return from + at + len(end)
}

// closing is the length of the string sql starts with. A doubled quote is
// one in the string.
func closing(sql string, backslash bool) int {
	for at := 1; at < len(sql); at++ {
		switch {
		case sql[at] == '\\' && backslash:
			at++
		case sql[at] != sql[0]:
		case strings.HasPrefix(sql[at+1:], sql[:1]):
			at++
		default:
			return at + 1
		}
	}
	return len(sql)
}
