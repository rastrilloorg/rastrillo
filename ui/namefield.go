package ui

import (
	"fmt"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/rastrillo/names"
)

// NameCSS returns Fiesta's name.css, the name field's rules, which a
// page links after its theme only when it shows the field
// (pageComponentStylesheets).
func NameCSS() []byte { return fiesta.NameCSS() }

// NameJS returns Fiesta's name.js: it shows how the name typed into
// field-name reads, and offers the other reading in one tap. With it
// off the field is a name box and the server's reading under it. It
// reads a name exactly as package names does, so don't edit one without
// the other.
func NameJS() []byte { return fiestaScript("name.js") }

// nameBadPartsMsg says what field-name's Parts may be.
const nameBadPartsMsg = "ui: field-name: Parts is a %T; pass a " +
	"names.Parts, or the JSON it was stored as"

// nameField is what field-name draws: the parts in their boxes, the
// language they were read in, and which disclosures start open.
type nameField struct {
	names.Parts
	Policy string
	// Extra is true when a part the plain form folds away holds a value,
	// so what is there is never hidden from the person editing it.
	Extra bool
}

// readNameField reads field-name's data. The server's reading fills the
// boxes, because with scripts off they are the only place a person sees
// it, and an untouched box has to post back exactly that reading.
func readNameField(data any, localizer *Localizer) (nameField, error) {
	field := nameField{}
	if locale, _ := opt(data, "Locale").(string); locale != "" {
		field.Policy = locale
	} else if localizer != nil {
		field.Policy = localizer.Identity()
	}
	name, _ := opt(data, "Value").(string)
	stored := ""
	switch parts := opt(data, "Parts").(type) {
	case nil:
	case string:
		stored = parts
	case names.Parts:
		stored = parts.JSON()
	default:
		return nameField{}, fmt.Errorf(nameBadPartsMsg, parts)
	}
	policy := names.PolicyFor(field.Policy)
	field.Parts = names.FromJSON(name, stored, policy)
	plain, _ := opt(data, "Plain").(bool)
	if !plain && !field.Edited {
		// name.js reads an uncorrected name afresh, so this does too: a
		// reading stored under another language would otherwise post back
		// as a person's correction.
		field.Parts = names.Read(name, policy).Parts
	}
	field.Extra = field.Prefix != "" || field.Middle != "" ||
		field.Suffix != "" || field.Preferred != ""
	return field, nil
}
