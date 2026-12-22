package rte

import "strings"

// The kinds of item parseInline collects.
const (
	mdText      = iota // literal text
	mdDelim            // a run of * or _ that may open or close emphasis
	mdBracket          // Literal [ or ![ until a link closes it.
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
	item, pos int  // the item and its [ or ! position
	bottom    int  // the top delimiter when it was seen
	image     bool // A nested link cannot deactivate ![.
}

type mdParser struct {
	rs       []rune
	items    []mdItem
	top      int // the last delimiter on the list, -1 for none
	text     strings.Builder
	scan     *mdScan
	atoms    map[string]*Atom
	brackets []mdBracketRef
	// A link invalidates all earlier link openers. Count them so that
	// closing links inside many unmatched brackets still takes one pass.
	dead int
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
	parser := &mdParser{rs: rs, top: -1, scan: newMDScan(rs), atoms: atoms}
	for index := 0; index < len(rs); {
		index = parser.consume(index)
	}
	parser.flush()
	parser.processEmphasis(-1)
	return parser.runs()
}

func (parser *mdParser) flush() {
	if parser.text.Len() == 0 {
		return
	}
	part := mdItem{kind: mdText, text: parser.text.String()}
	parser.items = append(parser.items, part)
	parser.text.Reset()
}

func (parser *mdParser) consume(index int) int {
	rs, char := parser.rs, parser.rs[index]
	switch {
	case char == '\\' && index+1 < len(rs) && asciiPunct(rs[index+1]):
		parser.text.WriteRune(rs[index+1])
		return index + 2
	case char == '*' || char == '_':
		return parser.delimiter(index, char)
	case char == '`':
		return parser.codeSpan(index)
	case char == '<':
		return parser.angle(index)
	case char == '[' || char == '!' && index+1 < len(rs) && rs[index+1] == '[':
		return parser.bracket(index, char == '!')
	case char == ']' && len(parser.brackets) > 0:
		if end := parser.closeBracket(index); end > 0 {
			return end
		}
	}
	parser.text.WriteRune(char)
	return index + 1
}

func (parser *mdParser) delimiter(index int, char rune) int {
	rs := parser.rs
	limit := index
	for limit < len(rs) && rs[limit] == char {
		limit++
	}
	before, after := rune(' '), rune(' ') // Line ends count as spaces.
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
		parser.text.WriteString(string(rs[index:limit]))
		return limit
	}
	parser.flush()
	delim := len(parser.items)
	parser.items = append(parser.items, mdItem{
		kind: mdDelim, ch: char, n: limit - index, orig: limit - index,
		canOpen: canOpen, canClose: canClose, prev: parser.top, next: -1,
	})
	if parser.top >= 0 {
		parser.items[parser.top].next = delim
	}
	parser.top = delim
	return limit
}

// An unmatched run of backticks leaves the following words editable.
func (parser *mdParser) codeSpan(index int) int {
	limit := index
	for limit < len(parser.rs) && parser.rs[limit] == '`' {
		limit++
	}
	end := parser.scan.codeEnd(limit, limit-index)
	if end < 0 {
		end = limit
	}
	parser.text.WriteString(string(parser.rs[index:end]))
	return end
}

func (parser *mdParser) angle(index int) int {
	node, tag, end := mdAtomAt(parser.rs, index, parser.atoms)
	if node == nil {
		end = max(index+1, parser.scan.htmlEnd(index))
		parser.text.WriteString(string(parser.rs[index:end]))
		return end
	}
	// Keep a misplaced picture identifiable until literal Markdown
	// (such as an image label) has been put back by literalLink.
	atom := parser.atoms[node.name]
	if atom == &pictureAtom || tag == "span" && !atom.Block {
		parser.flush()
		parser.items = append(parser.items, mdItem{kind: mdAtom, atom: node})
	} else {
		// A misplaced block atom keeps its words, as in an HTML field.
		parser.text.WriteString(node.text)
	}
	return end
}

func (parser *mdParser) bracket(index int, image bool) int {
	parser.flush()
	text := "["
	if image {
		text = "!["
	}
	parser.brackets = append(parser.brackets, mdBracketRef{
		item: len(parser.items), pos: index, bottom: parser.top, image: image,
	})
	parser.items = append(parser.items, mdItem{kind: mdBracket, text: text})
	return index + len(text)
}

func (parser *mdParser) closeBracket(index int) int {
	last := len(parser.brackets) - 1
	opening := parser.brackets[last]
	active := opening.image || last >= parser.dead
	parser.brackets = parser.brackets[:last]
	parser.dead = min(parser.dead, last)
	if !active {
		return -1
	}
	href, end, ok := linkDest(parser.rs, index+1)
	// An empty link hides the address. Keep the entire sequence literal
	// for images and unsupported link syntax too, including any marks.
	if opening.image || !ok ||
		strings.Trim(string(parser.rs[opening.pos+1:index]), htmlSpace) == "" {
		if !ok {
			end = parser.scan.tailEnd(index + 1)
		}
		if end >= 0 {
			parser.literalLink(opening, end)
		}
		return end
	}
	parser.flush()
	parser.processEmphasis(opening.bottom)
	if !linkOK(href) {
		href = ""
	}
	parser.items[opening.item].kind = mdLinkStart
	parser.items[opening.item].href = href
	parser.items = append(parser.items, mdItem{kind: mdLinkEnd})
	parser.dead = len(parser.brackets)
	return end
}

// Remember a range instead of copying each image's source including
// the images inside it. Deeply nested images would cost quadratic time.
func (parser *mdParser) literalLink(opening mdBracketRef, end int) {
	parser.text.Reset()
	raw := mdItem{kind: mdRaw, from: opening.pos, to: end}
	parser.items = append(parser.items[:opening.item], raw)
	parser.top = opening.bottom
	if parser.top >= 0 {
		parser.items[parser.top].next = -1
	}
}
