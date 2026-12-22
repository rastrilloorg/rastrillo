package names

import "slices"

// place is where one part's words are found, as a whole run, among the
// words of a name.
type place struct {
	starts []int // every place the run starts, in order
	length int   // words in the part
	of     int   // words in the name
}

func find(words []string, part string) place {
	run := foldedWords(part)
	found := place{length: len(run), of: len(words)}
	if len(run) == 0 {
		return found
	}
	for start := 0; start+len(run) <= len(words); start++ {
		if slices.Equal(words[start:start+len(run)], run) {
			found.starts = append(found.starts, start)
		}
	}
	return found
}

func (found place) anywhere() bool { return len(found.starts) > 0 }

// onlyAtStart is true for one run at the front with words after it.
func (found place) onlyAtStart() bool {
	return len(found.starts) == 1 && found.starts[0] == 0 &&
		found.of > found.length
}

// onlyAtEnd is true for one run at the back with words before it.
func (found place) onlyAtEnd() bool {
	return len(found.starts) == 1 && found.starts[0] > 0 &&
		found.starts[0]+found.length == found.of
}

// allBefore is true when every place found is before every one of
// other's, and both were found somewhere.
func (found place) allBefore(other place) bool {
	return found.anywhere() && other.anywhere() &&
		found.starts[len(found.starts)-1] < other.starts[0]
}

// orderOf is the order a name's words were written in, by where the new
// parts are among them and then where the old ones are. words are the
// name's, folded.
func orderOf(words []string, old, next Parts, policy Policy) layout {
	for _, parts := range []Parts{next, old} {
		family, given := find(words, parts.Family), find(words, parts.Given)
		switch {
		case family.allBefore(given), family.onlyAtStart():
			return familyOrder(words, old, next, family.length, policy)
		case given.allBefore(family), family.onlyAtEnd(),
			given.onlyAtStart():
			return givenFirst
		case given.onlyAtEnd():
			middle := len(foldedWords(parts.Middle))
			leads := len(words) - given.length - middle
			return familyOrder(words, old, next, leads, policy)
		}
	}
	if old.Given != "" && old.Family != "" {
		// "James Earl James" reads the same both ways round.
		return givenFirst
	}
	return policy.layout()
}

// familyOrder picks between the two family first orders by where the
// new first name is, and then the old one: straight after a last name
// of familyLength words, or at the end further on. One that is in both
// places ("Nguyễn An", "Nguyễn An An") says nothing, so the policy
// decides.
func familyOrder(
	words []string, old, next Parts, familyLength int, policy Policy,
) layout {
	for _, parts := range []Parts{next, old} {
		given := find(words, parts.Given)
		end := len(words) - given.length
		straightAfter := slices.Contains(given.starts, familyLength)
		atEnd := end >= familyLength && slices.Contains(given.starts, end)
		switch {
		case straightAfter && !atEnd:
			return familyGivenMiddle
		case atEnd && !straightAfter:
			return familyMiddleGiven
		}
	}
	if policy.Given == GivenLast {
		return familyMiddleGiven
	}
	return familyGivenMiddle
}
