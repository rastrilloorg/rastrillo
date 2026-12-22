package rte

import "strings"

// spellInline writes one line's words and returns them with the runs a
// reader will get back from them, which are the line's runs as mdShape
// leaves them unless a mark had to go.
//
// CommonMark cannot spell every arrangement of marks: italic, then bold
// italic, then bold, with no spaces between (*a****b*c**), reads back as
// something else under its rule of 3. So each spelling is read back before
// it is used, and the first that reads back exactly wins:
//
//  1. italic as `*` everywhere, the spelling the brief and Task 7 expect;
//  2. italic as `_` wherever no word character touches it from outside,
//     which keeps it from merging with a neighbouring `**`;
//  3. and 4. the same two with bold closed and opened again around every
//     run, so each run carries its own delimiters. Inside a word only `*`
//     can mark, and a lone `*` between two letters both opens and closes:
//     bold a9é with italic on a and é, spelt ***a*9*é***, reads back with
//     the 9 italic. Spelt ***a*****9*****é***, every delimiter run is long
//     enough for the rule of 3 to pair it as written;
//  5. the line without italic;
//  6. the line without bold or italic, which cannot misread: every
//     literal `*` and `_` is escaped, so only links remain, and a link
//     always has words.
//
// Only marks are ever given up, never words, and only on the rare line
// that needs it (TestMarkdownWriterRoundTrip counts them). The editor
// takes the same marks off the screen when that happens (rte-editor.js's
// keptMarks), so what it shows is what is stored.
//
// Each spelling is read back knowing the atoms the line holds, which are the
// field's: the reader only ever produced declared ones.
func spellInline(runs []run, lineStart bool) (string, []run) {
	want := mdShape(runs)
	atoms := runAtoms(want)
	for step := 1; ; step++ {
		candidate := want
		switch step {
		case 5:
			candidate = withoutMarks(want, false, true)
		case 6:
			candidate = withoutMarks(want, true, true)
		}
		out := spellRuns(
			candidate,
			step == 2 || step == 4,
			step == 3 || step == 4,
			lineStart,
		)
		if step == 6 || runsEqual(parseInline(out, atoms), candidate) {
			return out, candidate
		}
	}
}

// runAtoms declares the inline atoms runs hold, with the attributes each
// carries (an atomNode has every attribute its declaration names), so a
// spelling of the runs can be read back as the field would read it.
func runAtoms(runs []run) map[string]*Atom {
	var atoms map[string]*Atom
	for _, part := range runs {
		if part.atom == nil {
			continue
		}
		if atoms == nil {
			atoms = map[string]*Atom{}
		}
		if atoms[part.atom.name] == nil {
			decl := &Atom{Name: part.atom.name}
			for key := range part.atom.attrs {
				decl.Attrs = append(decl.Attrs, key)
			}
			atoms[decl.Name] = decl
		}
	}
	return atoms
}

func withoutMarks(runs []run, bold, italic bool) []run {
	out := make([]run, len(runs))
	for index, part := range runs {
		part.bold = part.bold && !bold
		part.italic = part.italic && !italic
		out[index] = part
	}
	return mergeRuns(out)
}

func runsEqual(left, right []run) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].text != right[index].text ||
			left[index].bold != right[index].bold ||
			left[index].italic != right[index].italic ||
			left[index].href != right[index].href ||
			!sameAtom(left[index].atom, right[index].atom) {
			return false
		}
	}
	return true
}

// mdTextEscaper escapes what would otherwise read as syntax anywhere in a
// line: emphasis, link brackets, the backslash itself, and < > and ` so that
// HTML and code spans a CommonMark tool would act on read as typed there too.
var mdTextEscaper = strings.NewReplacer(
	`\`,
	`\\`,
	"*",
	`\*`,
	"_",
	`\_`,
	"[",
	`\[`,
	"]",
	`\]`,
	"<",
	`\<`,
	">",
	`\>`,
	"`",
	"\\`",
)

// mdDestEscaper escapes a link address. `<` and `>` would end or break the
// angle form, and a backslash would escape what follows it.
var mdDestEscaper = strings.NewReplacer(`\`, `\\`, "<", `\<`, ">", `\>`)

// spellRuns writes runs that mdShape has shaped, nesting link outside bold
// outside italic. underscore spells italic as `_` where it may, and split
// gives every bold run its own `**` pair rather than one pair around a
// stretch of them (spellInline). lineStart escapes what would read as a
// line marker at the start.
func spellRuns(runs []run, underscore, split, lineStart bool) string {
	var output mdOutput
	for len(runs) > 0 {
		linkEnd := 1
		for linkEnd < len(runs) && runs[linkEnd].href == runs[0].href {
			linkEnd++
		}
		group, href := runs[:linkEnd], runs[0].href
		if href != "" {
			output.startLink()
		}
		output.group(group, split, lineStart)
		if href != "" {
			output.add("](" + mdDest(href) + ")")
		}
		runs = runs[linkEnd:]
	}
	if underscore {
		output.underscores()
	}
	return strings.Join(output.pieces, "")
}

type mdOutput struct {
	pieces []string
	// Neighbours determine whether each pair can use underscores.
	italics [][2]int
}

func (output *mdOutput) add(text string) {
	output.pieces = append(output.pieces, text)
}

func (output *mdOutput) startLink() {
	// A literal "!" immediately before "[" would turn a link into an image.
	last := len(output.pieces) - 1
	if last >= 0 && strings.HasSuffix(output.pieces[last], "!") {
		text := strings.TrimSuffix(output.pieces[last], "!")
		output.pieces[last] = text + `\!`
	}
	output.add("[")
}

func (output *mdOutput) group(group []run, split, lineStart bool) {
	for len(group) > 0 {
		bold, end := group[0].bold, 1
		for !split && end < len(group) && group[end].bold == bold {
			end++
		}
		if bold {
			output.add("**")
		}
		for _, part := range group[:end] {
			output.part(part, lineStart)
		}
		if bold {
			output.add("**")
		}
		group = group[end:]
	}
}

func (output *mdOutput) part(part run, lineStart bool) {
	text := mdTextEscaper.Replace(part.text)
	if part.atom != nil {
		text = mdAtomTag(part.atom, false)
	}
	if part.italic {
		start := len(output.pieces)
		output.italics = append(output.italics, [2]int{start, start + 2})
		output.add("*")
		output.add(text)
		output.add("*")
		return
	}
	if lineStart && len(output.pieces) == 0 && part.atom == nil {
		text = escapeLineStart(text)
	}
	output.add(text)
}

func (output *mdOutput) underscores() {
	pieces := output.pieces
	for _, pair := range output.italics {
		if !mdWord(lastRune(pieces[:pair[0]])) &&
			!mdWord(firstRune(pieces[pair[1]+1:])) {
			pieces[pair[0]], pieces[pair[1]] = "_", "_"
		}
	}
}

// lastRune is the last character of pieces joined, or a space (the line's
// edge, which no emphasis rule treats as a word) when there is none.
func lastRune(pieces []string) rune {
	for index := len(pieces) - 1; index >= 0; index-- {
		if rs := []rune(pieces[index]); len(rs) > 0 {
			return rs[len(rs)-1]
		}
	}
	return ' '
}

func firstRune(pieces []string) rune {
	for _, piece := range pieces {
		for _, char := range piece {
			return char
		}
	}
	return ' '
}

// escapeLineStart escapes, in text that starts a line, what the reader
// would take for a line marker: `#`, `-` and `+`, and the `.` or `)` after a
// run of digits. `*` is escaped everywhere already. It is done whether or not
// a space follows, which costs a backslash and saves a rule.
func escapeLineStart(text string) string {
	if text != "" && strings.IndexByte("#-+", text[0]) >= 0 {
		return `\` + text
	}
	digitsUsed := 0
	for digitsUsed < len(text) &&
		'0' <= text[digitsUsed] && text[digitsUsed] <= '9' {
		digitsUsed++
	}
	if digitsUsed > 0 && digitsUsed < len(text) &&
		(text[digitsUsed] == '.' || text[digitsUsed] == ')') {
		return text[:digitsUsed] + `\` + text[digitsUsed:]
	}
	return text
}

// mdDest is a link address as written: in angle brackets when it holds a
// space or a parenthesis, which the bare form cannot.
func mdDest(href string) string {
	if strings.ContainsAny(href, " ()") {
		return "<" + mdDestEscaper.Replace(href) + ">"
	}
	return mdDestEscaper.Replace(href)
}
