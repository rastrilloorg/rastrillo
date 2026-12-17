package names

import "strings"

// The three lists are the contract's, word for word: a word here and
// not in Fiesta's name.js makes the server call a person's untouched
// name corrected.
var (
	titles = wordSet(`mr mrs ms mx miss master dr prof professor rev
		reverend fr sir dame lord lady capt captain major col herr frau m
		mme mlle señor señora sr sra don doña`)
	suffixes = wordSet(`jr jnr sr snr ii iii iv v vi vii viii ix phd md
		esq dds jd mba cpa rn obe mbe cbe dbe kbe frs`)
	particles = wordSet(`van von der den de la le del della di da dos das
		do du ter ten op bin binti binte ibn al el abu st ste mac ní nic ó
		ui uí`)
)

func wordSet(list string) map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(list) {
		words[word] = true
	}
	return words
}

// in reports whether word is in a list, with any capitals and with or
// without a full stop.
func in(list map[string]bool, word string) bool {
	return list[strings.TrimSuffix(strings.ToLower(word), ".")]
}

// bare is a name with its decorations taken off: the words the split is
// about, and the title, suffix and nickname that never were.
type bare struct {
	prefix, suffix, preferred string
	words                     []string
	// comma is true for "Family, Given", where the person stated the
	// split. family is what came before the comma.
	comma  bool
	family string
}

// strip does steps 1 to 3 of the contract's "Reading a name".
func strip(full string) bare {
	rest, preferred := takeNickname(full)
	name := bare{preferred: preferred}
	pieces, trailing := takeSuffixPieces(commaPieces(rest))
	if len(pieces) == 2 {
		name.comma = true
		name.family = strings.Join(strings.Fields(pieces[0]), " ")
		pieces = pieces[1:]
	}
	name.words = strings.Fields(strings.Join(pieces, " "))

	// One word is always left: somebody can be called just Dr or Jr.
	end := len(name.words)
	for end > 1 && in(suffixes, name.words[end-1]) {
		end--
	}
	start := 0
	for start < end-1 && in(titles, name.words[start]) {
		start++
	}
	name.prefix = strings.Join(name.words[:start], " ")
	name.suffix = joinFilled(append(name.words[end:], trailing...)...)
	name.words = name.words[start:end]
	return name
}

// takeNickname takes the first run in double quotes out of a name.
// Single quotes are left alone, for O'Brien.
func takeNickname(full string) (rest, nickname string) {
	for _, marks := range [][2]string{{`"`, `"`}, {"“", "”"}} {
		before, after, opened := strings.Cut(full, marks[0])
		if !opened {
			continue
		}
		quoted, after, closed := strings.Cut(after, marks[1])
		if closed {
			return before + " " + after, strings.TrimSpace(quoted)
		}
	}
	return full, ""
}

func commaPieces(text string) []string {
	var pieces []string
	for _, piece := range strings.Split(text, ",") {
		if piece = strings.TrimSpace(piece); piece != "" {
			pieces = append(pieces, piece)
		}
	}
	return pieces
}

// takeSuffixPieces takes off the pieces at the end that are only
// suffixes, as in "David Parsons, PhD", so they don't look like a comma
// form. The first piece always stays.
func takeSuffixPieces(pieces []string) (kept, trailing []string) {
	end := len(pieces)
	for end > 1 && onlySuffixes(pieces[end-1]) {
		end--
	}
	return pieces[:end:end], pieces[end:]
}

func onlySuffixes(piece string) bool {
	for _, word := range strings.Fields(piece) {
		if !in(suffixes, word) {
			return false
		}
	}
	return true
}

// joinFilled joins the fields that hold something, each trimmed.
func joinFilled(fields ...string) string {
	var filled []string
	for _, field := range fields {
		if field = strings.TrimSpace(field); field != "" {
			filled = append(filled, field)
		}
	}
	return strings.Join(filled, " ")
}
