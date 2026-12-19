package rte

import "strings"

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
		key := closing.emphasisClass()
		opener := parser.findOpener(closing, bottom, openersBottom[key])
		if opener < 0 {
			old := closer
			closer = closing.next
			openersBottom[key] = closing.prev
			if !closing.canOpen {
				parser.remove(old)
			}
			continue
		}
		closer = parser.matchEmphasis(opener, closer)
	}
	for parser.top >= 0 && parser.top != bottom {
		parser.remove(parser.top)
	}
}

func (item *mdItem) emphasisClass() int {
	key := item.orig % 3
	if item.canOpen {
		key += 3
	}
	if item.ch == '*' {
		key += 6
	}
	return key
}

func (parser *mdParser) findOpener(closing *mdItem, bottom, stop int) int {
	opener := closing.prev
	for opener >= 0 && opener != bottom && opener != stop {
		opening := &parser.items[opener]
		odd := (closing.canOpen || opening.canClose) &&
			closing.orig%3 != 0 && (opening.orig+closing.orig)%3 == 0
		if opening.ch == closing.ch && opening.canOpen && !odd {
			return opener
		}
		opener = opening.prev
	}
	return -1
}

func (parser *mdParser) matchEmphasis(opener, closer int) int {
	opening, closing := &parser.items[opener], &parser.items[closer]
	use := 1
	if closing.n >= 2 && opening.n >= 2 {
		use = 2
		opening.openB++
		closing.closeB++
	} else {
		opening.openI++
		closing.closeI++
	}
	opening.n -= use
	closing.n -= use
	// Emphasis cannot cross, so nothing left between these can match.
	opening.next, closing.prev = closer, opener
	if opening.n == 0 {
		parser.remove(opener)
	}
	if closing.n == 0 {
		next := closing.next
		parser.remove(closer)
		return next
	}
	return closer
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
			out = append(
				out,
				run{text: text, bold: bold > 0, italic: italic > 0, href: href},
			)
		}
	}
	for _, it := range parser.items {
		switch it.kind {
		case mdText:
			emit(it.text)
		case mdRaw:
			emit(string(parser.rs[it.from:it.to]))
		case mdAtom:
			out = append(out, run{
				atom: it.atom, bold: bold > 0, italic: italic > 0, href: href,
			})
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
