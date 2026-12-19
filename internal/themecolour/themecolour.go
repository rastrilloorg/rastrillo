// Package themecolour reads the two colours an app's icons and head
// metas take from its theme: the accent and the page background.
package themecolour

import (
	"bytes"
	"regexp"
	"strings"
)

// Pair is one colour in the two schemes, as lower-case #rrggbb.
type Pair struct{ Light, Dark string }

// Theme is the colours a theme's icons and metas need.
type Theme struct{ Accent, Background Pair }

var hexRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// Parse reads --rst-accent and --rst-bg, each light-dark(#hex, #hex),
// from the first :root rule. As in CSS the last declaration of each
// wins. Anything else, a var() or oklch() or a missing property
// included, reports false: a guessed colour would draw a wrong icon,
// where no colour leaves the tag out.
func Parse(css []byte) (Theme, bool) {
	body, ok := rootBody(blank(css))
	if !ok {
		return Theme{}, false
	}
	accent, ok := property(body, "--rst-accent")
	if !ok {
		return Theme{}, false
	}
	bg, ok := property(body, "--rst-bg")
	if !ok {
		return Theme{}, false
	}
	return Theme{Accent: accent, Background: bg}, true
}

// blank drops comments, empties string contents and escapes, so a
// brace or a semicolon inside them is never taken for CSS structure.
func blank(css []byte) string {
	var out strings.Builder
	for pos := 0; pos < len(css); pos++ {
		switch char := css[pos]; {
		case char == '/' && pos+1 < len(css) && css[pos+1] == '*':
			end := bytes.Index(css[pos+2:], []byte("*/"))
			if end < 0 {
				return out.String()
			}
			pos += end + 3
			out.WriteByte(' ')
		case char == '"' || char == '\'':
			out.WriteByte(char)
			for pos++; pos < len(css) && css[pos] != char; pos++ {
				if css[pos] == '\\' {
					pos++
				}
			}
			out.WriteByte(char)
		case char == '\\' && pos+1 < len(css):
			pos++
			out.WriteString("  ")
		default:
			out.WriteByte(char)
		}
	}
	return out.String()
}

// rootBody is the declarations written directly in the first rule,
// at any depth, whose selector is exactly :root. A nested block is
// cut out, so nothing inside it can pass for a root declaration.
func rootBody(css string) (string, bool) {
	var body strings.Builder
	sel, depth, inRoot := 0, 0, 0
	for pos := 0; pos < len(css); pos++ {
		switch css[pos] {
		case '{':
			switch {
			case inRoot > 0:
				body.WriteString(css[sel:pos] + ";")
			case strings.TrimSpace(css[sel:pos]) == ":root":
				inRoot = depth + 1
			}
			depth++
			sel = pos + 1
		case '}':
			depth--
			if inRoot > 0 && depth == inRoot-1 {
				body.WriteString(css[sel:pos])
				return body.String(), true
			}
			sel = pos + 1
		case ';':
			if inRoot > 0 && depth == inRoot {
				body.WriteString(css[sel : pos+1])
			}
			sel = pos + 1
		}
	}
	return "", false
}

// property reads the last declaration of name in a rule body as
// light-dark(#hex, #hex).
func property(body, name string) (Pair, bool) {
	value, found := "", false
	depth, from := 0, 0
	for pos := 0; pos <= len(body); pos++ {
		if pos < len(body) {
			switch body[pos] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if body[pos] != ';' || depth > 0 {
				continue
			}
		}
		prop, raw, ok := strings.Cut(body[from:pos], ":")
		from = pos + 1
		if ok && strings.TrimSpace(prop) == name {
			value, found = raw, true
		}
	}
	if !found {
		return Pair{}, false
	}
	inner, ok := strings.CutPrefix(strings.TrimSpace(value), "light-dark(")
	if !ok {
		return Pair{}, false
	}
	inner, ok = strings.CutSuffix(inner, ")")
	if !ok {
		return Pair{}, false
	}
	light, dark, ok := strings.Cut(inner, ",")
	if !ok {
		return Pair{}, false
	}
	lightHex, lok := normal(light)
	darkHex, dok := normal(dark)
	return Pair{lightHex, darkHex}, lok && dok
}

// normal is a 3- or 6-digit hex colour as lower-case #rrggbb.
func normal(colour string) (string, bool) {
	colour = strings.TrimSpace(colour)
	if !hexRe.MatchString(colour) {
		return "", false
	}
	colour = strings.ToLower(colour)
	if len(colour) == 4 {
		var wide strings.Builder
		wide.WriteByte('#')
		for _, digit := range colour[1:] {
			wide.WriteRune(digit)
			wide.WriteRune(digit)
		}
		colour = wide.String()
	}
	return colour, true
}
