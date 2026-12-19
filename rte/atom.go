package rte

import (
	"fmt"
	"html/template"
	"slices"
	"strings"
)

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
func atomWord(text string) bool {
	if text == "" || text[0] < 'a' || text[0] > 'z' {
		return false
	}
	for index := 1; index < len(text); index++ {
		char := text[index]
		if !(char >= 'a' && char <= 'z' ||
			char >= '0' && char <= '9' || char == '-') {
			return false
		}
	}
	return true
}

func (atom Atom) check() error {
	if !atomWord(atom.Name) || reservedAtomNames[atom.Name] {
		return fmt.Errorf("rte: atom name %q is not "+
			"[a-z][a-z0-9-]* or is the editor's own", atom.Name)
	}
	seen := map[string]bool{}
	for _, key := range atom.Attrs {
		if !atomWord(key) || reservedAtomAttrs[key] || seen[key] {
			return fmt.Errorf("rte: atom %s: attribute %q "+
				"is not [a-z][a-z0-9-]*, is reserved or is repeated",
				atom.Name, key)
		}
		seen[key] = true
	}
	return nil
}

// atoms is the field's atoms by name. A declaration Check refuses is left
// out, and so is a name declared again: the page is told the same set
// (AtomNames), so the browser and the server agree on what is an atom even
// when the declaration is wrong. The codecs then read its markup as words,
// which is the way it fails.
func (field Field) atoms() map[string]*Atom {
	if len(field.Atoms) == 0 && field.Pictures == nil {
		return nil
	}
	byName := make(map[string]*Atom, len(field.Atoms))
	if field.Pictures != nil {
		byName[pictureAtom.Name] = &pictureAtom
	}
	for index := range field.Atoms {
		atom := &field.Atoms[index]
		if _, dup := byName[atom.Name]; !dup && atom.check() == nil {
			byName[atom.Name] = atom
		}
	}
	return byName
}

// AtomNames is the field's atoms by name, space-separated in declaration
// order, for the page's data-rst-rte-atoms: the browser builds exactly these
// from what the app's module registered.
func (field Field) AtomNames() string {
	byName := field.atoms()
	var names []string
	for _, atom := range field.Atoms {
		if byName[atom.Name] != nil && !slices.Contains(names, atom.Name) {
			names = append(names, atom.Name)
		}
	}
	return strings.Join(names, " ")
}

// Check rejects invalid picture settings and atom declarations, such as a
// name or attribute outside [a-z][a-z0-9-]*, a name the editor uses itself,
// a reserved or repeated attribute, a name declared twice. Such an atom is
// not an atom anywhere (its markup reads as words), so a page that draws the
// field checks first and fails loudly instead (ui's rte-field does).
func (field Field) Check() error {
	seen := map[string]bool{}
	if field.Pictures != nil {
		if err := field.Pictures.check(field); err != nil {
			return err
		}
		seen[pictureAtom.Name] = true
	}
	for _, atom := range field.Atoms {
		if err := atom.check(); err != nil {
			return err
		}
		if seen[atom.Name] {
			return fmt.Errorf("rte: atom %s is declared twice", atom.Name)
		}
		seen[atom.Name] = true
	}
	return nil
}
