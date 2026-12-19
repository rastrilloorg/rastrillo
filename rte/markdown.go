package rte

import (
	"strconv"
	"strings"
)

// The Markdown codec: the same document as the HTML codec, spelt as a small
// subset of CommonMark. rte-markdown.js is its twin and is held to the same
// fixtures (testdata/codec/markdown.json) byte for byte, so a change to a
// rule here is a change to both.
//
// The subset is hand-written rather than a library's because a full
// CommonMark parser accepts far more than the model can hold, and because the
// Go and JS sides must agree on every byte. Its one promise is the spec's
// anti-goal turned round: Markdown never silently changes text. Anything the
// reader does not recognise is literal text, and the writer escapes so its
// output reads back as the same characters.

// parseMarkdown reads a stored Markdown value into a document. It is line
// based: each line that is not blank is one line of the document, so a
// single newline starts a new line (CommonMark would join the two, but a
// person typing into a scriptless textarea means the line they started), and
// blank lines only separate. Markdown cannot spell an empty line, so none
// is read.
//
// A single-line field reads no line markers at all: it has no lines, and a
// title that starts "1. " or "# " is those characters, not a list or a
// heading to be lowered away.
func parseMarkdown(source string, field Field) []line {
	// The same cleaning the HTML codec does, for the same reasons: the
	// browser sends invalid UTF-8 as U+FFFD, and a NUL is never a character
	// a person meant.
	source = cleanHTML(source)
	// A browser submits a textarea's newlines as CRLF; CommonMark reads a
	// lone CR as a newline too.
	source = strings.ReplaceAll(source, "\r\n", "\n")
	source = strings.ReplaceAll(source, "\r", "\n")
	atoms := field.atoms()
	var doc []line
	items := 0 // items so far in the numbered list the last line is in
	for _, raw := range strings.Split(source, "\n") {
		if strings.Trim(raw, htmlSpace) == "" {
			continue
		}
		// A block atom is a line holding its tag and nothing else. A
		// single-line field has no lines for one to own; parseInline makes
		// it its words there.
		if !field.Single && len(atoms) > 0 {
			rs := []rune(strings.Trim(raw, htmlSpace))
			if node, tag, end := mdAtomAt(rs, 0, atoms); node != nil && end == len(rs) && tag == "div" && atoms[node.name].Block {
				doc = append(doc, line{kind: kAtom, atom: node})
				items = 0
				continue
			}
		}
		kind, content := kParagraph, raw
		if !field.Single {
			kind, content = mdLineKind(raw, items)
		}
		if kind == kNumber {
			items++
		} else {
			items = 0
		}
		doc = append(doc, line{kind: kind, runs: parseInline(content, atoms)})
	}
	return doc
}

// mdLineKind reads a line's marker, only at the very start of the line:
// `# ` and `## ` are a heading, `### ` to `###### ` a subheading, `- `, `* `
// and `+ ` a bullet, and a number of up to nine digits then `.` or `)` and a
// space a numbered item. Anything else is a paragraph, marker and all.
//
// A number is an item only where the model can show the number typed: 1 to
// start a list, or the next number (or 1 again, the usual way of writing a
// list by hand) to continue one. The model has no start number, so
// "1990. A year" read as a list would come back as "1. A year", and that is
// a changed word, not a changed spelling.
func mdLineKind(raw string, items int) (lineKind, string) {
	hashes := 0
	for hashes < len(raw) && raw[hashes] == '#' {
		hashes++
	}
	if hashes >= 1 && hashes <= 6 && hashes < len(raw) && raw[hashes] == ' ' {
		if hashes <= 2 {
			return kHeading, raw[hashes+1:]
		}
		return kSubheading, raw[hashes+1:]
	}
	if len(raw) >= 2 && strings.IndexByte("-*+", raw[0]) >= 0 && raw[1] == ' ' {
		return kBullet, raw[2:]
	}
	digitsUsed := 0
	for digitsUsed < len(raw) && digitsUsed < 10 && '0' <= raw[digitsUsed] && raw[digitsUsed] <= '9' {
		digitsUsed++
	}
	if digitsUsed >= 1 && digitsUsed <= 9 && digitsUsed+1 < len(raw) && (raw[digitsUsed] == '.' || raw[digitsUsed] == ')') && raw[digitsUsed+1] == ' ' {
		if digits := raw[:digitsUsed]; digits == "1" || items > 0 && digits == strconv.Itoa(items+1) {
			return kNumber, raw[digitsUsed+2:]
		}
	}
	return kParagraph, raw
}

// mdSpace is what emphasis must not sit against: HTML's whitespace, the
// set the model already calls blank. A no-break space is a character a
// person typed, and the JS twin must agree on every one.
func mdSpace(char rune) bool { return char < 0x80 && strings.ContainsRune(htmlSpace, char) }

// mdWord is what `_` may not touch on its outer side ("snake_case" is
// text). Every non-ASCII character counts as a word character: Unicode's
// letter tables differ between Go's and the browser's versions, and erring
// this way leaves an underscore as literal text, never as a lost word.
func mdWord(char rune) bool {
	return char >= 0x80 || 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' || '0' <= char && char <= '9'
}

// asciiPunct is what a backslash escapes: CommonMark's set.
func asciiPunct(char rune) bool {
	return char < 0x80 && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", char)
}

// The kinds of item parseInline collects.
const (
	mdText      = iota // literal text
	mdDelim            // a run of * or _ that may open or close emphasis
	mdBracket          // a [ or ![ that is not (yet) a link; literal if it never becomes one
	mdLinkStart        // a [ that became a link
	mdLinkEnd          // the ](address) that closed it
	mdRaw              // rs[from:to] as typed: an image
	mdAtom             // an inline atom
)

type mdItem struct {
	kind int
	text string // mdText, and mdBracket's "[" or "!["

	// mdDelim. n is what is left unmatched (literal), orig the run's length
	// as written, which CommonMark's "rule of 3" reads.
	ch                rune
	n, orig           int
	canOpen, canClose bool
	prev, next        int    // the delimiter list, by item index; -1 for none
	openB, openI      int    // emphasis this run opens, after its literal part
	closeB, closeI    int    // and closes, before it
	href              string // mdLinkStart: "" when linkOK refused it
	from, to          int    // mdRaw
	atom              *atomNode
}

type mdBracketRef struct {
	item, pos int  // the [ item, and its position in the line (of the ! for an image)
	bottom    int  // the top delimiter when it was seen
	image     bool // ![: never deactivated by a link inside it, as in CommonMark
}

type mdParser struct {
	rs    []rune
	items []mdItem
	top   int // the last delimiter on the list, -1 for none
}

// parseInline reads one line's words. It is CommonMark's delimiter
// algorithm (the delimiter list, process_emphasis with its rule of 3, and
// links closed at their ]), cut down to the subset: `*` and `_` emphasis,
// where an opener is followed by a non-space and a closer preceded by one and
// `_` never touches a word character on its outer side; `[words](address)`
// and `[words](<address>)`; and a backslash before any ASCII punctuation.
// What does not match stays as the characters typed.
//
// atoms are the field's. An atom's tag is the one piece of HTML read as
// markup, and only in the writer's exact shape (mdAtomAt) and only for a name
// in atoms: everything else that looks like HTML is literal, below.
//
// Three things CommonMark gives meaning to are outside the model, and are
// read whole as the characters typed, with nothing inside them read as
// emphasis or a link: a code span, an image, and an HTML tag, comment or
// autolink. Reading inside them would take the asterisks out of
// `**literal**` or <span title="**x**"> and store something the person did
// not write.
//
// It is the real algorithm and not a simpler pairing because a person's
// unmatched asterisks have to come out literal ("2 * 3 * 4", "**a"), and
// the writer's own adjacent marks need its rules to read back: without the
// rule of 3, the `*` that opens italic in **a*b*c** would close against the
// `**` instead.
func parseInline(source string, atoms map[string]*Atom) []run {
	rs := []rune(source)
	parser := &mdParser{rs: rs, top: -1}
	sc := newMDScan(rs)
	var brackets []mdBracketRef
	// brackets[:dead] can no longer open a link. A count rather than a flag
	// on each, so closing a link does not walk every [ still open: 100,000
	// of them under 50,000 links cost seconds that way.
	dead := 0
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			parser.items = append(parser.items, mdItem{kind: mdText, text: text.String()})
			text.Reset()
		}
	}
	for index := 0; index < len(rs); {
		char := rs[index]
		switch {
		case char == '\\' && index+1 < len(rs) && asciiPunct(rs[index+1]):
			text.WriteRune(rs[index+1])
			index += 2
		case char == '*' || char == '_':
			limit := index
			for limit < len(rs) && rs[limit] == char {
				limit++
			}
			before, after := rune(' '), rune(' ') // the line's ends count as space
			if index > 0 {
				before = rs[index-1]
			}
			if limit < len(rs) {
				after = rs[limit]
			}
			canOpen, canClose := !mdSpace(after), !mdSpace(before)
			if char == '_' {
				canOpen = canOpen && !mdWord(before)
				canClose = canClose && !mdWord(after)
			}
			if !canOpen && !canClose {
				text.WriteString(string(rs[index:limit]))
				index = limit
				continue
			}
			flush()
			parser.items = append(parser.items, mdItem{kind: mdDelim, ch: char, n: limit - index, orig: limit - index,
				canOpen: canOpen, canClose: canClose, prev: parser.top, next: -1})
			delim := len(parser.items) - 1
			if parser.top >= 0 {
				parser.items[parser.top].next = delim
			}
			parser.top = delim
			index = limit
		case char == '`':
			limit := index
			for limit < len(rs) && rs[limit] == '`' {
				limit++
			}
			// A code span runs to the next run of exactly as many
			// backticks; with none, the run is just backticks.
			end := sc.codeEnd(limit, limit-index)
			if end < 0 {
				end = limit
			}
			text.WriteString(string(rs[index:end]))
			index = end
		case char == '<':
			if node, tag, end := mdAtomAt(rs, index, atoms); node != nil {
				if tag == "span" && !atoms[node.name].Block {
					flush()
					parser.items = append(parser.items, mdItem{kind: mdAtom, atom: node})
				} else {
					// A block atom inside a line, or an atom spelt with
					// the other tag: its words, as in an HTML value.
					text.WriteString(node.text)
				}
				index = end
				continue
			}
			end := sc.htmlEnd(index)
			if end < 0 {
				end = index + 1
			}
			text.WriteString(string(rs[index:end]))
			index = end
		case char == '[' || char == '!' && index+1 < len(rs) && rs[index+1] == '[':
			image := char == '!'
			flush()
			parser.items = append(parser.items, mdItem{kind: mdBracket, text: string(char)})
			if image {
				parser.items[len(parser.items)-1].text = "!["
			}
			brackets = append(brackets, mdBracketRef{item: len(parser.items) - 1, pos: index, bottom: parser.top, image: image})
			if index++; image {
				index++
			}
		case char == ']' && len(brackets) > 0:
			opening := brackets[len(brackets)-1]
			active := opening.image || len(brackets) > dead
			brackets = brackets[:len(brackets)-1]
			dead = min(dead, len(brackets))
			if !active {
				text.WriteRune(']')
				index++
				continue
			}
			href, end, ok := linkDest(rs, index+1)
			// A link needs words: "[](address)" read as one would show
			// nothing, and the address a person typed would vanish.
			if opening.image || !ok || strings.Trim(string(rs[opening.pos+1:index]), htmlSpace) == "" {
				// An image, or anything else shaped like a link that is
				// not one (a title, spaces, an empty address), is read
				// whole as the characters typed: emphasis read inside
				// "![**x**](a.png "t")" would take its asterisks. It is
				// recognised by its shape, not by whether the address
				// would make a link, so no address slips past.
				if !ok {
					end = sc.tailEnd(index + 1)
				}
				if end < 0 {
					text.WriteRune(']')
					index++
					continue
				}
				// Everything read since its [ or ![ goes back to being
				// the characters typed, and its delimiters leave the
				// list. It is kept as a range and copied only once runs
				// are built: an image inside an image is inside its
				// range, and copying each would make nested ones
				// quadratic.
				text.Reset()
				parser.items = append(parser.items[:opening.item], mdItem{kind: mdRaw, from: opening.pos, to: end})
				if parser.top = opening.bottom; parser.top >= 0 {
					parser.items[parser.top].next = -1
				}
				index = end
				continue
			}
			flush()
			parser.processEmphasis(opening.bottom)
			if !linkOK(href) {
				href = ""
			}
			parser.items[opening.item].kind, parser.items[opening.item].href = mdLinkStart, href
			parser.items = append(parser.items, mdItem{kind: mdLinkEnd})
			// No links inside links: a [ before this one can no longer
			// open one.
			dead = len(brackets)
			index = end
		default:
			text.WriteRune(char)
			index++
		}
	}
	flush()
	parser.processEmphasis(-1)
	return parser.runs()
}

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
	return &mdScan{rs: rs, noComment: len(rs), noQuote: [2]int{len(rs), len(rs)}}
}

// codeEnd is the end of the code span whose opening run of n backticks
// ends at from, or -1. The closing run is the first later run of exactly n.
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
// Where a tail read from j goes next depends only on j (an escape, a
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
		quoteAfter := make([]int, length) // the next quote of rs[j]'s kind after j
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
			case (char == '"' || char == '\'') && limit > 0 && (rs[limit-1] == ' ' || rs[limit-1] == '\t') && quoteAfter[limit] >= 0:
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

func mdAlpha(char rune) bool { return 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' }
func mdAlnum(char rune) bool { return mdAlpha(char) || '0' <= char && char <= '9' }

// htmlEnd is the end of the autolink, HTML comment or HTML tag that starts
// with the < at rs[i], or -1. The shapes are CommonMark's (raw HTML and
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
		for pos++; pos < length && (mdAlnum(rs[pos]) || strings.ContainsRune("+.-", rs[pos])); pos++ {
		}
		if width := pos - (index + 1); width >= 2 && width <= 32 && pos < length && rs[pos] == ':' {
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
	// <local@domain>
	pos = index + 1
	for pos < length && (mdAlnum(rs[pos]) || strings.ContainsRune(".!#$%&'*+/=?^_`{|}~-", rs[pos])) {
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
		if width := pos - start; width < 1 || width > 63 || !mdAlnum(rs[start]) || !mdAlnum(rs[pos-1]) || pos >= length {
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
	if index+3 >= length || rs[index+1] != '!' || rs[index+2] != '-' || rs[index+3] != '-' {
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

// quote is the index of the next q at or after from, or -1.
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

// tagEnd reads an open tag (name, attributes, optional /) or a closing tag.
func (scan *mdScan) tagEnd(index int) int {
	rs, length := scan.rs, len(scan.rs)
	ws := func(pos int) int {
		for pos < length && (rs[pos] == ' ' || rs[pos] == '\t') {
			pos++
		}
		return pos
	}
	name := func(pos int) int {
		for pos < length && (mdAlnum(rs[pos]) || rs[pos] == '-') {
			pos++
		}
		return pos
	}
	pos := index + 1
	closing := pos < length && rs[pos] == '/'
	if closing {
		pos++
	}
	if pos >= length || !mdAlpha(rs[pos]) {
		return -1
	}
	pos = name(pos + 1)
	if closing {
		if pos = ws(pos); pos < length && rs[pos] == '>' {
			return pos + 1
		}
		return -1
	}
	for {
		attrStart := ws(pos)
		switch {
		case attrStart < length && rs[attrStart] == '>':
			return attrStart + 1
		case attrStart+1 < length && rs[attrStart] == '/' && rs[attrStart+1] == '>':
			return attrStart + 2
		case attrStart == pos || attrStart >= length || !(mdAlpha(rs[attrStart]) || rs[attrStart] == '_' || rs[attrStart] == ':'):
			// An attribute needs space before it and a name.
			return -1
		}
		for pos = attrStart + 1; pos < length && (mdAlnum(rs[pos]) || strings.ContainsRune("_.:-", rs[pos])); pos++ {
		}
		valueStart := ws(pos)
		if valueStart >= length || rs[valueStart] != '=' {
			continue
		}
		if valueStart = ws(valueStart + 1); valueStart >= length {
			return -1
		}
		if char := rs[valueStart]; char == '"' || char == '\'' {
			after := scan.quote(char, valueStart+1)
			if after < 0 {
				return -1
			}
			pos = after + 1
			continue
		}
		start := valueStart
		for valueStart < length && !strings.ContainsRune(" \t\"'=<>`", rs[valueStart]) {
			valueStart++
		}
		if valueStart == start {
			return -1
		}
		pos = valueStart
	}
}

// mdAtomAt reads the atom tag that starts with the < at rs[i]: the node, the
// tag ("span" or "div") and the index after the closing tag, or a nil node.
// It is the writer's shape and nothing looser:
//
//	<span data-rst-atom="name" data-k="v">text</span>   (or div)
//
// attributes as name="value" in double quotes, names [a-z][a-z0-9-]*, in any
// order, the first of a name counting as in HTML; spaces or tabs between
// them; text up to the next <, which must start the closing tag. An atom is
// only a name in atoms; attributes it does not declare are read and dropped.
// Anything else (single quotes, a tag inside, an undeclared name) is not an
// atom, and the caller reads it as the literal it was.
//
// Inside the value and the text only &amp; &lt; &gt; &quot; &#13; and &#10;
// are character references, the ones mdAtomEscaper writes; any other & is
// itself. HTML's full table is not needed to read what the writer wrote, and
// a hand-written &copy; staying "&copy;" changes no word.
//
// It reads forward only and stops at the first < or " that ends a part, so
// a line of unclosed tags costs one pass.
func mdAtomAt(rs []rune, index int, atoms map[string]*Atom) (*atomNode, string, int) {
	if len(atoms) == 0 {
		return nil, "", 0
	}
	length := len(rs)
	has := func(pos int, literal string) bool {
		for _, char := range literal {
			if pos >= length || rs[pos] != char {
				return false
			}
			pos++
		}
		return true
	}
	tag := ""
	switch {
	case has(index, "<span"):
		tag = "span"
	case has(index, "<div"):
		tag = "div"
	default:
		return nil, "", 0
	}
	pos := index + 1 + len(tag)
	attrs := map[string]string{}
	for {
		attrStart := pos
		for attrStart < length && (rs[attrStart] == ' ' || rs[attrStart] == '\t') {
			attrStart++
		}
		if attrStart < length && rs[attrStart] == '>' {
			pos = attrStart + 1
			break
		}
		if attrStart == pos || attrStart >= length || rs[attrStart] < 'a' || rs[attrStart] > 'z' {
			return nil, "", 0
		}
		start := attrStart
		for attrStart < length && ('a' <= rs[attrStart] && rs[attrStart] <= 'z' || '0' <= rs[attrStart] && rs[attrStart] <= '9' || rs[attrStart] == '-') {
			attrStart++
		}
		name := string(rs[start:attrStart])
		if !has(attrStart, `="`) {
			return nil, "", 0
		}
		attrStart += 2
		vstart := attrStart
		for attrStart < length && rs[attrStart] != '"' {
			attrStart++
		}
		if attrStart >= length {
			return nil, "", 0
		}
		if _, seen := attrs[name]; !seen {
			attrs[name] = mdAtomUnescape(rs[vstart:attrStart])
		}
		pos = attrStart + 1
	}
	tstart := pos
	for pos < length && rs[pos] != '<' {
		pos++
	}
	if !has(pos, "</"+tag+">") {
		return nil, "", 0
	}
	name, named := attrs["data-rst-atom"]
	atom := atoms[name]
	if !named || atom == nil {
		return nil, "", 0
	}
	node := &atomNode{name: atom.Name, attrs: make(map[string]string, len(atom.Attrs)), text: mdAtomUnescape(rs[tstart:pos])}
	for _, key := range atom.Attrs {
		node.attrs[key] = attrs["data-"+key]
	}
	return node, tag, pos + len(tag) + 3
}

// mdAtomRefs are the character references an atom tag's value and text may
// hold in Markdown, and what each stands for.
var mdAtomRefs = []struct{ ref, char string }{
	{"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", `"`}, {"&#13;", "\r"}, {"&#10;", "\n"},
}

func mdAtomUnescape(rs []rune) string {
	text := string(rs)
	if !strings.Contains(text, "&") {
		return text
	}
	var builder strings.Builder
	for index := 0; index < len(text); {
		if text[index] == '&' {
			found := false
			for _, entity := range mdAtomRefs {
				if strings.HasPrefix(text[index:], entity.ref) {
					builder.WriteString(entity.char)
					index += len(entity.ref)
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		builder.WriteByte(text[index])
		index++
	}
	return builder.String()
}

// mdAtomEscaper escapes an atom tag's value and text in Markdown: what would
// end the value or the text, and the line breaks a Markdown line cannot hold.
var mdAtomEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r", "&#13;", "\n", "&#10;")

// mdAtomTag is an atom's tag as the Markdown writer spells it: the HTML
// writer's shape, attributes in name order, escaped by mdAtomEscaper.
func mdAtomTag(atom *atomNode, block bool) string {
	tag := "span"
	if block {
		tag = "div"
	}
	var builder strings.Builder
	builder.WriteString("<" + tag + ` data-rst-atom="` + atom.name + `"`)
	for _, key := range sortedAttrs(atom) {
		builder.WriteString(" data-" + key + `="` + mdAtomEscaper.Replace(atom.attrs[key]) + `"`)
	}
	builder.WriteString(">" + mdAtomEscaper.Replace(atom.text) + "</" + tag + ">")
	return builder.String()
}

// linkDest reads `(address)` or `(<address>)` starting at rs[p], returning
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
	var builder strings.Builder
	if pos < len(rs) && rs[pos] == '<' {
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

func (parser *mdParser) remove(delim int) {
	it := &parser.items[delim]
	if it.prev >= 0 {
		parser.items[it.prev].next = it.next
	}
	if it.next >= 0 {
		parser.items[it.next].prev = it.prev
	} else {
		parser.top = it.prev
	}
}

// processEmphasis is commonmark.js's processEmphasis over the delimiters
// above bottom, with its openers_bottom bound, which is what keeps a line of
// unmatched delimiters linear rather than quadratic. Each match takes two
// characters (bold) when both runs have two, else one (italic).
func (parser *mdParser) processEmphasis(bottom int) {
	if parser.top == bottom {
		return
	}
	var openersBottom [12]int
	for index := range openersBottom {
		openersBottom[index] = bottom
	}
	closer := parser.top
	for closer >= 0 && parser.items[closer].prev != bottom {
		closer = parser.items[closer].prev
	}
	for closer >= 0 {
		closing := &parser.items[closer]
		if !closing.canClose {
			closer = closing.next
			continue
		}
		key := closing.orig % 3
		if closing.canOpen {
			key += 3
		}
		if closing.ch == '*' {
			key += 6
		}
		opener, found := closing.prev, false
		for opener >= 0 && opener != bottom && opener != openersBottom[key] {
			opening := &parser.items[opener]
			odd := (closing.canOpen || opening.canClose) && closing.orig%3 != 0 && (opening.orig+closing.orig)%3 == 0
			if opening.ch == closing.ch && opening.canOpen && !odd {
				found = true
				break
			}
			opener = opening.prev
		}
		if !found {
			old := closer
			closer = closing.next
			openersBottom[key] = parser.items[old].prev
			if !parser.items[old].canOpen {
				parser.remove(old)
			}
			continue
		}
		opening := &parser.items[opener]
		use := 1
		if closing.n >= 2 && opening.n >= 2 {
			use = 2
		}
		opening.n -= use
		closing.n -= use
		if use == 2 {
			opening.openB++
			closing.closeB++
		} else {
			opening.openI++
			closing.closeI++
		}
		// Delimiters between the two can match nothing now: emphasis
		// does not cross.
		opening.next, closing.prev = closer, opener
		if opening.n == 0 {
			parser.remove(opener)
		}
		if closing.n == 0 {
			next := closing.next
			parser.remove(closer)
			closer = next
		}
	}
	for parser.top >= 0 && parser.top != bottom {
		parser.remove(parser.top)
	}
}

// runs turns the matched items into runs. A delimiter run closes what it
// closes, leaves its unmatched characters as text, then opens what it opens:
// closing takes characters from its left and opening from its right, so the
// literal ones sit between.
func (parser *mdParser) runs() []run {
	var out []run
	bold, italic, href := 0, 0, ""
	emit := func(text string) {
		if text != "" {
			out = append(out, run{text: text, bold: bold > 0, italic: italic > 0, href: href})
		}
	}
	for _, it := range parser.items {
		switch it.kind {
		case mdText:
			emit(it.text)
		case mdRaw:
			emit(string(parser.rs[it.from:it.to]))
		case mdAtom:
			out = append(out, run{atom: it.atom, bold: bold > 0, italic: italic > 0, href: href})
		case mdDelim:
			bold -= it.closeB
			italic -= it.closeI
			emit(strings.Repeat(string(it.ch), it.n))
			bold += it.openB
			italic += it.openI
		case mdBracket:
			emit(it.text)
		case mdLinkStart:
			href = it.href
		case mdLinkEnd:
			href = ""
		}
	}
	return mergeRuns(out)
}

// writeMarkdown is a document's stored Markdown: `## ` heading, `### `
// subheading, `- ` bullet, `N. ` numbered from 1 in each list, a paragraph
// bare, a block atom as its tag alone on its line; a blank line between
// blocks and none between the items of one list. Empty lines are not
// written: Markdown has no spelling for one.
func writeMarkdown(doc []line) string {
	lines := mdLines(doc)
	var builder strings.Builder
	length := 0
	for index, block := range lines {
		listGoesOn := index > 0 && block.kind == lines[index-1].kind && (block.kind == kBullet || block.kind == kNumber)
		switch {
		case listGoesOn:
			builder.WriteString("\n")
		case index > 0:
			builder.WriteString("\n\n")
		}
		switch block.kind {
		case kHeading:
			builder.WriteString("## ")
		case kSubheading:
			builder.WriteString("### ")
		case kBullet:
			builder.WriteString("- ")
		case kNumber:
			if !listGoesOn {
				length = 0
			}
			length++
			builder.WriteString(strconv.Itoa(length) + ". ")
		case kAtom:
			builder.WriteString(mdAtomTag(block.atom, true))
			continue
		}
		out, _ := spellInline(block.runs, true)
		builder.WriteString(out)
	}
	return builder.String()
}

// mdLines is the lines the writer writes. A newline inside a line's words
// (bare text read as HTML can hold one) would start a new line on the next
// read, so the line is split there now, the rest becoming paragraphs; and
// lines with no words go, since they cannot be spelt. A block atom's line is
// kept as it is, and an inline atom is never split: the tag escapes its own
// line breaks.
func mdLines(doc []line) []line {
	var out []line
	for _, block := range doc {
		if block.kind == kAtom {
			out = append(out, block)
			continue
		}
		cur := line{kind: block.kind}
		for _, part := range block.runs {
			if part.atom != nil {
				cur.runs = append(cur.runs, part)
				continue
			}
			pieces := strings.Split(strings.ReplaceAll(strings.ReplaceAll(part.text, "\r\n", "\n"), "\r", "\n"), "\n")
			for index, piece := range pieces {
				if index > 0 {
					out = append(out, cur)
					cur = line{kind: kParagraph}
				}
				part.text = piece
				cur.runs = append(cur.runs, part)
			}
		}
		out = append(out, cur)
	}
	kept := out[:0]
	for _, block := range out {
		if block.runs = mergeRuns(block.runs); block.kind == kAtom || !blank(block.runs) {
			kept = append(kept, block)
		}
	}
	return kept
}

// mdShape is a line's runs as Markdown can spell them. Emphasis cannot
// start or end on a space ("Hello** world**" is not bold in Markdown), so a
// mark's leading and trailing spaces move outside it; and a link must have
// words, so a link on nothing but spaces keeps the spaces and loses the
// address. Bold is trimmed inside each link and italic inside each bold
// stretch, since the writer nests link outside bold outside italic.
func mdShape(runs []run) []run {
	rs := mergeRuns(runs)
	for index := 0; index < len(rs); {
		limit := index + 1
		for limit < len(rs) && rs[limit].href == rs[index].href {
			limit++
		}
		if rs[index].href != "" && blank(rs[index:limit]) {
			for pos := index; pos < limit; pos++ {
				rs[pos].href = ""
			}
		}
		index = limit
	}
	rs = unmarkEdges(mergeRuns(rs),
		func(part run) bool { return part.bold },
		func(part *run) { part.bold = false },
		func(left, right run) bool { return left.href == right.href })
	rs = unmarkEdges(rs,
		func(part run) bool { return part.italic },
		func(part *run) { part.italic = false },
		func(left, right run) bool { return left.href == right.href && left.bold == right.bold })
	return mergeRuns(rs)
}

// unmarkEdges clears a mark from the spaces at each end of every stretch of
// runs that carries it (a stretch being runs that have it and are alike).
func unmarkEdges(rs []run, has func(run) bool, clear func(*run), alike func(left, right run) bool) []run {
	out := make([]run, 0, len(rs)+2)
	for index := 0; index < len(rs); {
		if !has(rs[index]) {
			out = append(out, rs[index])
			index++
			continue
		}
		limit := index + 1
		for limit < len(rs) && has(rs[limit]) && alike(rs[index], rs[limit]) {
			limit++
		}
		group := append([]run(nil), rs[index:limit]...)
		var head, tail []run
		for len(group) > 0 {
			text := group[0].text
			spaces := len(text) - len(strings.TrimLeft(text, htmlSpace))
			if spaces == 0 {
				break
			}
			sp := group[0]
			sp.text = text[:spaces]
			clear(&sp)
			head = append(head, sp)
			if spaces < len(text) {
				group[0].text = text[spaces:]
				break
			}
			group = group[1:]
		}
		for len(group) > 0 {
			text := group[len(group)-1].text
			spaces := len(strings.TrimRight(text, htmlSpace))
			if spaces == len(text) {
				break
			}
			sp := group[len(group)-1]
			sp.text = text[spaces:]
			clear(&sp)
			tail = append([]run{sp}, tail...)
			if spaces > 0 {
				group[len(group)-1].text = text[:spaces]
				break
			}
			group = group[:len(group)-1]
		}
		out = append(out, head...)
		out = append(out, group...)
		out = append(out, tail...)
		index = limit
	}
	return out
}

// spellInline writes one line's words and returns them with the runs a
// reader will get back from them, which are the line's runs as mdShape
// leaves them unless a mark had to go.
//
// CommonMark cannot spell every arrangement of marks: italic, then bold
// italic, then bold, with no spaces between (*a****b*c**), reads back as
// something else under its rule of 3. So each spelling is read back before
// it is used, and the first that reads back exactly wins:
//
//  1. italic as `*` everywhere, the spelling the brief and Task 7 expect;
//  2. italic as `_` wherever no word character touches it from outside,
//     which keeps it from merging with a neighbouring `**`;
//  3. and 4. the same two with bold closed and opened again around every
//     run, so each run carries its own delimiters. Inside a word only `*`
//     can mark, and a lone `*` between two letters both opens and closes:
//     bold a9é with italic on a and é, spelt ***a*9*é***, reads back with
//     the 9 italic. Spelt ***a*****9*****é***, every delimiter run is long
//     enough for the rule of 3 to pair it as written;
//  5. the line without italic;
//  6. the line without bold or italic, which cannot misread: every
//     literal `*` and `_` is escaped, so only links remain, and a link
//     always has words.
//
// Only marks are ever given up, never words, and only on the rare line
// that needs it (TestMarkdownWriterRoundTrip counts them). The editor
// takes the same marks off the screen when that happens (rte-editor.js's
// keptMarks), so what it shows is what is stored.
//
// Each spelling is read back knowing the atoms the line holds, which are the
// field's: the reader only ever produced declared ones.
func spellInline(runs []run, lineStart bool) (string, []run) {
	want := mdShape(runs)
	atoms := runAtoms(want)
	for step := 1; ; step++ {
		candidate := want
		switch step {
		case 5:
			candidate = withoutMarks(want, false, true)
		case 6:
			candidate = withoutMarks(want, true, true)
		}
		out := spellRuns(candidate, step == 2 || step == 4, step == 3 || step == 4, lineStart)
		if step == 6 || runsEqual(parseInline(out, atoms), candidate) {
			return out, candidate
		}
	}
}

// runAtoms declares the inline atoms runs hold, with the attributes each
// carries (an atomNode has every attribute its declaration names), so a
// spelling of the runs can be read back as the field would read it.
func runAtoms(runs []run) map[string]*Atom {
	var atoms map[string]*Atom
	for _, part := range runs {
		if part.atom == nil {
			continue
		}
		if atoms == nil {
			atoms = map[string]*Atom{}
		}
		if atoms[part.atom.name] == nil {
			decl := &Atom{Name: part.atom.name}
			for key := range part.atom.attrs {
				decl.Attrs = append(decl.Attrs, key)
			}
			atoms[decl.Name] = decl
		}
	}
	return atoms
}

func withoutMarks(runs []run, bold, italic bool) []run {
	out := make([]run, len(runs))
	for index, part := range runs {
		part.bold = part.bold && !bold
		part.italic = part.italic && !italic
		out[index] = part
	}
	return mergeRuns(out)
}

func runsEqual(left, right []run) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].text != right[index].text || left[index].bold != right[index].bold || left[index].italic != right[index].italic || left[index].href != right[index].href ||
			!sameAtom(left[index].atom, right[index].atom) {
			return false
		}
	}
	return true
}

// mdTextEscaper escapes what would otherwise read as syntax anywhere in a
// line: emphasis, link brackets, the backslash itself, and < > and ` so that
// HTML and code spans a CommonMark tool would act on read as typed there too.
var mdTextEscaper = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "`", "\\`")

// mdDestEscaper escapes a link address. `<` and `>` would end or break the
// angle form, and a backslash would escape what follows it.
var mdDestEscaper = strings.NewReplacer(`\`, `\\`, "<", `\<`, ">", `\>`)

// spellRuns writes runs that mdShape has shaped, nesting link outside bold
// outside italic. underscore spells italic as `_` where it may, and split
// gives every bold run its own `**` pair rather than one pair around a
// stretch of them (spellInline). lineStart escapes what would read as a
// line marker at the start.
func spellRuns(runs []run, underscore, split, lineStart bool) string {
	// pieces are the output in order; italics holds each italic pair's two
	// piece indexes, so its spelling can be chosen once its neighbours are.
	var pieces []string
	var italics [][2]int
	add := func(text string) { pieces = append(pieces, text) }
	for len(runs) > 0 {
		linkEnd := 1
		for linkEnd < len(runs) && runs[linkEnd].href == runs[0].href {
			linkEnd++
		}
		group, href := runs[:linkEnd], runs[0].href
		runs = runs[linkEnd:]
		if href != "" {
			// "!" then "[" would read back as an image, which is
			// literal text, and the link would be lost.
			if last := len(pieces) - 1; last >= 0 && strings.HasSuffix(pieces[last], "!") {
				pieces[last] = pieces[last][:len(pieces[last])-1] + `\!`
			}
			add("[")
		}
		for len(group) > 0 {
			boldEnd := 1
			for !split && boldEnd < len(group) && group[boldEnd].bold == group[0].bold {
				boldEnd++
			}
			bold := group[0].bold
			if bold {
				add("**")
			}
			for _, part := range group[:boldEnd] {
				text := mdTextEscaper.Replace(part.text)
				if part.atom != nil {
					text = mdAtomTag(part.atom, false)
				}
				if part.italic {
					italics = append(italics, [2]int{len(pieces), len(pieces) + 2})
					add("*")
					add(text)
					add("*")
					continue
				}
				if lineStart && len(pieces) == 0 && part.atom == nil {
					text = escapeLineStart(text)
				}
				add(text)
			}
			if bold {
				add("**")
			}
			group = group[boldEnd:]
		}
		if href != "" {
			add("](" + mdDest(href) + ")")
		}
	}
	if underscore {
		for _, it := range italics {
			if !mdWord(lastRune(pieces[:it[0]])) && !mdWord(firstRune(pieces[it[1]+1:])) {
				pieces[it[0]], pieces[it[1]] = "_", "_"
			}
		}
	}
	return strings.Join(pieces, "")
}

// lastRune is the last character of pieces joined, or a space (the line's
// edge, which no emphasis rule treats as a word) when there is none.
func lastRune(pieces []string) rune {
	for index := len(pieces) - 1; index >= 0; index-- {
		if rs := []rune(pieces[index]); len(rs) > 0 {
			return rs[len(rs)-1]
		}
	}
	return ' '
}

func firstRune(pieces []string) rune {
	for _, piece := range pieces {
		for _, char := range piece {
			return char
		}
	}
	return ' '
}

// escapeLineStart escapes, in text that starts a line, what the reader
// would take for a line marker: `#`, `-` and `+`, and the `.` or `)` after a
// run of digits. `*` is escaped everywhere already. It is done whether or not
// a space follows, which costs a backslash and saves a rule.
func escapeLineStart(text string) string {
	if text != "" && strings.IndexByte("#-+", text[0]) >= 0 {
		return `\` + text
	}
	digitsUsed := 0
	for digitsUsed < len(text) && '0' <= text[digitsUsed] && text[digitsUsed] <= '9' {
		digitsUsed++
	}
	if digitsUsed > 0 && digitsUsed < len(text) && (text[digitsUsed] == '.' || text[digitsUsed] == ')') {
		return text[:digitsUsed] + `\` + text[digitsUsed:]
	}
	return text
}

// mdDest is a link address as written: in angle brackets when it holds a
// space or a parenthesis, which the bare form cannot.
func mdDest(href string) string {
	if strings.ContainsAny(href, " ()") {
		return "<" + mdDestEscaper.Replace(href) + ">"
	}
	return mdDestEscaper.Replace(href)
}
