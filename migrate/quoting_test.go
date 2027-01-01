package migrate

import (
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

func TestQuotedNamesAreOneUnderAnyMode(t *testing.T) {
	for _, test := range []struct {
		names, plain bool
		sql, bare    string
	}{
		{false, false, `SELECT "a;\"b", 'c\';'`, `SELECT '', ''`},
		{true, false, `SELECT "a;b", 'c\';'`, "SELECT `a;b`, ''"},
		{true, true, `SELECT "a;\", 'c;\'`, "SELECT `a;\\`, ''"},
		{true, false, "SELECT \"a\"\"b`c\", `d\"`",
			"SELECT `a``b``c`, `d\"`"},
		{true, false, `SELECT "never`, "SELECT `never`"},
		{true, false, `SELECT "`, "SELECT ``"},
	} {
		list := split(test.sql, sqltext.MySQLQuoting(test.names, test.plain))
		if len(list) != 1 || list[0].bare != test.bare ||
			list[0].text != test.sql {
			t.Errorf("%s is %+v, want %s", test.sql, list, test.bare)
		}
	}
}
