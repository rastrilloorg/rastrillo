// Package names reads a person's full name into parts, and reads a
// posted name field back. It is the server half of Fiesta's name field:
// the contract is spec/name-field.md in Fiesta, and this package's tests
// run every row of its three tables.
//
// The name as typed is the record, and the parts are a reading of it
// that a person can correct. A reading looks at the shape of what was
// typed and the language of the page, never at who the person might be:
// there is no list of surnames here, and there must not be one. Read
// also says when its split was a guess, because the one-tap correction
// is what makes the field right, not a cleverer guess.
package names

import (
	"encoding/json"
	"strings"
)

// Parts is a reading of a full name. The zero value is no reading.
type Parts struct {
	Prefix    string `json:"prefix,omitempty"` // Dr, Prof: the Title field
	Given     string `json:"given,omitempty"`  // the First name field
	Middle    string `json:"middle,omitempty"`
	Family    string `json:"family,omitempty"`    // the Last name field
	Suffix    string `json:"suffix,omitempty"`    // Jr, III, PhD
	Preferred string `json:"preferred,omitempty"` // the Goes by field
	// Address is how a greeting is inflected for this person, one of the
	// Address constants. No reading gives one and the field never asks
	// for it, but a stored one is carried.
	Address string `json:"address,omitempty"`
	// Edited is true when a person corrected the reading, so it is never
	// read from the name again.
	Edited bool `json:"edited,omitempty"`
}

// The values Parts.Address can hold.
const (
	AddressFeminine  = "feminine"
	AddressMasculine = "masculine"
	AddressNeutral   = "neutral"
)

// split is the parts alone, for comparing two readings: neither a mark
// that a person made the split nor a form of address is part of it.
func (parts Parts) split() Parts {
	parts.Address, parts.Edited = "", false
	return parts
}

// JSON is the parts as they are stored beside the name. The zero value
// is "", so a row nobody has touched stays empty.
func (parts Parts) JSON() string {
	if parts == (Parts{}) {
		return ""
	}
	// Strings and a bool always encode.
	raw, _ := json.Marshal(parts)
	return string(raw)
}

// decode reads stored parts. ok is false when raw is not JSON for them.
func decode(raw string) (parts Parts, ok bool) {
	err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &parts)
	if err != nil {
		return Parts{}, false
	}
	parts.Address = knownAddress(parts.Address)
	return parts, true
}

// knownAddress is address when it is one of the constants, or "".
func knownAddress(address string) string {
	switch address {
	case AddressFeminine, AddressMasculine, AddressNeutral:
		return address
	}
	return ""
}

// FromJSON reads the parts stored with a name. With nothing stored, or
// nothing that can be read, it reads the name under policy instead, so
// an old row needs no backfill. A stored form of address is kept either
// way.
func FromJSON(name, raw string, policy Policy) Parts {
	stored, _ := decode(raw)
	if stored.split() != (Parts{}) {
		return stored
	}
	parts := Read(name, policy).Parts
	parts.Address = stored.Address
	return parts
}

// Greet is what to call somebody: what they go by, or else their first
// name, or else the whole name. raw is the stored parts, "" for none.
func Greet(name, raw string, policy Policy) string {
	parts := FromJSON(name, raw, policy)
	switch {
	case parts.Preferred != "":
		return parts.Preferred
	case parts.Given != "":
		return parts.Given
	}
	return strings.TrimSpace(name)
}

// FirstLast splits a name for a system that insists on two. A name with
// no last name goes whole into last, with first empty, so a system that
// requires a last name still takes it. Never ask a person to split
// their own name this way.
func FirstLast(name, raw string, policy Policy) (first, last string) {
	parts := FromJSON(name, raw, policy)
	if parts.Family == "" {
		return "", strings.TrimSpace(name)
	}
	return parts.Given, parts.Family
}

// Join writes parts as a name, first name first. Use Rebuild when the
// person already had a name: it keeps the order they wrote it in.
func Join(parts Parts) string { return write(parts, givenFirst) }
