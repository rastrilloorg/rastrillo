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
func parseMarkdown(s string, f Field) []line {
	// The same cleaning the HTML codec does, for the same reasons: the
	// browser sends invalid UTF-8 as U+FFFD, and a NUL is never a character
	// a person meant.
	s = cleanHTML(s)
	// A browser submits a textarea's newlines as CRLF; CommonMark reads a
	// lone CR as a newline too.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	atoms := f.atoms()
	var doc []line
	items := 0 // items so far in the numbered list the last line is in
	for _, raw := range strings.Split(s, "\n") {
		if strings.Trim(raw, htmlSpace) == "" {
			continue
		}
		// A block atom is a line holding its tag and nothing else. A
		// single-line field has no lines for one to own; parseInline makes
		// it its words there.
		if !f.Single && len(atoms) > 0 {
			rs := []rune(strings.Trim(raw, htmlSpace))
			if node, tag, end := mdAtomAt(rs, 0, atoms); node != nil && end == len(rs) && tag == "div" && atoms[node.name].Block {
				doc = append(doc, line{kind: kAtom, atom: node})
				items = 0
				continue
			}
		}
		kind, content := kParagraph, raw
		if !f.Single {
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
	n := 0
	for n < len(raw) && raw[n] == '#' {
		n++
	}
	if n >= 1 && n <= 6 && n < len(raw) && raw[n] == ' ' {
		if n <= 2 {
			return kHeading, raw[n+1:]
		}
		return kSubheading, raw[n+1:]
	}
	if len(raw) >= 2 && strings.IndexByte("-*+", raw[0]) >= 0 && raw[1] == ' ' {
		return kBullet, raw[2:]
	}
	d := 0
	for d < len(raw) && d < 10 && '0' <= raw[d] && raw[d] <= '9' {
		d++
	}
	if d >= 1 && d <= 9 && d+1 < len(raw) && (raw[d] == '.' || raw[d] == ')') && raw[d+1] == ' ' {
		if digits := raw[:d]; digits == "1" || items > 0 && digits == strconv.Itoa(items+1) {
			return kNumber, raw[d+2:]
		}
	}
	return kParagraph, raw
}

// mdSpace is what emphasis must not sit against: HTML's whitespace, the
// set the model already calls blank. A no-break space is a character a
// person typed, and the JS twin must agree on every one.
func mdSpace(c rune) bool { return c < 0x80 && strings.ContainsRune(htmlSpace, c) }

// mdWord is what `_` may not touch on its outer side ("snake_case" is
// text). Every non-ASCII character counts as a word character: Unicode's
// letter tables differ between Go's and the browser's versions, and erring
// this way leaves an underscore as literal text, never as a lost word.
func mdWord(c rune) bool {
	return c >= 0x80 || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// asciiPunct is what a backslash escapes: CommonMark's set.
func asciiPunct(c rune) bool {
	return c < 0x80 && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c)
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
func parseInline(s string, atoms map[string]*Atom) []run {
	rs := []rune(s)
	p := &mdParser{rs: rs, top: -1}
	sc := newMDScan(rs)
	var brackets []mdBracketRef
	// brackets[:dead] can no longer open a link. A count rather than a flag
	// on each, so closing a link does not walk every [ still open: 100,000
	// of them under 50,000 links cost seconds that way.
	dead := 0
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			p.items = append(p.items, mdItem{kind: mdText, text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(rs); {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs) && asciiPunct(rs[i+1]):
			text.WriteRune(rs[i+1])
			i += 2
		case c == '*' || c == '_':
			j := i
			for j < len(rs) && rs[j] == c {
				j++
			}
			before, after := rune(' '), rune(' ') // the line's ends count as space
			if i > 0 {
				before = rs[i-1]
			}
			if j < len(rs) {
				after = rs[j]
			}
			canOpen, canClose := !mdSpace(after), !mdSpace(before)
			if c == '_' {
				canOpen = canOpen && !mdWord(before)
				canClose = canClose && !mdWord(after)
			}
			if !canOpen && !canClose {
				text.WriteString(string(rs[i:j]))
				i = j
				continue
			}
			flush()
			p.items = append(p.items, mdItem{kind: mdDelim, ch: c, n: j - i, orig: j - i,
				canOpen: canOpen, canClose: canClose, prev: p.top, next: -1})
			d := len(p.items) - 1
			if p.top >= 0 {
				p.items[p.top].next = d
			}
			p.top = d
			i = j
		case c == '`':
			j := i
			for j < len(rs) && rs[j] == '`' {
				j++
			}
			// A code span runs to the next run of exactly as many
			// backticks; with none, the run is just backticks.
			end := sc.codeEnd(j, j-i)
			if end < 0 {
				end = j
			}
			text.WriteString(string(rs[i:end]))
			i = end
		case c == '<':
			if node, tag, end := mdAtomAt(rs, i, atoms); node != nil {
				if tag == "span" && !atoms[node.name].Block {
					flush()
					p.items = append(p.items, mdItem{kind: mdAtom, atom: node})
				} else {
					// A block atom inside a line, or an atom spelt with
					// the other tag: its words, as in an HTML value.
					text.WriteString(node.text)
				}
				i = end
				continue
			}
			end := sc.htmlEnd(i)
			if end < 0 {
				end = i + 1
			}
			text.WriteString(string(rs[i:end]))
			i = end
		case c == '[' || c == '!' && i+1 < len(rs) && rs[i+1] == '[':
			image := c == '!'
			flush()
			p.items = append(p.items, mdItem{kind: mdBracket, text: string(c)})
			if image {
				p.items[len(p.items)-1].text = "!["
			}
			brackets = append(brackets, mdBracketRef{item: len(p.items) - 1, pos: i, bottom: p.top, image: image})
			if i++; image {
				i++
			}
		case c == ']' && len(brackets) > 0:
			b := brackets[len(brackets)-1]
			active := b.image || len(brackets) > dead
			brackets = brackets[:len(brackets)-1]
			dead = min(dead, len(brackets))
			if !active {
				text.WriteRune(']')
				i++
				continue
			}
			href, end, ok := linkDest(rs, i+1)
			// A link needs words: "[](address)" read as one would show
			// nothing, and the address a person typed would vanish.
			if b.image || !ok || strings.Trim(string(rs[b.pos+1:i]), htmlSpace) == "" {
				// An image, or anything else shaped like a link that is
				// not one (a title, spaces, an empty address), is read
				// whole as the characters typed: emphasis read inside
				// "![**x**](a.png "t")" would take its asterisks. It is
				// recognised by its shape, not by whether the address
				// would make a link, so no address slips past.
				if !ok {
					end = sc.tailEnd(i + 1)
				}
				if end < 0 {
					text.WriteRune(']')
					i++
					continue
				}
				// Everything read since its [ or ![ goes back to being
				// the characters typed, and its delimiters leave the
				// list. It is kept as a range and copied only once runs
				// are built: an image inside an image is inside its
				// range, and copying each would make nested ones
				// quadratic.
				text.Reset()
				p.items = append(p.items[:b.item], mdItem{kind: mdRaw, from: b.pos, to: end})
				if p.top = b.bottom; p.top >= 0 {
					p.items[p.top].next = -1
				}
				i = end
				continue
			}
			flush()
			p.processEmphasis(b.bottom)
			if !linkOK(href) {
				href = ""
			}
			p.items[b.item].kind, p.items[b.item].href = mdLinkStart, href
			p.items = append(p.items, mdItem{kind: mdLinkEnd})
			// No links inside links: a [ before this one can no longer
			// open one.
			dead = len(brackets)
			i = end
		default:
			text.WriteRune(c)
			i++
		}
	}
	flush()
	p.processEmphasis(-1)
	return p.runs()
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
func (s *mdScan) codeEnd(from, n int) int {
	if s.ticks == nil {
		s.ticks, s.tickNext = map[int][]int{}, map[int]int{}
		for i := 0; i < len(s.rs); {
			if s.rs[i] != '`' {
				i++
				continue
			}
			j := i
			for j < len(s.rs) && s.rs[j] == '`' {
				j++
			}
			s.ticks[j-i] = append(s.ticks[j-i], i)
			i = j
		}
	}
	runs, k := s.ticks[n], s.tickNext[n]
	for k < len(runs) && runs[k] < from {
		k++
	}
	s.tickNext[n] = k
	if k == len(runs) {
		return -1
	}
	return runs[k] + n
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
func (s *mdScan) tailEnd(open int) int {
	rs, n := s.rs, len(s.rs)
	if open >= n || rs[open] != '(' {
		return -1
	}
	if s.closeAt == nil {
		next := map[rune]int{'"': -1, '\'': -1}
		quoteAfter := make([]int, n) // the next quote of rs[j]'s kind after j
		for j := n - 1; j >= 0; j-- {
			if c := rs[j]; c == '"' || c == '\'' {
				quoteAfter[j] = next[c]
				next[c] = j
			}
		}
		s.closeAt = make([]int, n+1)
		s.closeAt[n] = -1
		for j := n - 1; j >= 0; j-- {
			c := rs[j]
			switch {
			case c == '\\' && j+1 < n && asciiPunct(rs[j+1]):
				s.closeAt[j] = s.closeAt[j+2]
			case (c == '"' || c == '\'') && j > 0 && (rs[j-1] == ' ' || rs[j-1] == '\t') && quoteAfter[j] >= 0:
				s.closeAt[j] = s.closeAt[quoteAfter[j]+1]
			case c == ')':
				s.closeAt[j] = j
			case c == '(':
				s.closeAt[j] = -1
				if m := s.closeAt[j+1]; m >= 0 {
					s.closeAt[j] = s.closeAt[m+1]
				}
			default:
				s.closeAt[j] = s.closeAt[j+1]
			}
		}
	}
	if m := s.closeAt[open+1]; m >= 0 {
		return m + 1
	}
	return -1
}

func mdAlpha(c rune) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func mdAlnum(c rune) bool { return mdAlpha(c) || '0' <= c && c <= '9' }

// htmlEnd is the end of the autolink, HTML comment or HTML tag that starts
// with the < at rs[i], or -1. The shapes are CommonMark's (raw HTML and
// autolinks), within one line; processing instructions, declarations and
// CDATA are not among them and stay ordinary text.
func (s *mdScan) htmlEnd(i int) int {
	if e := s.autolinkEnd(i); e > 0 {
		return e
	}
	if e := s.commentEnd(i); e > 0 {
		return e
	}
	return s.tagEnd(i)
}

func (s *mdScan) autolinkEnd(i int) int {
	rs, n := s.rs, len(s.rs)
	// <scheme:address>, the scheme 2 to 32 characters.
	p := i + 1
	if p < n && mdAlpha(rs[p]) {
		for p++; p < n && (mdAlnum(rs[p]) || strings.ContainsRune("+.-", rs[p])); p++ {
		}
		if l := p - (i + 1); l >= 2 && l <= 32 && p < n && rs[p] == ':' {
			for p++; p < n; p++ {
				c := rs[p]
				if c == '>' {
					return p + 1
				}
				if c <= ' ' || c == 0x7f || c == '<' {
					break
				}
			}
		}
	}
	// <local@domain>
	p = i + 1
	for p < n && (mdAlnum(rs[p]) || strings.ContainsRune(".!#$%&'*+/=?^_`{|}~-", rs[p])) {
		p++
	}
	if p == i+1 || p >= n || rs[p] != '@' {
		return -1
	}
	for p++; ; p++ {
		start := p
		for p < n && (mdAlnum(rs[p]) || rs[p] == '-') {
			p++
		}
		if l := p - start; l < 1 || l > 63 || !mdAlnum(rs[start]) || !mdAlnum(rs[p-1]) || p >= n {
			return -1
		}
		if rs[p] == '>' {
			return p + 1
		}
		if rs[p] != '.' {
			return -1
		}
	}
}

func (s *mdScan) commentEnd(i int) int {
	rs, n := s.rs, len(s.rs)
	if i+3 >= n || rs[i+1] != '!' || rs[i+2] != '-' || rs[i+3] != '-' {
		return -1
	}
	p := i + 4
	switch {
	case p < n && rs[p] == '>': // <!-->
		return p + 1
	case p+1 < n && rs[p] == '-' && rs[p+1] == '>': // <!--->
		return p + 2
	}
	if p >= s.noComment {
		return -1
	}
	for q := p; q+2 < n; q++ {
		if rs[q] == '-' && rs[q+1] == '-' && rs[q+2] == '>' {
			return q + 3
		}
	}
	s.noComment = p
	return -1
}

// quote is the index of the next q at or after from, or -1.
func (s *mdScan) quote(q rune, from int) int {
	k := 0
	if q == '\'' {
		k = 1
	}
	if from >= s.noQuote[k] {
		return -1
	}
	for p := from; p < len(s.rs); p++ {
		if s.rs[p] == q {
			return p
		}
	}
	s.noQuote[k] = from
	return -1
}

// tagEnd reads an open tag (name, attributes, optional /) or a closing tag.
func (s *mdScan) tagEnd(i int) int {
	rs, n := s.rs, len(s.rs)
	ws := func(p int) int {
		for p < n && (rs[p] == ' ' || rs[p] == '\t') {
			p++
		}
		return p
	}
	name := func(p int) int {
		for p < n && (mdAlnum(rs[p]) || rs[p] == '-') {
			p++
		}
		return p
	}
	p := i + 1
	closing := p < n && rs[p] == '/'
	if closing {
		p++
	}
	if p >= n || !mdAlpha(rs[p]) {
		return -1
	}
	p = name(p + 1)
	if closing {
		if p = ws(p); p < n && rs[p] == '>' {
			return p + 1
		}
		return -1
	}
	for {
		q := ws(p)
		switch {
		case q < n && rs[q] == '>':
			return q + 1
		case q+1 < n && rs[q] == '/' && rs[q+1] == '>':
			return q + 2
		case q == p || q >= n || !(mdAlpha(rs[q]) || rs[q] == '_' || rs[q] == ':'):
			// An attribute needs space before it and a name.
			return -1
		}
		for p = q + 1; p < n && (mdAlnum(rs[p]) || strings.ContainsRune("_.:-", rs[p])); p++ {
		}
		r := ws(p)
		if r >= n || rs[r] != '=' {
			continue
		}
		if r = ws(r + 1); r >= n {
			return -1
		}
		if c := rs[r]; c == '"' || c == '\'' {
			e := s.quote(c, r+1)
			if e < 0 {
				return -1
			}
			p = e + 1
			continue
		}
		start := r
		for r < n && !strings.ContainsRune(" \t\"'=<>`", rs[r]) {
			r++
		}
		if r == start {
			return -1
		}
		p = r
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
func mdAtomAt(rs []rune, i int, atoms map[string]*Atom) (*atomNode, string, int) {
	if len(atoms) == 0 {
		return nil, "", 0
	}
	n := len(rs)
	has := func(p int, s string) bool {
		for _, c := range s {
			if p >= n || rs[p] != c {
				return false
			}
			p++
		}
		return true
	}
	tag := ""
	switch {
	case has(i, "<span"):
		tag = "span"
	case has(i, "<div"):
		tag = "div"
	default:
		return nil, "", 0
	}
	p := i + 1 + len(tag)
	attrs := map[string]string{}
	for {
		q := p
		for q < n && (rs[q] == ' ' || rs[q] == '\t') {
			q++
		}
		if q < n && rs[q] == '>' {
			p = q + 1
			break
		}
		if q == p || q >= n || rs[q] < 'a' || rs[q] > 'z' {
			return nil, "", 0
		}
		start := q
		for q < n && ('a' <= rs[q] && rs[q] <= 'z' || '0' <= rs[q] && rs[q] <= '9' || rs[q] == '-') {
			q++
		}
		name := string(rs[start:q])
		if !has(q, `="`) {
			return nil, "", 0
		}
		q += 2
		vstart := q
		for q < n && rs[q] != '"' {
			q++
		}
		if q >= n {
			return nil, "", 0
		}
		if _, seen := attrs[name]; !seen {
			attrs[name] = mdAtomUnescape(rs[vstart:q])
		}
		p = q + 1
	}
	tstart := p
	for p < n && rs[p] != '<' {
		p++
	}
	if !has(p, "</"+tag+">") {
		return nil, "", 0
	}
	name, named := attrs["data-rst-atom"]
	a := atoms[name]
	if !named || a == nil {
		return nil, "", 0
	}
	node := &atomNode{name: a.Name, attrs: make(map[string]string, len(a.Attrs)), text: mdAtomUnescape(rs[tstart:p])}
	for _, k := range a.Attrs {
		node.attrs[k] = attrs["data-"+k]
	}
	return node, tag, p + len(tag) + 3
}

// mdAtomRefs are the character references an atom tag's value and text may
// hold in Markdown, and what each stands for.
var mdAtomRefs = []struct{ ref, char string }{
	{"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", `"`}, {"&#13;", "\r"}, {"&#10;", "\n"},
}

func mdAtomUnescape(rs []rune) string {
	s := string(rs)
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '&' {
			found := false
			for _, r := range mdAtomRefs {
				if strings.HasPrefix(s[i:], r.ref) {
					b.WriteString(r.char)
					i += len(r.ref)
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// mdAtomEscaper escapes an atom tag's value and text in Markdown: what would
// end the value or the text, and the line breaks a Markdown line cannot hold.
var mdAtomEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r", "&#13;", "\n", "&#10;")

// mdAtomTag is an atom's tag as the Markdown writer spells it: the HTML
// writer's shape, attributes in name order, escaped by mdAtomEscaper.
func mdAtomTag(a *atomNode, block bool) string {
	tag := "span"
	if block {
		tag = "div"
	}
	var b strings.Builder
	b.WriteString("<" + tag + ` data-rst-atom="` + a.name + `"`)
	for _, k := range sortedAttrs(a) {
		b.WriteString(" data-" + k + `="` + mdAtomEscaper.Replace(a.attrs[k]) + `"`)
	}
	b.WriteString(">" + mdAtomEscaper.Replace(a.text) + "</" + tag + ">")
	return b.String()
}

// linkDest reads `(address)` or `(<address>)` starting at rs[p], returning
// the address with its escapes undone and the index after the `)`.
//
// A bare address may hold balanced parentheses, as CommonMark's does, so
// "javascript:alert(1)" is read as the address it is and refused, rather
// than leaving "(1))" behind as words; nesting is capped at 32 as cmark caps
// it, so a line of open parentheses cannot make every bracket rescan it. An
// empty address is no link, for the same reason as empty link words.
func linkDest(rs []rune, p int) (string, int, bool) {
	if p >= len(rs) || rs[p] != '(' {
		return "", 0, false
	}
	p++
	var b strings.Builder
	if p < len(rs) && rs[p] == '<' {
		for p++; p < len(rs); p++ {
			switch c := rs[p]; {
			case c == '>':
				if p+1 < len(rs) && rs[p+1] == ')' && b.Len() > 0 {
					return b.String(), p + 2, true
				}
				return "", 0, false
			case c == '<':
				return "", 0, false
			case c == '\\' && p+1 < len(rs) && asciiPunct(rs[p+1]):
				p++
				b.WriteRune(rs[p])
			default:
				b.WriteRune(c)
			}
		}
		return "", 0, false
	}
	depth := 0
	for ; p < len(rs); p++ {
		c := rs[p]
		switch {
		case c == '\\' && p+1 < len(rs) && asciiPunct(rs[p+1]):
			p++
			b.WriteRune(rs[p])
			continue
		case c == '(':
			if depth++; depth > 32 {
				return "", 0, false
			}
		case c == ')':
			if depth == 0 {
				return b.String(), p + 1, b.Len() > 0
			}
			depth--
		case c <= ' ' || c == 0x7f:
			return "", 0, false
		}
		b.WriteRune(c)
	}
	return "", 0, false
}

func (p *mdParser) remove(d int) {
	it := &p.items[d]
	if it.prev >= 0 {
		p.items[it.prev].next = it.next
	}
	if it.next >= 0 {
		p.items[it.next].prev = it.prev
	} else {
		p.top = it.prev
	}
}

// processEmphasis is commonmark.js's processEmphasis over the delimiters
// above bottom, with its openers_bottom bound, which is what keeps a line of
// unmatched delimiters linear rather than quadratic. Each match takes two
// characters (bold) when both runs have two, else one (italic).
func (p *mdParser) processEmphasis(bottom int) {
	if p.top == bottom {
		return
	}
	var openersBottom [12]int
	for i := range openersBottom {
		openersBottom[i] = bottom
	}
	closer := p.top
	for closer >= 0 && p.items[closer].prev != bottom {
		closer = p.items[closer].prev
	}
	for closer >= 0 {
		c := &p.items[closer]
		if !c.canClose {
			closer = c.next
			continue
		}
		key := c.orig % 3
		if c.canOpen {
			key += 3
		}
		if c.ch == '*' {
			key += 6
		}
		opener, found := c.prev, false
		for opener >= 0 && opener != bottom && opener != openersBottom[key] {
			o := &p.items[opener]
			odd := (c.canOpen || o.canClose) && c.orig%3 != 0 && (o.orig+c.orig)%3 == 0
			if o.ch == c.ch && o.canOpen && !odd {
				found = true
				break
			}
			opener = o.prev
		}
		if !found {
			old := closer
			closer = c.next
			openersBottom[key] = p.items[old].prev
			if !p.items[old].canOpen {
				p.remove(old)
			}
			continue
		}
		o := &p.items[opener]
		use := 1
		if c.n >= 2 && o.n >= 2 {
			use = 2
		}
		o.n -= use
		c.n -= use
		if use == 2 {
			o.openB++
			c.closeB++
		} else {
			o.openI++
			c.closeI++
		}
		// Delimiters between the two can match nothing now: emphasis
		// does not cross.
		o.next, c.prev = closer, opener
		if o.n == 0 {
			p.remove(opener)
		}
		if c.n == 0 {
			next := c.next
			p.remove(closer)
			closer = next
		}
	}
	for p.top >= 0 && p.top != bottom {
		p.remove(p.top)
	}
}

// runs turns the matched items into runs. A delimiter run closes what it
// closes, leaves its unmatched characters as text, then opens what it opens:
// closing takes characters from its left and opening from its right, so the
// literal ones sit between.
func (p *mdParser) runs() []run {
	var out []run
	bold, italic, href := 0, 0, ""
	emit := func(s string) {
		if s != "" {
			out = append(out, run{text: s, bold: bold > 0, italic: italic > 0, href: href})
		}
	}
	for _, it := range p.items {
		switch it.kind {
		case mdText:
			emit(it.text)
		case mdRaw:
			emit(string(p.rs[it.from:it.to]))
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
	var b strings.Builder
	n := 0
	for i, l := range lines {
		listGoesOn := i > 0 && l.kind == lines[i-1].kind && (l.kind == kBullet || l.kind == kNumber)
		switch {
		case listGoesOn:
			b.WriteString("\n")
		case i > 0:
			b.WriteString("\n\n")
		}
		switch l.kind {
		case kHeading:
			b.WriteString("## ")
		case kSubheading:
			b.WriteString("### ")
		case kBullet:
			b.WriteString("- ")
		case kNumber:
			if !listGoesOn {
				n = 0
			}
			n++
			b.WriteString(strconv.Itoa(n) + ". ")
		case kAtom:
			b.WriteString(mdAtomTag(l.atom, true))
			continue
		}
		out, _ := spellInline(l.runs, true)
		b.WriteString(out)
	}
	return b.String()
}

// mdLines is the lines the writer writes. A newline inside a line's words
// (bare text read as HTML can hold one) would start a new line on the next
// read, so the line is split there now, the rest becoming paragraphs; and
// lines with no words go, since they cannot be spelt. A block atom's line is
// kept as it is, and an inline atom is never split: the tag escapes its own
// line breaks.
func mdLines(doc []line) []line {
	var out []line
	for _, l := range doc {
		if l.kind == kAtom {
			out = append(out, l)
			continue
		}
		cur := line{kind: l.kind}
		for _, r := range l.runs {
			if r.atom != nil {
				cur.runs = append(cur.runs, r)
				continue
			}
			pieces := strings.Split(strings.ReplaceAll(strings.ReplaceAll(r.text, "\r\n", "\n"), "\r", "\n"), "\n")
			for i, piece := range pieces {
				if i > 0 {
					out = append(out, cur)
					cur = line{kind: kParagraph}
				}
				r.text = piece
				cur.runs = append(cur.runs, r)
			}
		}
		out = append(out, cur)
	}
	kept := out[:0]
	for _, l := range out {
		if l.runs = mergeRuns(l.runs); l.kind == kAtom || !blank(l.runs) {
			kept = append(kept, l)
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
	for i := 0; i < len(rs); {
		j := i + 1
		for j < len(rs) && rs[j].href == rs[i].href {
			j++
		}
		if rs[i].href != "" && blank(rs[i:j]) {
			for k := i; k < j; k++ {
				rs[k].href = ""
			}
		}
		i = j
	}
	rs = unmarkEdges(mergeRuns(rs),
		func(r run) bool { return r.bold },
		func(r *run) { r.bold = false },
		func(a, b run) bool { return a.href == b.href })
	rs = unmarkEdges(rs,
		func(r run) bool { return r.italic },
		func(r *run) { r.italic = false },
		func(a, b run) bool { return a.href == b.href && a.bold == b.bold })
	return mergeRuns(rs)
}

// unmarkEdges clears a mark from the spaces at each end of every stretch of
// runs that carries it (a stretch being runs that have it and are alike).
func unmarkEdges(rs []run, has func(run) bool, clear func(*run), alike func(a, b run) bool) []run {
	out := make([]run, 0, len(rs)+2)
	for i := 0; i < len(rs); {
		if !has(rs[i]) {
			out = append(out, rs[i])
			i++
			continue
		}
		j := i + 1
		for j < len(rs) && has(rs[j]) && alike(rs[i], rs[j]) {
			j++
		}
		g := append([]run(nil), rs[i:j]...)
		var head, tail []run
		for len(g) > 0 {
			t := g[0].text
			k := len(t) - len(strings.TrimLeft(t, htmlSpace))
			if k == 0 {
				break
			}
			sp := g[0]
			sp.text = t[:k]
			clear(&sp)
			head = append(head, sp)
			if k < len(t) {
				g[0].text = t[k:]
				break
			}
			g = g[1:]
		}
		for len(g) > 0 {
			t := g[len(g)-1].text
			k := len(strings.TrimRight(t, htmlSpace))
			if k == len(t) {
				break
			}
			sp := g[len(g)-1]
			sp.text = t[k:]
			clear(&sp)
			tail = append([]run{sp}, tail...)
			if k > 0 {
				g[len(g)-1].text = t[:k]
				break
			}
			g = g[:len(g)-1]
		}
		out = append(out, head...)
		out = append(out, g...)
		out = append(out, tail...)
		i = j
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
		r := want
		switch step {
		case 5:
			r = withoutMarks(want, false, true)
		case 6:
			r = withoutMarks(want, true, true)
		}
		out := spellRuns(r, step == 2 || step == 4, step == 3 || step == 4, lineStart)
		if step == 6 || runsEqual(parseInline(out, atoms), r) {
			return out, r
		}
	}
}

// runAtoms declares the inline atoms runs hold, with the attributes each
// carries (an atomNode has every attribute its declaration names), so a
// spelling of the runs can be read back as the field would read it.
func runAtoms(runs []run) map[string]*Atom {
	var atoms map[string]*Atom
	for _, r := range runs {
		if r.atom == nil {
			continue
		}
		if atoms == nil {
			atoms = map[string]*Atom{}
		}
		if atoms[r.atom.name] == nil {
			a := &Atom{Name: r.atom.name}
			for k := range r.atom.attrs {
				a.Attrs = append(a.Attrs, k)
			}
			atoms[a.Name] = a
		}
	}
	return atoms
}

func withoutMarks(runs []run, bold, italic bool) []run {
	out := make([]run, len(runs))
	for i, r := range runs {
		r.bold = r.bold && !bold
		r.italic = r.italic && !italic
		out[i] = r
	}
	return mergeRuns(out)
}

func runsEqual(a, b []run) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].text != b[i].text || a[i].bold != b[i].bold || a[i].italic != b[i].italic || a[i].href != b[i].href ||
			!sameAtom(a[i].atom, b[i].atom) {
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
	add := func(s string) { pieces = append(pieces, s) }
	for len(runs) > 0 {
		n := 1
		for n < len(runs) && runs[n].href == runs[0].href {
			n++
		}
		group, href := runs[:n], runs[0].href
		runs = runs[n:]
		if href != "" {
			// "!" then "[" would read back as an image, which is
			// literal text, and the link would be lost.
			if k := len(pieces) - 1; k >= 0 && strings.HasSuffix(pieces[k], "!") {
				pieces[k] = pieces[k][:len(pieces[k])-1] + `\!`
			}
			add("[")
		}
		for len(group) > 0 {
			m := 1
			for !split && m < len(group) && group[m].bold == group[0].bold {
				m++
			}
			bold := group[0].bold
			if bold {
				add("**")
			}
			for _, r := range group[:m] {
				t := mdTextEscaper.Replace(r.text)
				if r.atom != nil {
					t = mdAtomTag(r.atom, false)
				}
				if r.italic {
					italics = append(italics, [2]int{len(pieces), len(pieces) + 2})
					add("*")
					add(t)
					add("*")
					continue
				}
				if lineStart && len(pieces) == 0 && r.atom == nil {
					t = escapeLineStart(t)
				}
				add(t)
			}
			if bold {
				add("**")
			}
			group = group[m:]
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
	for i := len(pieces) - 1; i >= 0; i-- {
		if rs := []rune(pieces[i]); len(rs) > 0 {
			return rs[len(rs)-1]
		}
	}
	return ' '
}

func firstRune(pieces []string) rune {
	for _, p := range pieces {
		for _, c := range p {
			return c
		}
	}
	return ' '
}

// escapeLineStart escapes, in text that starts a line, what the reader
// would take for a line marker: `#`, `-` and `+`, and the `.` or `)` after a
// run of digits. `*` is escaped everywhere already. It is done whether or not
// a space follows, which costs a backslash and saves a rule.
func escapeLineStart(t string) string {
	if t != "" && strings.IndexByte("#-+", t[0]) >= 0 {
		return `\` + t
	}
	d := 0
	for d < len(t) && '0' <= t[d] && t[d] <= '9' {
		d++
	}
	if d > 0 && d < len(t) && (t[d] == '.' || t[d] == ')') {
		return t[:d] + `\` + t[d:]
	}
	return t
}

// mdDest is a link address as written: in angle brackets when it holds a
// space or a parenthesis, which the bare form cannot.
func mdDest(href string) string {
	if strings.ContainsAny(href, " ()") {
		return "<" + mdDestEscaper.Replace(href) + ">"
	}
	return mdDestEscaper.Replace(href)
}
