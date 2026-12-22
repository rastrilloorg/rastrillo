package names

import (
	"slices"
	"strings"
)

// Reading is how a name was read, and how sure the reading is.
type Reading struct {
	Parts Parts
	// Ambiguous is true when the split was a guess, and only when Alt
	// holds a second reading to offer: doubt nobody can act on isn't
	// worth showing.
	Ambiguous bool
	Alt       Parts
}

// Parse reads a name under DefaultPolicy.
func Parse(full string) Parts { return Read(full, DefaultPolicy).Parts }

// Read reads a full name under a policy. It never fails: any text is a
// name, and Edited is always false.
func Read(full string, policy Policy) Reading {
	name := strip(full)
	if name.comma {
		parts := name.partsWith(0, 0, GivenFirst)
		parts.Family = name.family
		return Reading{Parts: parts}
	}
	if len(name.words) < 2 {
		return Reading{Parts: name.partsWith(0, 0, GivenAll)}
	}
	units := surnameUnits(name.words)
	if policy.FamilyFirst {
		return readFamilyFirst(name, units, policy)
	}
	return readGivenFirst(name, units, policy)
}

// readFamilyFirst is always a guess: a visitor's "Mary Watson" on a
// Japanese page has the same shape as "Yamada Taro", so the first name
// first reading is always offered.
func readFamilyFirst(name bare, units []int, policy Policy) Reading {
	end := len(name.words)
	return Reading{
		Parts:     name.partsWith(0, units[1], policy.Given),
		Ambiguous: true,
		Alt:       name.partsWith(units[len(units)-1], end, GivenFirst),
	}
}

func readGivenFirst(name bare, units []int, policy Policy) Reading {
	end := len(name.words)
	// The first unit is never the last name, or nothing would be left
	// for the first name.
	take := min(max(policy.Surnames, 1), len(units)-1)
	chosen := len(units) - take
	reading := Reading{
		Parts: name.partsWith(units[chosen], end, GivenFirst),
	}
	other, found := nearestUnit(units, chosen)
	if found {
		reading.Ambiguous = true
		reading.Alt = name.partsWith(other, end, GivenFirst)
	}
	return reading
}

// nearestUnit is the start of the other unit nearest to units[chosen],
// the earlier of two as near, leaving out the first. found is false when
// there is none: one possible boundary is not a guess.
func nearestUnit(units []int, chosen int) (start int, found bool) {
	from := units[chosen]
	before, after := chosen-1, chosen+1
	switch {
	case before < 1 && after >= len(units):
		return 0, false
	case before < 1:
		return units[after], true
	case after >= len(units):
		return units[before], true
	case from-units[before] <= units[after]-from:
		return units[before], true
	}
	return units[after], true
}

// surnameUnits is where each unit starts: a word with any particles
// straight before it, "van der Berg". It goes from the right, so a
// particle early in the name can't swallow the rest of it, and the first
// word is never a particle.
func surnameUnits(words []string) []int {
	var starts []int
	for index := len(words) - 1; index >= 0; index-- {
		for index > 1 && in(particles, words[index-1]) {
			index--
		}
		starts = append(starts, index)
	}
	slices.Reverse(starts)
	return starts
}

// partsWith makes words[from:to] the last name and places the others.
// With no last name every word is the first name: a middle name between
// a first name and nothing is not something anybody has.
func (name bare) partsWith(from, to int, given GivenAt) Parts {
	parts := Parts{
		Prefix: name.prefix, Suffix: name.suffix,
		Preferred: name.preferred,
		Family:    strings.Join(name.words[from:to], " "),
	}
	others := append(name.words[:from:from], name.words[to:]...)
	if len(others) == 0 {
		return parts
	}
	last := len(others) - 1
	switch given {
	case GivenAll:
		parts.Given = strings.Join(others, " ")
	case GivenLast:
		parts.Given = others[last]
		parts.Middle = strings.Join(others[:last], " ")
	default:
		parts.Given = others[0]
		parts.Middle = strings.Join(others[1:], " ")
	}
	return parts
}
