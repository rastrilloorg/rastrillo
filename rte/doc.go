package rte

import "strings"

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
	kAtom // a block atom owning the line (Task 8)
)

// run is words carrying one set of marks. Marks are flags, not nesting:
// the writer decides the nesting (link outside bold outside italic), so two
// spellings of the same marks cannot come back as two different documents.
type run struct {
	text         string
	bold, italic bool
	href         string // "" for no link; otherwise an address linkOK passed
	atom         *atomNode
}

type line struct {
	kind lineKind
	runs []run
	//lint:ignore U1000 the atom codec (Task 8) fills it; declared now so the model the Markdown codec is built on does not change shape under it
	atom *atomNode
}

// atomNode is an app atom as stored. The atom codec (Task 8) reads and writes
// it; until then nothing does, and each directive below goes when it lands.
type atomNode struct {
	//lint:ignore U1000 read and written by the atom codec (Task 8)
	name string
	//lint:ignore U1000 read and written by the atom codec (Task 8)
	attrs map[string]string
	//lint:ignore U1000 read and written by the atom codec (Task 8)
	text string
}

// htmlSpace is HTML's whitespace, the set its parser and renderer collapse
// and drop. It is narrower than unicode.IsSpace on purpose: a no-break space
// is a character a person typed, and the JS codec must agree byte for byte.
const htmlSpace = " \t\n\f\r"

// blank reports a line with no words: nothing but HTML whitespace.
func blank(runs []run) bool {
	for _, r := range runs {
		if r.atom != nil || strings.Trim(r.text, htmlSpace) != "" {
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
	for _, r := range runs {
		if r.atom != nil || r.text != "" {
			kept = append(kept, r)
		}
	}
	out := kept[:0]
	for i := 0; i < len(kept); {
		r := kept[i]
		j := i + 1
		for r.atom == nil && j < len(kept) && kept[j].atom == nil &&
			kept[j].bold == r.bold && kept[j].italic == r.italic && kept[j].href == r.href {
			j++
		}
		if j-i > 1 {
			var b strings.Builder
			for _, k := range kept[i:j] {
				b.WriteString(k.text)
			}
			r.text = b.String()
		}
		out = append(out, r)
		i = j
	}
	return out
}

// lower brings a document down to what f allows. Nothing a person wrote is
// dropped on the way: a refused line kind becomes a paragraph and a refused
// mark leaves its words, so turning a feature off never loses text that was
// saved while it was on.
func lower(doc []line, f Field) []line {
	out := make([]line, 0, len(doc))
	for _, l := range doc {
		switch {
		case l.kind == kHeading && f.Off&Heading != 0,
			l.kind == kSubheading && f.Off&Subheading != 0,
			l.kind == kBullet && f.Off&Bullets != 0,
			l.kind == kNumber && f.Off&Numbers != 0:
			l.kind = kParagraph
		}
		runs := make([]run, len(l.runs))
		for i, r := range l.runs {
			if f.Off&Bold != 0 {
				r.bold = false
			}
			if f.Off&Italic != 0 {
				r.italic = false
			}
			if f.Off&Link != 0 {
				r.href = ""
			}
			runs[i] = r
		}
		l.runs = mergeRuns(runs)
		out = append(out, l)
	}
	if f.Single {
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
	for _, l := range doc {
		if l.kind == kAtom || len(l.runs) == 0 {
			continue
		}
		if len(runs) > 0 {
			runs = append(runs, run{text: " "})
		}
		for _, r := range l.runs {
			r.text = lineBreaks.Replace(r.text)
			runs = append(runs, r)
		}
	}
	for len(runs) > 0 && runs[0].atom == nil {
		runs[0].text = strings.TrimLeft(runs[0].text, htmlSpace)
		if runs[0].text != "" {
			break
		}
		runs = runs[1:]
	}
	for n := len(runs); n > 0 && runs[n-1].atom == nil; n = len(runs) {
		runs[n-1].text = strings.TrimRight(runs[n-1].text, htmlSpace)
		if runs[n-1].text != "" {
			break
		}
		runs = runs[:n-1]
	}
	return line{kind: kParagraph, runs: mergeRuns(runs)}
}
