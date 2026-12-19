package rte

import (
	"reflect"
	"regexp"
	"testing"
)

// stripJSComments blanks out // line comments and /* */ block comments in
// src, leaving everything else — including newlines, so a caller reasoning
// about line numbers from the result still lines up — untouched. It is
// string-aware: once a quote character ('\”, '"', or '`') opens a string,
// nothing inside it — including a // or /* it contains, such as inside a URL
// — is treated as a comment marker, and a backslash escapes the character
// after it rather than ending the string early. This is deliberately not a
// full JS tokenizer (a template literal's `${...}` interpolation is not
// re-entered as code), which is more than importSpecifiers below needs: its
// only job is to stop a comment's prose from being misread as a specifier.
func stripJSComments(src []byte) []byte {
	out := append([]byte(nil), src...)
	count := len(src)
	var quote byte
	index := 0
	for index < count {
		char := src[index]
		if quote != 0 {
			if char == '\\' && index+1 < count {
				index += 2
				continue
			}
			if char == quote {
				quote = 0
			}
			index++
			continue
		}
		switch {
		case char == '\'' || char == '"' || char == '`':
			quote = char
			index++
		case char == '/' && index+1 < count && src[index+1] == '/':
			for index < count && src[index] != '\n' {
				out[index] = ' '
				index++
			}
		case char == '/' && index+1 < count && src[index+1] == '*':
			out[index], out[index+1] = ' ', ' '
			index += 2
			for index+1 < count && !(src[index] == '*' && src[index+1] == '/') {
				if src[index] != '\n' {
					out[index] = ' '
				}
				index++
			}
			if index+1 < count {
				out[index], out[index+1] = ' ', ' '
				index += 2
			} else {
				// Unterminated block comment: blank to the end of input
				// rather than looping forever looking for a "*/" that isn't
				// coming.
				for index < count {
					if src[index] != '\n' {
						out[index] = ' '
					}
					index++
				}
			}
		default:
			index++
		}
	}
	return out
}

// importSpecifierRe matches a module specifier in one of three shapes, after
// comments are stripped:
//
//   - static `import ... from "x"` / `export ... from "x"`, tolerant of
//     arbitrary or absent whitespace around any token — `export{a}from"x"`
//     is valid JS and must match exactly like the spaced-out form;
//   - dynamic `import ( "x" )`, likewise tolerant of whitespace before the
//     paren;
//   - a bare side-effect `import "x";`, which needs only SOME statement
//     boundary before it (start of input, `;`, `{`, `}`, or whitespace) —
//     not specifically the start of a line, so a statement ending in `;`
//     followed by `import "x"` later on the SAME line still counts.
//
// Go's regexp package (RE2) has no backreferences, so unlike a hand-rolled
// tokenizer this cannot require the closing quote to match the opening one;
// a specifier is assumed not to contain the other quote character, which
// holds for every real module specifier.
var importSpecifierRe = regexp.MustCompile(
	`(?m)\b(?:import|export)\b[^;'"]*?\bfrom\s*["']([^"']+)["']` +
		`|\bimport\s*\(\s*["']([^"']+)["']\s*\)` +
		`|(?:^|[;{}\s])import\s+["']([^"']+)["']`)

// importSpecifiers returns every module specifier a static import/export-from,
// dynamic import(), or side-effect import statement in src names, in source
// order, with JS comments stripped first so a specifier or the word "from"
// mentioned only in prose or inside a URL never counts. Bare and relative
// specifiers are returned undistinguished — which one a caller cares about
// differs by fence: a served rte module may import only relative paths, the
// vendor entry file may import only bare package names, and the final bundle
// should import nothing at all, of either shape, once esbuild has inlined it.
func importSpecifiers(src []byte) []string {
	clean := stripJSComments(src)
	var out []string
	for _, match := range importSpecifierRe.FindAllSubmatch(clean, -1) {
		switch {
		case len(match[1]) > 0:
			out = append(out, string(match[1]))
		case len(match[2]) > 0:
			out = append(out, string(match[2]))
		case len(match[3]) > 0:
			out = append(out, string(match[3]))
		}
	}
	return out
}

// TestImportSpecifiers is a table of the bypass shapes found in review round
// 1 against internal/rte's two import fences (boundary_test.go,
// vendor_test.go), each of which previously ran its own regex directly
// against raw source and missed one of these: no space around a from-clause,
// whitespace before a dynamic import's paren, a side-effect import sharing a
// line with a prior statement, and comments sitting between tokens. The
// negative case is the one a naive "does /from/ appear" check would fail:
// the word "from" in a comment must never be read as a specifier.
func TestImportSpecifiers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "spaced from-clause",
			src:  `import { Schema } from "prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "no spaces at all around export-from",
			src:  `export{Schema}from"prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "dynamic import with whitespace before the paren",
			src:  `const m = import ("prosemirror-model");`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "dynamic import with no whitespace",
			src:  `const m = import("prosemirror-model");`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "side-effect import sharing a line with a prior statement",
			src:  `doSomething(); import "prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "side-effect import at the very start of the file",
			src:  `import "prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "line comment between import and from",
			src: `import { Schema } // pulled in for the doc model
from "prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "block comment between tokens",
			src:  `import/*x*/{Schema}/*y*/from/*z*/"prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "a // inside a quoted string is not a comment",
			src: `const url = "https://example.com/from/here"; import ` +
				`"prosemirror-model";`,
			want: []string{"prosemirror-model"},
		},
		{
			name: "from in prose inside a line comment is not a specifier",
			src: `// imported from "nowhere in particular"
const x = 1;`,
			want: nil,
		},
		{
			name: "from in prose inside a block comment is not a specifier",
			src:  `/* this module is derived from "nowhere" */ const x = 1;`,
			want: nil,
		},
		{
			name: "multiple specifiers in source order",
			src: `import { Schema } from "prosemirror-model";
import { EditorState } from "prosemirror-state";`,
			want: []string{"prosemirror-model", "prosemirror-state"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := importSpecifiers([]byte(tc.src))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("importSpecifiers(%q) = %v, want %v", tc.src, got,
					tc.want)
			}
		})
	}
}
