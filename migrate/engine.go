package migrate

import (
	"regexp"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

var (
	innoDB = regexp.MustCompile(`(?i)^\s*=?\s*InnoDB(?:[\s,]|$)`)
	// before are the words after which ENGINE is a name.
	before = []string{"TABLE", "EXISTS", ".", "ADD", "COLUMN", "CHANGE",
		"MODIFY", "DROP", "ALTER", "TO", "AS", "AFTER", "INDEX", "KEY"}
)

// onlyInnoDB is whether a CREATE or ALTER TABLE asks for no other kind of
// table: a transaction cannot undo what is done to one. A kind that is
// quoted is refused, whichever it is.
func onlyInnoDB(bare string) bool {
	depth, last := 0, ""
	for at := 0; at < len(bare); {
		length, _ := sqltext.MySQL.Next(bare[at:])
		part := strings.ToUpper(strings.TrimSpace(bare[at : at+length]))
		at += length
		switch part {
		case "":
			continue
		case "(":
			depth++
		case ")":
			depth--
		case "ENGINE":
			if depth == 0 && !slices.Contains(before, last) &&
				!innoDB.MatchString(bare[at:]) {
				return false
			}
		}
		last = part
	}
	return true
}
