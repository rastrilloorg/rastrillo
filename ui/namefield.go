package ui

import (
	"fmt"
	"strings"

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
	// Name is the whole name: on one line for the name box, and as it
	// is stored for the plain form, which only carries it.
	Name   string
	Policy string
	// Extra is true when a part the plain form folds away holds a value,
	// so what is there is never hidden from the person editing it.
	Extra bool
}

// oneLine puts text on one line. A browser drops a line break from a
// text box, which would run two words of it together.
var oneLine = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

func oneLineParts(parts names.Parts) names.Parts {
	for _, part := range []*string{&parts.Prefix, &parts.Given,
		&parts.Middle, &parts.Family, &parts.Suffix, &parts.Preferred} {
		*part = oneLine.Replace(*part)
	}
	return parts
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
	plain, _ := opt(data, "Plain").(bool)
	field.Name, _ = opt(data, "Value").(string)
	if !plain {
		field.Name = oneLine.Replace(field.Name)
	}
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
	field.Parts = oneLineParts(names.FromJSON(field.Name, stored, policy))
	if !plain && !field.Edited {
		// name.js reads an uncorrected name afresh, so this does too: a
		// reading stored under another language would otherwise post back
		// as a person's correction.
		field.Parts = names.Read(field.Name, policy).Parts
	}
	field.Extra = field.Prefix != "" || field.Middle != "" ||
		field.Suffix != "" || field.Preferred != ""
	return field, nil
}
