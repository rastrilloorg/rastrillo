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
	var doc []line
	items := 0 // items so far in the numbered list the last line is in
	for _, raw := range strings.Split(s, "\n") {
		if strings.Trim(raw, htmlSpace) == "" {
			continue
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
		doc = append(doc, line{kind: kind, runs: parseInline(content)})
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
	mdBracket          // a [ that is not (yet) a link; literal if it never becomes one
	mdLinkStart        // a [ that became a link
	mdLinkEnd          // the ](address) that closed it
)

type mdItem struct {
	kind int
	text string // mdText

	// mdDelim. n is what is left unmatched (literal), orig the run's length
	// as written, which CommonMark's "rule of 3" reads.
	ch                rune
	n, orig           int
	canOpen, canClose bool
	prev, next        int    // the delimiter list, by item index; -1 for none
	openB, openI      int    // emphasis this run opens, after its literal part
	closeB, closeI    int    // and closes, before it
	href              string // mdLinkStart: "" when linkOK refused it
}

type mdBracketRef struct {
	item, pos int // the [ item, and its position in the line
	bottom    int // the top delimiter when it was seen
}

type mdParser struct {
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
// It is the real algorithm and not a simpler pairing because a person's
// unmatched asterisks have to come out literal ("2 * 3 * 4", "**a"), and
// the writer's own adjacent marks need its rules to read back: without the
// rule of 3, the `*` that opens italic in **a*b*c** would close against the
// `**` instead.
func parseInline(s string) []run {
	rs := []rune(s)
	p := &mdParser{top: -1}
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
		case c == '[':
			flush()
			p.items = append(p.items, mdItem{kind: mdBracket})
			brackets = append(brackets, mdBracketRef{item: len(p.items) - 1, pos: i, bottom: p.top})
			i++
		case c == ']' && len(brackets) > 0:
			b := brackets[len(brackets)-1]
			active := len(brackets) > dead
			brackets = brackets[:len(brackets)-1]
			dead = min(dead, len(brackets))
			href, end, ok := linkDest(rs, i+1)
			// A link needs words: "[](address)" read as one would show
			// nothing, and the address a person typed would vanish.
			if !active || !ok || strings.Trim(string(rs[b.pos+1:i]), htmlSpace) == "" {
				text.WriteRune(']')
				i++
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
		case mdDelim:
			bold -= it.closeB
			italic -= it.closeI
			emit(strings.Repeat(string(it.ch), it.n))
			bold += it.openB
			italic += it.openI
		case mdBracket:
			emit("[")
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
// bare; a blank line between blocks and none between the items of one list.
// Empty lines are not written: Markdown has no spelling for one.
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
		}
		out, _ := spellInline(l.runs, true)
		b.WriteString(out)
	}
	return b.String()
}

// mdLines is the lines the writer writes. A newline inside a line's words
// (bare text read as HTML can hold one) would start a new line on the next
// read, so the line is split there now, the rest becoming paragraphs; and
// lines with no words go, since they cannot be spelt. Atom lines are Task 8's.
func mdLines(doc []line) []line {
	var out []line
	for _, l := range doc {
		if l.kind == kAtom {
			continue
		}
		cur := line{kind: l.kind}
		for _, r := range l.runs {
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
		if l.runs = mergeRuns(l.runs); !blank(l.runs) {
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
//  3. the line without italic;
//  4. the line without bold or italic, which cannot misread: every
//     literal `*` and `_` is escaped, so only links remain, and a link
//     always has words.
//
// Only marks are ever given up, never words, and only on the rare line
// that needs it (TestMarkdownWriterRoundTrip counts them).
func spellInline(runs []run, lineStart bool) (string, []run) {
	want := mdShape(runs)
	for step := 1; ; step++ {
		r := want
		switch step {
		case 3:
			r = withoutMarks(want, false, true)
		case 4:
			r = withoutMarks(want, true, true)
		}
		out := spellRuns(r, step == 2, lineStart)
		if step == 4 || runsEqual(parseInline(out), r) {
			return out, r
		}
	}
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
		if a[i].text != b[i].text || a[i].bold != b[i].bold || a[i].italic != b[i].italic || a[i].href != b[i].href {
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
// outside italic. underscore spells italic as `_` where it may (spellInline).
// lineStart escapes what would read as a line marker at the start.
func spellRuns(runs []run, underscore, lineStart bool) string {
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
			add("[")
		}
		for len(group) > 0 {
			m := 1
			for m < len(group) && group[m].bold == group[0].bold {
				m++
			}
			bold := group[0].bold
			if bold {
				add("**")
			}
			for _, r := range group[:m] {
				t := mdTextEscaper.Replace(r.text)
				if r.italic {
					italics = append(italics, [2]int{len(pieces), len(pieces) + 2})
					add("*")
					add(t)
					add("*")
					continue
				}
				if lineStart && len(pieces) == 0 {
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
