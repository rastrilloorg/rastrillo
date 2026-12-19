package rte

import "strings"

// mdScan finds where a code span or an HTML token that starts at a given
// place ends. It remembers what it has searched, so a line of unmatched
// openers (a thousand "<!--" or backticks) costs one pass, not one per
// opener.
type mdScan struct {
	rs       []rune
	ticks    map[int][]int // run length -> start of each run of backticks
	tickNext map[int]int   // run length -> first run in ticks not yet passed
	// No "-->" starts at or after noComment, and no '"' or '\'' at or
	// after noQuote; len(rs) until a search finds out otherwise.
	noComment int
	noQuote   [2]int
	// closeAt[j] is where a tail read from j ends (tailEnd); built once a
	// line needs it.
	closeAt []int
}

func newMDScan(rs []rune) *mdScan {
	return &mdScan{
		rs:        rs,
		noComment: len(rs),
		noQuote:   [2]int{len(rs), len(rs)},
	}
}

// codeEnd is the end of the code span whose opening run of backticks
// ends at from, or -1. The closing run is the first run of equal width.
// Searches only move forward along the line, so each length keeps a cursor.
func (scan *mdScan) codeEnd(from, width int) int {
	if scan.ticks == nil {
		scan.ticks, scan.tickNext = map[int][]int{}, map[int]int{}
		for index := 0; index < len(scan.rs); {
			if scan.rs[index] != '`' {
				index++
				continue
			}
			limit := index
			for limit < len(scan.rs) && scan.rs[limit] == '`' {
				limit++
			}
			scan.ticks[limit-index] = append(scan.ticks[limit-index], index)
			index = limit
		}
	}
	runs, cursor := scan.ticks[width], scan.tickNext[width]
	for cursor < len(runs) && runs[cursor] < from {
		cursor++
	}
	scan.tickNext[width] = cursor
	if cursor == len(runs) {
		return -1
	}
	return runs[cursor] + width
}

// tailEnd is the end of a link-shaped tail, `(` up to its matching `)`, for
// the ( at rs[open], or -1: parentheses balanced, a backslash escape taking
// the next character with it, and a title in quotes (a quote after a space
// or tab, to the next quote of its kind) skipped whole, so a parenthesis
// inside it does not count. Anything else may be inside, an empty tail
// included.
//
// The next step depends only on the current position (an escape, a
// title or one character), never on where the reading started, so one pass
// from the right finds every tail's end: a ( ends where its matching ) ends
// the tail read after it. A line of unclosed tails is then one pass, not one
// per tail.
func (scan *mdScan) tailEnd(open int) int {
	rs, length := scan.rs, len(scan.rs)
	if open >= length || rs[open] != '(' {
		return -1
	}
	if scan.closeAt == nil {
		next := map[rune]int{'"': -1, '\'': -1}
		quoteAfter := make([]int, length)
		for limit := length - 1; limit >= 0; limit-- {
			if char := rs[limit]; char == '"' || char == '\'' {
				quoteAfter[limit] = next[char]
				next[char] = limit
			}
		}
		scan.closeAt = make([]int, length+1)
		scan.closeAt[length] = -1
		for limit := length - 1; limit >= 0; limit-- {
			char := rs[limit]
			switch {
			case char == '\\' && limit+1 < length && asciiPunct(rs[limit+1]):
				scan.closeAt[limit] = scan.closeAt[limit+2]
			case (char == '"' || char == '\'') && limit > 0 &&
				(rs[limit-1] == ' ' || rs[limit-1] == '\t') &&
				quoteAfter[limit] >= 0:
				scan.closeAt[limit] = scan.closeAt[quoteAfter[limit]+1]
			case char == ')':
				scan.closeAt[limit] = limit
			case char == '(':
				scan.closeAt[limit] = -1
				if matchEnd := scan.closeAt[limit+1]; matchEnd >= 0 {
					scan.closeAt[limit] = scan.closeAt[matchEnd+1]
				}
			default:
				scan.closeAt[limit] = scan.closeAt[limit+1]
			}
		}
	}
	if matchEnd := scan.closeAt[open+1]; matchEnd >= 0 {
		return matchEnd + 1
	}
	return -1
}

func mdAlpha(char rune) bool {
	return 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z'
}
func mdAlnum(char rune) bool {
	return mdAlpha(char) || '0' <= char && char <= '9'
}

// htmlEnd is the end of the autolink, HTML comment or HTML tag that starts
// with the < at rs[index], or -1. The shapes are CommonMark's (raw HTML and
// autolinks), within one line; processing instructions, declarations and
// CDATA are not among them and stay ordinary text.
func (scan *mdScan) htmlEnd(index int) int {
	if after := scan.autolinkEnd(index); after > 0 {
		return after
	}
	if after := scan.commentEnd(index); after > 0 {
		return after
	}
	return scan.tagEnd(index)
}

func (scan *mdScan) autolinkEnd(index int) int {
	rs, length := scan.rs, len(scan.rs)
	// <scheme:address>, the scheme 2 to 32 characters.
	pos := index + 1
	if pos < length && mdAlpha(rs[pos]) {
		for pos++; pos < length &&
			(mdAlnum(rs[pos]) || strings.ContainsRune("+.-", rs[pos])); pos++ {
		}
		if width := pos - (index + 1); width >= 2 && width <= 32 &&
			pos < length && rs[pos] == ':' {
			for pos++; pos < length; pos++ {
				char := rs[pos]
				if char == '>' {
					return pos + 1
				}
				if char <= ' ' || char == 0x7f || char == '<' {
					break
				}
			}
		}
	}
	return scan.emailEnd(index)
}

func (scan *mdScan) emailEnd(index int) int {
	const local = ".!#$%&'*+/=?^_`{|}~-"
	rs, length := scan.rs, len(scan.rs)
	pos := index + 1
	for pos < length &&
		(mdAlnum(rs[pos]) || strings.ContainsRune(local, rs[pos])) {
		pos++
	}
	if pos == index+1 || pos >= length || rs[pos] != '@' {
		return -1
	}
	for pos++; ; pos++ {
		start := pos
		for pos < length && (mdAlnum(rs[pos]) || rs[pos] == '-') {
			pos++
		}
		if width := pos - start; width < 1 || width > 63 ||
			!mdAlnum(rs[start]) || !mdAlnum(rs[pos-1]) || pos >= length {
			return -1
		}
		if rs[pos] == '>' {
			return pos + 1
		}
		if rs[pos] != '.' {
			return -1
		}
	}
}

func (scan *mdScan) commentEnd(index int) int {
	rs, length := scan.rs, len(scan.rs)
	if index+3 >= length || rs[index+1] != '!' ||
		rs[index+2] != '-' || rs[index+3] != '-' {
		return -1
	}
	pos := index + 4
	switch {
	case pos < length && rs[pos] == '>': // <!-->
		return pos + 1
	case pos+1 < length && rs[pos] == '-' && rs[pos+1] == '>': // <!--->
		return pos + 2
	}
	if pos >= scan.noComment {
		return -1
	}
	for cursor := pos; cursor+2 < length; cursor++ {
		if rs[cursor] == '-' && rs[cursor+1] == '-' && rs[cursor+2] == '>' {
			return cursor + 3
		}
	}
	scan.noComment = pos
	return -1
}

// An unmatched quote cannot close a later attribute either.
func (scan *mdScan) quote(quote rune, from int) int {
	key := 0
	if quote == '\'' {
		key = 1
	}
	if from >= scan.noQuote[key] {
		return -1
	}
	for pos := from; pos < len(scan.rs); pos++ {
		if scan.rs[pos] == quote {
			return pos
		}
	}
	scan.noQuote[key] = from
	return -1
}

func skipSpaces(rs []rune, pos int) int {
	for pos < len(rs) && (rs[pos] == ' ' || rs[pos] == '\t') {
		pos++
	}
	return pos
}

func (scan *mdScan) tagEnd(index int) int {
	rs, length := scan.rs, len(scan.rs)
	pos := index + 1
	closing := pos < length && rs[pos] == '/'
	if closing {
		pos++
	}
	if pos >= length || !mdAlpha(rs[pos]) {
		return -1
	}
	for pos++; pos < length && (mdAlnum(rs[pos]) || rs[pos] == '-'); pos++ {
	}
	if closing {
		if pos = skipSpaces(rs, pos); pos < length && rs[pos] == '>' {
			return pos + 1
		}
		return -1
	}
	for pos >= 0 {
		start := skipSpaces(rs, pos)
		switch {
		case start < length && rs[start] == '>':
			return start + 1
		case start+1 < length && rs[start] == '/' && rs[start+1] == '>':
			return start + 2
		case start == pos || start >= length:
			// Attribute names must follow whitespace.
			return -1
		}
		pos = scan.attributeEnd(start)
	}
	return -1
}

func (scan *mdScan) attributeEnd(pos int) int {
	rs := scan.rs
	if !mdAlpha(rs[pos]) && rs[pos] != '_' && rs[pos] != ':' {
		return -1
	}
	for pos++; pos < len(rs) &&
		(mdAlnum(rs[pos]) || strings.ContainsRune("_.:-", rs[pos])); pos++ {
	}
	start := skipSpaces(rs, pos)
	if start >= len(rs) || rs[start] != '=' {
		return pos
	}
	start = skipSpaces(rs, start+1)
	if start >= len(rs) {
		return -1
	}
	if char := rs[start]; char == '"' || char == '\'' {
		if end := scan.quote(char, start+1); end >= 0 {
			return end + 1
		}
		return -1
	}
	pos = start
	for pos < len(rs) && !strings.ContainsRune(" \t\"'=<>`", rs[pos]) {
		pos++
	}
	if pos == start {
		return -1
	}
	return pos
}
