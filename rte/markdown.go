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
func parseMarkdown(source string, field Field) ([]line, error) {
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
		if !field.Single && len(atoms) > 0 {
			if node := mdBlockAtom(raw, atoms); node != nil {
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
		runs := parseInline(content, atoms)
		if field.Pictures != nil && inlinePicture(runs) {
			return nil, ErrPicture
		}
		doc = append(doc, line{kind: kind, runs: runs})
	}
	return doc, nil
}

// Inline parsing would flatten a block atom. Only its whole tag on a
// line of its own can represent a stored block.
func mdBlockAtom(raw string, atoms map[string]*Atom) *atomNode {
	rs := []rune(strings.Trim(raw, htmlSpace))
	node, tag, end := mdAtomAt(rs, 0, atoms)
	if node != nil && end == len(rs) && tag == "div" && atoms[node.name].Block {
		return node
	}
	return nil
}

func inlinePicture(runs []run) bool {
	for _, part := range runs {
		if part.atom != nil && part.atom.name == pictureAtom.Name {
			return true
		}
	}
	return false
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
	for digitsUsed < len(raw) && digitsUsed < 10 &&
		'0' <= raw[digitsUsed] && raw[digitsUsed] <= '9' {
		digitsUsed++
	}
	if digitsUsed >= 1 && digitsUsed <= 9 && digitsUsed+1 < len(raw) &&
		(raw[digitsUsed] == '.' || raw[digitsUsed] == ')') &&
		raw[digitsUsed+1] == ' ' {
		if digits := raw[:digitsUsed]; digits == "1" ||
			items > 0 && digits == strconv.Itoa(items+1) {
			return kNumber, raw[digitsUsed+2:]
		}
	}
	return kParagraph, raw
}

// mdSpace is what emphasis must not sit against: HTML's whitespace, the
// set the model already calls blank. A no-break space is a character a
// person typed, and the JS twin must agree on every one.
func mdSpace(char rune) bool {
	return char < 0x80 && strings.ContainsRune(htmlSpace, char)
}

// mdWord is what `_` may not touch on its outer side ("snake_case" is
// text). Every non-ASCII character counts as a word character: Unicode's
// letter tables differ between Go's and the browser's versions, and erring
// this way leaves an underscore as literal text, never as a lost word.
func mdWord(char rune) bool {
	return char >= 0x80 || 'a' <= char && char <= 'z' ||
		'A' <= char && char <= 'Z' ||
		'0' <= char && char <= '9'
}

// asciiPunct is what a backslash escapes: CommonMark's set.
func asciiPunct(char rune) bool {
	return char < 0x80 &&
		strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", char)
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
		listGoesOn := index > 0 && block.kind == lines[index-1].kind &&
			(block.kind == kBullet || block.kind == kNumber)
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
			pieces := strings.Split(
				strings.ReplaceAll(
					strings.ReplaceAll(part.text, "\r\n", "\n"),
					"\r",
					"\n",
				),
				"\n",
			)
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
		if block.runs = mergeRuns(block.runs); block.kind == kAtom ||
			!blank(block.runs) {
			kept = append(kept, block)
		}
	}
	return kept
}
