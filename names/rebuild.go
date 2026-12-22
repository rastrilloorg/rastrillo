package names

import "strings"

// layout is an order the parts of a name are written in.
type layout int

const (
	givenFirst        layout = iota // Dr Mary Jane Watson Jr
	familyGivenMiddle               // Nagy Péter János
	familyMiddleGiven               // Nguyễn Văn An
	commaForm                       // Watson, Mary Jane
)

// layout is the order a page under policy writes a new name in.
func (policy Policy) layout() layout {
	switch {
	case !policy.FamilyFirst:
		return givenFirst
	case policy.Given == GivenLast:
		return familyMiddleGiven
	}
	return familyGivenMiddle
}

func write(parts Parts, order layout) string {
	prefix, given, middle := parts.Prefix, parts.Given, parts.Middle
	family, suffix := parts.Family, parts.Suffix
	switch order {
	case familyGivenMiddle:
		return joinFilled(prefix, family, given, middle, suffix)
	case familyMiddleGiven:
		return joinFilled(prefix, family, middle, given, suffix)
	case commaForm:
		rest := joinFilled(prefix, given, middle, suffix)
		if strings.TrimSpace(family) == "" || rest == "" {
			return joinFilled(family, rest)
		}
		return strings.TrimSpace(family) + ", " + rest
	}
	return joinFilled(prefix, given, middle, family, suffix)
}

// Rebuild writes next, a person's edit of a name's parts, back into a
// name. oldName and old are what they were before the edit, and policy
// is the page's. It looks at the order the person wrote, never at what
// the words are:
//
//   - If next spells oldName in some order, the edit corrected the
//     reading and not the name, so oldName is kept as written.
//   - Otherwise the name is written in the order oldName was in.
//   - A new name, or a different person's, takes the page's order.
func Rebuild(oldName string, old, next Parts, policy Policy) string {
	name := strip(oldName)
	written := joinFilled(name.prefix,
		strings.Join(name.words, " "), name.suffix)
	switch {
	case name.comma:
		return rebuildComma(oldName, name, next, policy)
	case written == "":
		return write(next, policy.layout())
	case spells(next, written) &&
		(name.preferred == "" ||
			strings.TrimSpace(next.Preferred) == name.preferred):
		// A nickname in quotes is part of what was written, so the name
		// is only as it was when that is unchanged too.
		return strings.TrimSpace(oldName)
	case isSomebodyElse(written, next):
		return write(next, policy.layout())
	}
	return write(next, orderOf(foldAll(name.words), old, next, policy))
}

// rebuildComma keeps "Watson, Mary Jane" a comma form. name is oldName
// with its decorations off.
func rebuildComma(
	oldName string, name bare, next Parts, policy Policy,
) string {
	afterComma := joinFilled(name.prefix,
		strings.Join(name.words, " "), name.suffix)
	rest := joinFilled(next.Prefix, next.Given, next.Middle, next.Suffix)
	family := strings.TrimSpace(next.Family)
	if family == name.family && rest == afterComma {
		return strings.TrimSpace(oldName)
	}
	if family == "" ||
		isSomebodyElse(name.family+" "+afterComma, next) {
		return write(next, policy.layout())
	}
	return write(next, commaForm)
}

// spells reports whether parts, in any order but the comma form, read
// exactly as written.
func spells(parts Parts, written string) bool {
	return write(parts, givenFirst) == written ||
		write(parts, familyGivenMiddle) == written ||
		write(parts, familyMiddleGiven) == written
}

// isSomebodyElse reports whether none of next's given, middle and
// family words are in name. Parts with no such words are nobody else's.
func isSomebodyElse(name string, next Parts) bool {
	words := foldedWords(strings.Join(
		[]string{next.Given, next.Middle, next.Family}, " "))
	known := map[string]bool{}
	for _, word := range foldedWords(strings.ReplaceAll(name, ",", " ")) {
		known[word] = true
	}
	for _, word := range words {
		if known[word] {
			return false
		}
	}
	return len(words) > 0
}

func foldedWords(text string) []string {
	return foldAll(strings.Fields(text))
}

// foldAll lower-cases words for comparing, as name.js does: a Greek
// final sigma is a sigma, so a word that gains a letter still matches.
func foldAll(words []string) []string {
	folded := make([]string, len(words))
	for index, word := range words {
		folded[index] = strings.ReplaceAll(strings.ToLower(word), "ς", "σ")
	}
	return folded
}
