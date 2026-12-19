package rte

import "strings"

// linkDest reads `(address)` or `(<address>)` starting at rs[pos], returning
// the address with its escapes undone and the index after the `)`.
//
// A bare address may hold balanced parentheses, as CommonMark's does, so
// "javascript:alert(1)" is read as the address it is and refused, rather
// than leaving "(1))" behind as words; nesting is capped at 32 as cmark caps
// it, so a line of open parentheses cannot make every bracket rescan it. An
// empty address is no link, for the same reason as empty link words.
func linkDest(rs []rune, pos int) (string, int, bool) {
	if pos >= len(rs) || rs[pos] != '(' {
		return "", 0, false
	}
	pos++
	if pos < len(rs) && rs[pos] == '<' {
		return angleDest(rs, pos)
	}
	return bareDest(rs, pos)
}

func angleDest(rs []rune, pos int) (string, int, bool) {
	var builder strings.Builder
	for pos++; pos < len(rs); pos++ {
		switch char := rs[pos]; {
		case char == '>':
			if pos+1 < len(rs) && rs[pos+1] == ')' && builder.Len() > 0 {
				return builder.String(), pos + 2, true
			}
			return "", 0, false
		case char == '<':
			return "", 0, false
		case char == '\\' && pos+1 < len(rs) && asciiPunct(rs[pos+1]):
			pos++
			builder.WriteRune(rs[pos])
		default:
			builder.WriteRune(char)
		}
	}
	return "", 0, false
}

func bareDest(rs []rune, pos int) (string, int, bool) {
	var builder strings.Builder
	depth := 0
	for ; pos < len(rs); pos++ {
		char := rs[pos]
		switch {
		case char == '\\' && pos+1 < len(rs) && asciiPunct(rs[pos+1]):
			pos++
			builder.WriteRune(rs[pos])
			continue
		case char == '(':
			if depth++; depth > 32 {
				return "", 0, false
			}
		case char == ')':
			if depth == 0 {
				return builder.String(), pos + 1, builder.Len() > 0
			}
			depth--
		case char <= ' ' || char == 0x7f:
			return "", 0, false
		}
		builder.WriteRune(char)
	}
	return "", 0, false
}
