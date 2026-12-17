package names

import (
	"net/url"
	"strings"
)

// FromValues reads a posted name field back. base is the field's base
// name, so for "name" it reads name, name_first, name_policy and the
// rest. It returns the name to store, and its parts, whose Edited is
// true when a person corrected them.
//
// The form must be parsed already: pass the request's PostForm. Nothing
// is cut to a length, so check that first if your column has one.
func FromValues(values url.Values, base string) (string, Parts) {
	posted := readPosted(values, base)
	name, parts := posted.resolve()
	parts.Address = posted.address()
	return name, parts
}

// posted is a name field as it arrived.
type posted struct {
	values url.Values
	base   string
	name   string
	parts  Parts
	policy Policy
}

func (form posted) field(ending string) string {
	return strings.TrimSpace(form.values.Get(form.base + ending))
}

func readPosted(values url.Values, base string) posted {
	form := posted{values: values, base: base}
	form.name = form.field("")
	// The language comes from the browser, but all it can do is pick one
	// of the policies here.
	form.policy = PolicyFor(form.field("_policy"))
	form.parts = Parts{
		Prefix: form.field("_title"), Given: form.field("_first"),
		Middle: form.field("_middle"), Family: form.field("_last"),
		Suffix: form.field("_suffix"), Preferred: form.field("_goes_by"),
	}
	return form
}

func (form posted) read(name string) Parts {
	return Read(name, form.policy).Parts
}

// resolve does the steps of the contract's "Reading a posted form". The
// plain form has no name box, so whether one was posted tells the two
// apart: an empty one is a name somebody cleared.
func (form posted) resolve() (string, Parts) {
	old := form.field("_prev")
	if !form.values.Has(form.base) {
		return form.plain(old)
	}
	switch {
	case form.parts == (Parts{}):
		return form.name, FromJSON(
			form.name, form.field("_parts"), form.policy)
	case form.name == "" && old != "":
		return "", Parts{}
	case form.name == "":
		return form.rebuilt("", Parts{})
	case old != "" && old != form.name && form.parts == form.read(old):
		// Somebody typed a new name with scripts off and left the old
		// name's parts behind. They are nobody's correction.
		return form.name, form.read(form.name)
	}
	return form.name, form.judged(form.name)
}

// plain reads the form that posts parts and no name. old is the name it
// was drawn with, "" for a new one.
func (form posted) plain(old string) (string, Parts) {
	oldParts, ok := decode(form.field("_parts_prev"))
	if !ok {
		oldParts = form.read(old)
	}
	// Untouched parts keep the name byte for byte. Writing it again from
	// them would turn 山田 太郎 round.
	if form.parts == oldParts.split() {
		return old, oldParts
	}
	return form.rebuilt(old, oldParts)
}

func (form posted) rebuilt(old string, oldParts Parts) (string, Parts) {
	name := Rebuild(old, oldParts, form.parts, form.policy)
	return name, form.judged(name)
}

// judged is the posted parts, marked as a person's when they are not
// how name reads anyway.
func (form posted) judged(name string) Parts {
	parts := form.parts
	parts.Edited = parts != form.read(name)
	return parts
}

// address is the form of address the form carried. The field never asks
// for one, so this is only so that an app's own control, or a stored
// one, survives the trip.
func (form posted) address() string {
	if form.values.Has(form.base + "_address") {
		return knownAddress(form.field("_address"))
	}
	for _, ending := range []string{"_parts", "_parts_prev"} {
		if parts, _ := decode(form.field(ending)); parts.Address != "" {
			return parts.Address
		}
	}
	return ""
}
