package sqltext_test

import (
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

var databases = map[string]sqltext.Rules{"sqlite": sqltext.SQLite,
	"mysql": sqltext.MySQL, "postgres": sqltext.Postgres}

// pieces is sql with a bar after each piece, and its kind before it.
func pieces(rules sqltext.Rules, sql string) string {
	var out strings.Builder
	for sql != "" {
		length, kind := rules.Next(sql)
		out.WriteString([]string{"", "n:", "t:", "c:"}[kind])
		out.WriteString(sql[:length] + "|")
		sql = sql[length:]
	}
	return out.String()
}

func TestNext(t *testing.T) {
	for _, test := range []struct{ database, sql, want string }{
		{"sqlite", `a_1='b'';'`, `a_1|=|t:'b'';'|`},
		{"sqlite", `'\'"a"--b`, `t:'\'|n:"a"|c:--b|`},
		{"sqlite", "`a`#b", "n:`a`|#|b|"},
		{"mysql", `'\'"'"a\""`, `t:'\'"'|t:"a\""|`},
		{"mysql", "--b#c\n-- d\n/*e*/", "-|-|b|c:#c\n|c:-- d\n|c:/*e*/|"},
		{"mysql", "--", "c:--|"},
		{"postgres", `E'\'';e'a'`, `t:E'\''|;|t:e'a'|`},
		{"postgres", `me'\'`, `me|t:'\'|`},
		{"postgres", `E'it''s\'?';`, `t:E'it''s\'?'|;|`},
		{"postgres", "--a\rb", "c:--a\r|b|"},
		{"postgres", "E'a'\n'\\'';", "t:E'a'\n'\\''|;|"},
		{"postgres", "E'a' --b\n--c\n '\\'';",
			"t:E'a' --b\n--c\n '\\''|;|"},
		{"postgres", "E'a' 'b'", "t:E'a'| |t:'b'|"},
		{"mysql", "-- a\rb", "c:-- a\rb|"},
		{"postgres", `$$;$$$a$$$$a$`, `t:$$;$$|t:$a$$$$a$|`},
		{"postgres", `$1a$b$c`, `$1a$b$c|`},
		{"postgres", "/*/**/*/`", "c:/*/**/*/|`|"},
		{"postgres", `--b`, `c:--b|`},
		{"postgres", `$é$'$é$`, `t:$é$'$é$|`},
	} {
		got := pieces(databases[test.database], test.sql)
		if got != test.want {
			t.Errorf("%s: %s, want %s", test.database, got, test.want)
		}
	}
}

func TestWhatNeverEndsTakesTheRest(t *testing.T) {
	for _, sql := range []string{`'a;b`, `"a;b`, `/*a;b`, `/*a/*;*/b`,
		`$$a;b`, `$a$;$$`, `E'\'`} {
		if length, _ := sqltext.Postgres.Next(sql); length != len(sql) {
			t.Errorf("Next(%s) = %d of %d", sql, length, len(sql))
		}
	}
}

func FuzzNext(f *testing.F) {
	f.Add(`SELECT E'\'', $a$ $a$ -- b`)
	f.Fuzz(func(t *testing.T, sql string) {
		for name, rules := range databases {
			for rest := sql; rest != ""; {
				length, _ := rules.Next(rest)
				if length < 1 || length > len(rest) {
					t.Fatalf("%s: %d of %q", name, length, rest)
				}
				rest = rest[length:]
			}
		}
	})
}
