package rte

import (
	"html/template"
	"maps"
	"net/http"
	"strings"
	"unicode"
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

// Field is what one field allows and how it is stored. The zero value is the
// full editor storing HTML.
type Field struct {
	Format   Format
	Off      Feature // features this field refuses
	Single   bool    // one line of inline content (titles)
	Atoms    []Atom
	Pictures *Pictures // nil keeps the field text-only unless it has app atoms
}

// Normalize rewrites a submitted value into the field's stored form. Run it
// on every write: the editor keeps the screen honest, but a scriptless or
// hostile POST never went through it, and only this makes the two alike.
//
// A document with no words and no atoms (empty lines, an empty heading or
// list item, a mark around nothing, lines of Unicode spaces or format
// characters such as direction marks) is stored as "". Otherwise
// "<p></p>\n<p></p>" would pass Required as a body. A
// document with any words or any atom is written exactly as before, empty
// lines and all.
func (field Field) Normalize(stored string) string {
	value, _ := field.Parse(stored)
	return value.Stored
}

// codec is the round trip the two languages share: read, lower, write, with
// every character kept, a no-break space included. The fixtures and the
// JS/Go parity tests hold the JS codec to it byte for byte. Normalize is it
// plus one storage rule the JS side has no need of, since the server is what
// stores: a document that shows nothing is stored as "".
func (field Field) codec(text string) string {
	return field.write(field.read(text))
}

// wordless reports a document with nothing on any line to read: no atom,
// and no run holding a character that shows. It is a question about the
// whole document, asked only to decide whether to store "", so it is not
// blank: blank's htmlSpace is the reader's set, deliberately narrow because
// a no-break space a person typed is a character the codecs keep and the JS
// codec must agree on byte for byte. Here a line of no-break spaces is still
// nothing a reader can see, and a Required body made of them must fail.
func wordless(doc []line) bool {
	for _, block := range doc {
		if block.kind == kAtom {
			return false
		}
		for _, part := range block.runs {
			if part.atom != nil || strings.IndexFunc(part.text, shows) >= 0 {
				return false
			}
		}
	}
	return true
}

// shows reports a character that puts something on the screen. Two Unicode
// classes do not: White_Space (unicode.IsSpace: the no-break, figure, narrow
// and ideographic spaces among them) and Cf, the format characters (direction
// marks, zero-width space, (non-)joiner and word joiner, a stray byte-order
// mark, the soft hyphen, the Mongolian vowel separator). It is decided by
// class rather than by a list, because a list of invisible characters always
// misses the next one: the first list here left out the direction marks, and
// a body of one U+200E passed Required.
//
// A known limit: a few letters render blank, the Hangul fillers (U+3164,
// U+115F, U+1160) among them. They are letters (Lo), not format characters,
// so they still count as words here.
func shows(char rune) bool {
	return !unicode.IsSpace(char) && !unicode.Is(unicode.Cf, char)
}

// EditorMark is the suffix of the hidden input rte-field.js adds beside a
// field it has mounted: a field named Body posts Body.rte=1 as well when the
// editor wrote it. A dot cannot appear in a manifest field name, so the input
// never collides with a field (money inputs use the same spelling for
// Price.locale). rte-field.js spells it too; TestEditorMarkMatchesTheScript
// keeps the two in step.
const EditorMark = ".rte"

// NormalizeFor is Normalize for the value r posts as field name, read the way
// it was written. It is what a form handler passes as form.Field.Normalize:
//
//	form.Field{Name: "Body", Kind: form.Textarea,
//		Normalize: body.NormalizeFor(request, "Body")}
//
// In an HTML field, a value the mounted editor wrote arrives with the
// EditorMark input beside it and is HTML. One without it was typed into the
// bare textarea, with script off or before the editor loaded, and is plain
// text: a person typing "x<y" or "use <b> for bold" there means those
// characters, and read as HTML they would lose words. So unmarked text is
// escaped first, and the HTML reader's bare-text rule makes each line a
// paragraph with every character kept. rte-field draws an HTML field's
// textarea with the value's Text for the same reason, so a scriptless edit
// saves the words it showed (its formatting is not kept: plain text has none).
//
// The mark only chooses how to read the value. Both readings end in
// Normalize, so a forged mark gets nothing a hand-made HTML POST would not:
// markup outside the field's set is dropped either way.
//
// A Markdown field needs no mark: its textarea holds the Markdown itself, and
// the reader keeps unsupported syntax as the characters typed. A value that
// arrives some other way (a JSON API, an import) has no form to carry the
// mark; call Normalize, which reads an HTML field's value as HTML.
func (field Field) NormalizeFor(
	request *http.Request,
	name string,
) func(string) string {
	return func(raw string) string {
		value, _ := field.submission(request, name, raw)
		return value.Stored
	}
}

// typedEscaper makes typed text read back as the same characters through the
// HTML reader. Unlike the writer's textEscaper it leaves a carriage return
// alone: a textarea posts its line ends as CRLF, and the reader must see them
// as line ends, not as characters.
var typedEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Render is the stored value as HTML for a page. It rebuilds the markup from
// the document every time and never returns the stored bytes, so a value that
// reached storage some other way (an old row, a direct database write) still
// cannot put its own markup on the page. Atoms are drawn by their Render (the
// one markup this does not write itself; Atom has the trust rule), or as
// stored when they have none.
func (field Field) Render(stored string) template.HTML {
	markup, _ := field.RenderChecked(stored)
	return markup
}

// RenderChecked revalidates the whole value before handing the app any
// pictures. Use it when an unavailable picture must stop the operation.
func (field Field) RenderChecked(stored string) (template.HTML, error) {
	doc := field.read(stored)
	pictures, err := field.resolve(doc)
	if err != nil {
		return "", err
	}
	atoms := field.atoms()
	// The attrs map is the renderer's own copy, so an app that changes it
	// changes nothing stored.
	draw := func(atom *atomNode, block bool) string {
		if field.Pictures != nil && block && atom.name == pictureAtom.Name {
			picture := pictures[0]
			pictures = pictures[1:]
			return string(field.Pictures.Render(picture))
		}
		decl := atoms[atom.name]
		if decl == nil || decl.Render == nil {
			return storedAtomHTML(atom, block)
		}
		return string(decl.Render(maps.Clone(atom.attrs), atom.text))
	}
	// What Normalize would store as "" draws as nothing too, so an HTML
	// field's Render stays the same bytes as its Normalize.
	if wordless(doc) {
		return "", nil
	}
	if field.Single {
		return template.HTML(writeRunsHTML(lineRuns(doc), draw)), nil
	}
	return template.HTML(writeHTML(doc, draw)), nil
}

// Text is the value as plain text, for previews and search: one line per
// line, no markup. An atom reads as its Text says, or as its words.
func (field Field) Text(stored string) string {
	doc := field.read(stored)
	if _, err := field.resolve(doc); err != nil {
		return ""
	}
	atoms := field.atoms()
	say := func(atom *atomNode) string {
		if decl := atoms[atom.name]; decl != nil && decl.Text != nil {
			return decl.Text(maps.Clone(atom.attrs), atom.text)
		}
		return atom.text
	}
	lines := make([]string, len(doc))
	for index, block := range doc {
		if block.kind == kAtom {
			lines[index] = say(block.atom)
			continue
		}
		var builder strings.Builder
		for _, part := range block.runs {
			if part.atom != nil {
				builder.WriteString(say(part.atom))
			} else {
				builder.WriteString(part.text)
			}
		}
		lines[index] = builder.String()
	}
	return strings.Join(lines, "\n")
}

// FormatName is the format's name as the page's script reads it.
func (field Field) FormatName() string {
	if field.Format == Markdown {
		return "markdown"
	}
	return "html"
}

// Allows reports whether the field offers the named feature. An unknown name
// is refused, so a misspelt toolbar button stays hidden rather than offering
// something the server then lowers away.
func (field Field) Allows(name string) bool {
	for _, ft := range features {
		if ft.name != name {
			continue
		}
		if field.Single && ft.bit&lineFeatures != 0 {
			return false
		}
		return field.Off&ft.bit == 0
	}
	return false
}

// OffNames is the features this field does not offer, as the names Allows
// takes, space-separated in toolbar order ("" for the full editor). The page
// hands it to the script so the editor refuses exactly what the server will
// lower away; it asks Allows rather than reading Off so a single-line field's
// refused line features are listed too.
func (field Field) OffNames() string {
	var off []string
	for _, ft := range features {
		if !field.Allows(ft.name) {
			off = append(off, ft.name)
		}
	}
	return strings.Join(off, " ")
}

// read parses a stored value into the field's document, already lowered to
// what the field allows.
func (field Field) read(stored string) []line {
	if field.Format == Markdown {
		return lower(parseMarkdown(stored, field), field)
	}
	return lower(parseHTML(stored, field), field)
}

// write is the stored form of a lowered document.
func (field Field) write(doc []line) string {
	if field.Format == Markdown {
		if field.Single {
			// A single-line field reads no line markers, so its words
			// need no escaping as one.
			out, _ := spellInline(lineRuns(doc), false)
			return out
		}
		return writeMarkdown(doc)
	}
	if field.Single {
		return writeRunsHTML(lineRuns(doc), nil)
	}
	return writeHTML(doc, nil)
}

// lineRuns is the runs of a single-line field's one line. lower leaves at
// most one line for such a field.
func lineRuns(doc []line) []run {
	if len(doc) == 0 {
		return nil
	}
	return doc[0].runs
}
