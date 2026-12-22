package designsystem

import (
	"fmt"
	"html"
	"html/template"
	"strings"

	"amadan.net/rastrillo/rastrillo/names"
)

// The notes under three of field-name's states, approved for Fiesta's
// gallery with the rest of the field's copy.
var (
	nameGuessNote = "Nothing in the name says where the last name starts, so " +
		"the other likely one is a tap away. Edit is there for " +
		"every name, guess or not."
	nameFixedNote = "The server opens the disclosure when a person has " +
		"corrected the reading, and name.js then leaves their " +
		"split alone as the name is typed."
	nameElseNote = "For an admin who already knows which name is which. " +
		"There is no box for the whole name and no script. The " +
		"other four parts are folded away but still post."
)

// nameFamily is the Names page. field-name is a page of its own because
// the Form page has no room for it: with rte-field there too, Form
// passed maxPageBytes in every language.
func nameFamily() family {
	return family{
		Key:   "names",
		Title: "Names",
		Blurb: "field-name asks for a whole name in one box and shows " +
			"how it was read, with the other likely reading a tap " +
			"away when it was a guess.",
		Partials: []partialDoc{fieldNameDoc()},
	}
}

// fieldNameDoc is field-name in its states: empty, a name read with a
// guess, one a person corrected, the refusal of an empty one, and the
// plain form for somebody else's name.
func fieldNameDoc() partialDoc {
	// Parts goes in as the stored JSON, which the gallery's calls can
	// spell out and sampleCodeKeys keeps as written.
	corrected := names.Parts{Given: "Antonia", Middle: "Alzamora",
		Family: "Silmon", Edited: true}
	return partialDoc{
		Name: "field-name",
		Blurb: "One box for a whole name, with the way it was read " +
			"underneath. name.js reads the name as you type, and when " +
			"it has to guess it offers the other reading. With " +
			"scripts off the server reads the name, and the same " +
			"fields post. spec/name-field.md says how to read a name " +
			"and the posted form.",
		Wrap: wrapForm,
		States: []sample{
			{State: "Empty", Data: map[string]any{
				"Name": "fname_empty", "Label": "Your name"}},
			{State: "A reading that is a guess", Note: nameGuessNote,
				Data: map[string]any{"Name": "fname_guess",
					"Label": "Your name", "Value": "Antonia Alzamora Silmon"}},
			{State: "A corrected reading", Note: nameFixedNote,
				Data: map[string]any{"Name": "fname_fixed",
					"Label": "Your name", "Value": "Antonia Alzamora Silmon",
					"Parts": corrected.JSON()}},
			{State: "With an error", Data: map[string]any{
				"Name": "fname_error", "Label": "Your name",
				"Required": true, "Error": "Enter your name."}},
			{State: "For someone else", Note: nameElseNote,
				Data: map[string]any{"Name": "fname_else", "Plain": true,
					"Value": "Ada Lovelace"}},
		},
	}
}

// onlyCalledBy lists the partials that only one documented partial
// calls, so documenting it documents them.
var onlyCalledBy = map[string][]string{
	"field-name": {"field-name-part", "field-name-more"},
}

// partsHTML lists the parts only name calls under its heading, each
// with the marker and the anchor the coverage gates and the rail read.
func partsHTML(name string) template.HTML {
	parts := onlyCalledBy[name]
	if len(parts) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(`<p class="ds-lead">`)
	for _, part := range parts {
		out.WriteString(string(marker("partial", part)))
		fmt.Fprintf(&out, `<code id="%s" data-ds-anchor>%s</code> `,
			html.EscapeString(anchorID("partial", part)),
			html.EscapeString(part))
	}
	out.WriteString("</p>")
	return template.HTML(out.String())
}

// navOf is the rail's entry for a partial, then one for each part
// only it calls.
func navOf(mount, theme, locale, file string, view partialView) []navItem {
	href := func(id string) string {
		return anchorHrefIn(mount, theme, locale, file, id)
	}
	items := []navItem{{Label: view.Name, Code: true, Href: href(view.ID)}}
	for _, part := range onlyCalledBy[view.Name] {
		items = append(items, navItem{Label: part, Code: true,
			Href: href(anchorID("partial", part))})
	}
	return items
}

// claim marks doc and the parts only it calls as documented.
func claim(claimed map[string]bool, doc partialDoc) {
	claimed[doc.Name] = true
	for _, part := range onlyCalledBy[doc.Name] {
		claimed[part] = true
	}
}
