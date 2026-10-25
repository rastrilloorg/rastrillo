package rte

import (
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"slices"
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

// Atom is an app's own piece of content inside a document: a mention, a
// variable chip, a card. The app declares it once here and once in the
// browser (registerAtom in rte-field.js) under the same Name, and the editor
// then moves it around whole.
//
// It is stored as one tag in either format:
//
//	<span data-rst-atom="name" data-k="v">text</span>   inline, among the words
//	<div data-rst-atom="name" data-k="v">text</div>     block, a line of its own
//
// Only declared atoms and their declared Attrs survive a save. An atom the
// field does not declare is kept as its words, and an attribute it does not
// declare goes. Both readers know the shape only for declared atoms, so an
// app taking an atom away costs its old values nothing but the atom.
//
// Render is trusted app code, like the app's templates, and may write any
// markup. What it is given is not trusted: the attrs and text come from
// stored content, which anyone who can post the form controls, and they
// arrive as stored, unescaped. Render must build its output with
// html/template, or escape every value itself.
type Atom struct {
	Name  string   // [a-z][a-z0-9-]*
	Block bool     // owns a line; false = flows with words
	Attrs []string // the data-* keys it keeps, without "data-"; [a-z][a-z0-9-]*
	// Render draws the atom on a page: trusted app code, given untrusted
	// attrs. nil draws the stored tag.
	Render func(attrs map[string]string, text string) template.HTML
	// Text is what Field.Text says for the atom. nil = text, its words.
	Text func(attrs map[string]string, text string) string
}

// reservedAtomNames are every name rte-schema.js gives a node, a group or a
// mark. An atom is a node of the browser's schema under its own name, and
// ProseMirror reads a content expression's names as nodes before groups: an
// atom called "line" or "inline" would stand in for the group every line or
// every word belongs to, and the schema would hold nothing else. The
// underscored ones cannot pass atomWord anyway; they are listed so this list
// is the schema's list. rte-html.js keeps the same list
// (RESERVED_ATOM_NAMES), and TestAtomReservedNamesNode holds the two to each
// other and to the schema.
var reservedAtomNames = map[string]bool{
	// nodes
	"doc": true, "paragraph": true, "heading": true, "subheading": true,
	"bullet_list": true, "ordered_list": true, "list_item": true, "text": true,
	// groups
	"line": true, "inline": true,
	// marks
	"link": true, "bold": true, "italic": true,
}

// reservedAtomAttrs: data-rst-atom carries the name, and the browser keeps
// the atom's words on its node under "text".
var reservedAtomAttrs = map[string]bool{"rst-atom": true, "text": true}

// atomWord reports a name or attribute key as the stored form can carry it:
// lowercase because the HTML parser lowercases attribute names, and with no
// character an attribute name or a quoted value would need escaped.
func atomWord(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func (a Atom) check() error {
	if !atomWord(a.Name) || reservedAtomNames[a.Name] {
		return fmt.Errorf("rte: atom name %q is not [a-z][a-z0-9-]* or is the editor's own", a.Name)
	}
	seen := map[string]bool{}
	for _, k := range a.Attrs {
		if !atomWord(k) || reservedAtomAttrs[k] || seen[k] {
			return fmt.Errorf("rte: atom %s: attribute %q is not [a-z][a-z0-9-]*, is reserved or is repeated", a.Name, k)
		}
		seen[k] = true
	}
	return nil
}

// atoms is the field's atoms by name. A declaration Check refuses is left
// out, and so is a name declared again: the page is told the same set
// (AtomNames), so the browser and the server agree on what is an atom even
// when the declaration is wrong. The codecs then read its markup as words,
// which is the way it fails.
func (f Field) atoms() map[string]*Atom {
	if len(f.Atoms) == 0 {
		return nil
	}
	m := make(map[string]*Atom, len(f.Atoms))
	for i := range f.Atoms {
		a := &f.Atoms[i]
		if _, dup := m[a.Name]; !dup && a.check() == nil {
			m[a.Name] = a
		}
	}
	return m
}

// AtomNames is the field's atoms by name, space-separated in declaration
// order, for the page's data-rst-rte-atoms: the browser builds exactly these
// from what the app's module registered.
func (f Field) AtomNames() string {
	m := f.atoms()
	var names []string
	for _, a := range f.Atoms {
		if m[a.Name] != nil && !slices.Contains(names, a.Name) {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, " ")
}

// Check reports the first atom declaration the stored form cannot carry: a
// name or attribute outside [a-z][a-z0-9-]*, a name the editor uses itself,
// a reserved or repeated attribute, a name declared twice. Such an atom is
// not an atom anywhere (its markup reads as words), so a page that draws the
// field checks first and fails loudly instead (ui's rte-field does).
func (f Field) Check() error {
	seen := map[string]bool{}
	for _, a := range f.Atoms {
		if err := a.check(); err != nil {
			return err
		}
		if seen[a.Name] {
			return fmt.Errorf("rte: atom %s is declared twice", a.Name)
		}
		seen[a.Name] = true
	}
	return nil
}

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
//
// A document with no words and no atoms (empty lines, an empty heading or
// list item, a mark around nothing, lines of Unicode spaces or format
// characters such as direction marks; see shows) is stored as "". It shows nothing, and
// form.Field.Normalize's caller checks Required against what this returns:
// stored as markup, "<p></p>\n<p></p>" would pass Required as a body. A
// document with any words or any atom is written exactly as before, empty
// lines and all.
func (f Field) Normalize(stored string) string {
	doc := f.read(stored)
	if wordless(doc) {
		return ""
	}
	return f.write(doc)
}

// codec is the round trip the two languages share: read, lower, write, with
// every character kept, a no-break space included. The fixtures and the
// JS/Go parity tests hold the JS codec to it byte for byte. Normalize is it
// plus one storage rule the JS side has no need of, since the server is what
// stores: a document that shows nothing is stored as "".
func (f Field) codec(s string) string {
	return f.write(f.read(s))
}

// wordless reports a document with nothing on any line to read: no atom,
// and no run holding a character that shows. It is a question about the
// whole document, asked only to decide whether to store "", so it is not
// blank: blank's htmlSpace is the reader's set, deliberately narrow because
// a no-break space a person typed is a character the codecs keep and the JS
// codec must agree on byte for byte. Here a line of no-break spaces is still
// nothing a reader can see, and a Required body made of them must fail.
func wordless(doc []line) bool {
	for _, l := range doc {
		if l.kind == kAtom {
			return false
		}
		for _, r := range l.runs {
			if r.atom != nil || strings.IndexFunc(r.text, shows) >= 0 {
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
func shows(c rune) bool {
	return !unicode.IsSpace(c) && !unicode.Is(unicode.Cf, c)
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
//	form.Field{Name: "Body", Kind: form.Textarea, Normalize: body.NormalizeFor(r, "Body")}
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
func (f Field) NormalizeFor(r *http.Request, name string) func(string) string {
	return func(v string) string {
		if f.Format == HTML && r.PostFormValue(name+EditorMark) == "" {
			v = typedEscaper.Replace(v)
		}
		return f.Normalize(v)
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
func (f Field) Render(stored string) template.HTML {
	doc := f.read(stored)
	atoms := f.atoms()
	// The attrs map is the renderer's own copy, so an app that changes it
	// changes nothing stored.
	draw := func(a *atomNode, block bool) string {
		decl := atoms[a.name]
		if decl == nil || decl.Render == nil {
			return storedAtomHTML(a, block)
		}
		return string(decl.Render(maps.Clone(a.attrs), a.text))
	}
	// What Normalize would store as "" draws as nothing too, so an HTML
	// field's Render stays the same bytes as its Normalize.
	if wordless(doc) {
		return ""
	}
	if f.Single {
		return template.HTML(writeRunsHTML(lineRuns(doc), draw))
	}
	return template.HTML(writeHTML(doc, draw))
}

// Text is the value as plain text, for previews and search: one line per
// line, no markup. An atom reads as its Text says, or as its words.
func (f Field) Text(stored string) string {
	doc := f.read(stored)
	atoms := f.atoms()
	say := func(a *atomNode) string {
		if decl := atoms[a.name]; decl != nil && decl.Text != nil {
			return decl.Text(maps.Clone(a.attrs), a.text)
		}
		return a.text
	}
	lines := make([]string, len(doc))
	for i, l := range doc {
		if l.kind == kAtom {
			lines[i] = say(l.atom)
			continue
		}
		var b strings.Builder
		for _, r := range l.runs {
			if r.atom != nil {
				b.WriteString(say(r.atom))
			} else {
				b.WriteString(r.text)
			}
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
