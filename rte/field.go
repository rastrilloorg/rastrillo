package rte

import (
	"html/template"
	"strings"
)

// Format is how a field's value is stored. Both formats hold the same
// document; Render always writes HTML.
type Format uint8

const (
	HTML Format = iota
	Markdown
)

// Feature is one thing a field can refuse. The bits name what a field turns
// OFF, so the zero Field is the full editor and adding a feature later does not
// quietly take it away from fields declared before it existed.
type Feature uint16

const (
	Heading Feature = 1 << iota
	Subheading
	Bullets
	Numbers
	Bold
	Italic
	Link
)

// features is every Feature with the name the page and the fixtures use for
// it, in toolbar order. The browser side reads these names, so they are part
// of the markup contract and not free to change.
var features = []struct {
	name string
	bit  Feature
}{
	{"heading", Heading},
	{"subheading", Subheading},
	{"bullets", Bullets},
	{"numbers", Numbers},
	{"bold", Bold},
	{"italic", Italic},
	{"link", Link},
}

// lineFeatures are the features that change a line's kind. A single-line
// field has no lines to change, so it refuses them all.
const lineFeatures = Heading | Subheading | Bullets | Numbers

// Atom is an app's own piece of content inside a document. Task 8 gives it
// its fields; it is declared now so Field's shape does not change under the
// code written against it in between.
type Atom struct{}

// Field is what one field allows and how it is stored. The zero value is the
// full editor storing HTML.
type Field struct {
	Format Format
	Off    Feature // features this field refuses
	Single bool    // one line of inline content (titles)
	Atoms  []Atom
}

// Normalize rewrites a submitted value into the field's stored form. Run it
// on every write: the editor keeps the screen honest, but a scriptless or
// hostile POST never went through it, and only this makes the two alike.
func (f Field) Normalize(stored string) string {
	return f.write(f.read(stored))
}

// Render is the stored value as HTML for a page. It rebuilds the markup from
// the document every time and never returns the stored bytes, so a value that
// reached storage some other way (an old row, a direct database write) still
// cannot put its own markup on the page.
func (f Field) Render(stored string) template.HTML {
	doc := f.read(stored)
	if f.Single {
		return template.HTML(writeRunsHTML(lineRuns(doc)))
	}
	return template.HTML(writeHTML(doc))
}

// Text is the value as plain text, for previews and search: one line per
// line, no markup.
func (f Field) Text(stored string) string {
	doc := f.read(stored)
	lines := make([]string, len(doc))
	for i, l := range doc {
		var b strings.Builder
		for _, r := range l.runs {
			b.WriteString(r.text)
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}

// FormatName is the format's name as the page's script reads it.
func (f Field) FormatName() string {
	if f.Format == Markdown {
		return "markdown"
	}
	return "html"
}

// Allows reports whether the field offers the named feature. An unknown name
// is refused, so a misspelt toolbar button stays hidden rather than offering
// something the server then lowers away.
func (f Field) Allows(name string) bool {
	for _, ft := range features {
		if ft.name != name {
			continue
		}
		if f.Single && ft.bit&lineFeatures != 0 {
			return false
		}
		return f.Off&ft.bit == 0
	}
	return false
}

// OffNames is the features this field does not offer, as the names Allows
// takes, space-separated in toolbar order ("" for the full editor). The page
// hands it to the script so the editor refuses exactly what the server will
// lower away; it asks Allows rather than reading Off so a single-line field's
// refused line features are listed too.
func (f Field) OffNames() string {
	var off []string
	for _, ft := range features {
		if !f.Allows(ft.name) {
			off = append(off, ft.name)
		}
	}
	return strings.Join(off, " ")
}

// read parses a stored value into the field's document, already lowered to
// what the field allows.
func (f Field) read(stored string) []line {
	if f.Format == Markdown {
		return lower(parseMarkdown(stored, f), f)
	}
	return lower(parseHTML(stored, f), f)
}

// write is the stored form of a lowered document.
func (f Field) write(doc []line) string {
	if f.Format == Markdown {
		if f.Single {
			// A single-line field reads no line markers, so its words
			// need no escaping as one.
			out, _ := spellInline(lineRuns(doc), false)
			return out
		}
		return writeMarkdown(doc)
	}
	if f.Single {
		return writeRunsHTML(lineRuns(doc))
	}
	return writeHTML(doc)
}

// lineRuns is the runs of a single-line field's one line. lower leaves at
// most one line for such a field.
func lineRuns(doc []line) []run {
	if len(doc) == 0 {
		return nil
	}
	return doc[0].runs
}
