package rte

import (
	"maps"
	"strings"
)

// The document model is the one rte-schema.js enforces: a flat list of lines,
// each one kind, no nesting. Lists are not a node here. Consecutive items of
// one list kind are grouped only when written, so "an item inside an item"
// is something the model cannot say rather than something every codec must
// refuse.
type lineKind uint8

const (
	kParagraph lineKind = iota
	kHeading
	kSubheading
	kBullet
	kNumber
	kAtom // a block atom owning the line; line.atom says which
)

// run is words carrying one set of marks. Marks are flags, not nesting:
// the writer decides the nesting (link outside bold outside italic), so two
// spellings of the same marks cannot come back as two different documents.
type run struct {
	text         string
	bold, italic bool
	href         string // "" for no link; otherwise an address linkOK passed
	// atom, when set, makes the run an inline atom instead of words: text
	// is then "", and the marks are the ones it wears.
	atom *atomNode
}

type line struct {
	kind lineKind
	runs []run
	atom *atomNode // the block atom of a kAtom line
}

// atomNode is an app atom as stored: a declared name, a value for every
// attribute its declaration names ("" for one the stored tag did not have),
// and its words.
type atomNode struct {
	name  string
	attrs map[string]string
	text  string
}

// sameAtom reports two atoms that store the same bytes.
func sameAtom(left, right *atomNode) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.name == right.name && left.text == right.text && maps.Equal(left.attrs, right.attrs)
}

// htmlSpace is HTML's whitespace, the set its parser and renderer collapse
// and drop. It is narrower than unicode.IsSpace on purpose: a no-break space
// is a character a person typed, and the JS codec must agree byte for byte.
const htmlSpace = " \t\n\f\r"

// blank reports a line with no words: nothing but HTML whitespace.
func blank(runs []run) bool {
	for _, part := range runs {
		if part.atom != nil || strings.Trim(part.text, htmlSpace) != "" {
			return false
		}
	}
	return true
}

// mergeRuns drops empty runs and joins neighbours with equal marks. Without
// it `<strong>a</strong><strong>b</strong>` and `<strong>ab</strong>` would
// be two documents, and a save would change bytes the person never touched.
//
// Empty runs go first so that two equal runs either side of one still merge.
// Each group's text is joined once, not appended to run by run: appending
// copies the growing string every time, and a POST of one long line of tiny
// tags would cost the server seconds per request.
func mergeRuns(runs []run) []run {
	kept := make([]run, 0, len(runs))
	for _, part := range runs {
		if part.atom != nil || part.text != "" {
			kept = append(kept, part)
		}
	}
	out := kept[:0]
	for index := 0; index < len(kept); {
		part := kept[index]
		end := index + 1
		for part.atom == nil && end < len(kept) && kept[end].atom == nil &&
			kept[end].bold == part.bold && kept[end].italic == part.italic && kept[end].href == part.href {
			end++
		}
		if end-index > 1 {
			var builder strings.Builder
			for _, piece := range kept[index:end] {
				builder.WriteString(piece.text)
			}
			part.text = builder.String()
		}
		out = append(out, part)
		index = end
	}
	return out
}

// lower brings a document down to what f allows. Nothing a person wrote is
// dropped on the way: a refused line kind becomes a paragraph and a refused
// mark leaves its words, so turning a feature off never loses text that was
// saved while it was on.
func lower(doc []line, field Field) []line {
	out := make([]line, 0, len(doc))
	for _, block := range doc {
		switch {
		case block.kind == kHeading && field.Off&Heading != 0,
			block.kind == kSubheading && field.Off&Subheading != 0,
			block.kind == kBullet && field.Off&Bullets != 0,
			block.kind == kNumber && field.Off&Numbers != 0:
			block.kind = kParagraph
		}
		runs := make([]run, len(block.runs))
		for index, part := range block.runs {
			if field.Off&Bold != 0 {
				part.bold = false
			}
			if field.Off&Italic != 0 {
				part.italic = false
			}
			if field.Off&Link != 0 {
				part.href = ""
			}
			runs[index] = part
		}
		block.runs = mergeRuns(runs)
		out = append(out, block)
	}
	if field.Single {
		return []line{joinLines(out)}
	}
	return out
}

var lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")

// joinLines folds a document into one line for a single-line field: lines
// join with a space, and line breaks inside the words become spaces too.
//
// The ends are trimmed because a single-line value is stored as bare text,
// and the HTML parser drops whitespace at the very start of a document; a
// leading space kept here would vanish on the next read, and a save with no
// edits would change the value.
func joinLines(doc []line) line {
	var runs []run
	for _, block := range doc {
		if block.kind == kAtom {
			// A block atom has no place in one line, and turning a
			// feature off never loses words: it becomes its words.
			block.runs = nil
			if block.atom.text != "" {
				block.runs = []run{{text: block.atom.text}}
			}
		}
		if len(block.runs) == 0 {
			continue
		}
		if len(runs) > 0 {
			runs = append(runs, run{text: " "})
		}
		for _, part := range block.runs {
			part.text = lineBreaks.Replace(part.text)
			runs = append(runs, part)
		}
	}
	for len(runs) > 0 && runs[0].atom == nil {
		runs[0].text = strings.TrimLeft(runs[0].text, htmlSpace)
		if runs[0].text != "" {
			break
		}
		runs = runs[1:]
	}
	for count := len(runs); count > 0 && runs[count-1].atom == nil; count = len(runs) {
		runs[count-1].text = strings.TrimRight(runs[count-1].text, htmlSpace)
		if runs[count-1].text != "" {
			break
		}
		runs = runs[:count-1]
	}
	return line{kind: kParagraph, runs: mergeRuns(runs)}
}
