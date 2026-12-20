package rte

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"
)

// mdFixture is one case in testdata/codec/markdown.json: html.json's shape,
// plus Doc for the cases that start from a document rather than from stored
// bytes. Those pin what the writer does with something the reader never
// produces (a bold run that starts with a space, a newline inside a line),
// which is what the editor hands it.
type mdFixture struct {
	codecFixture
	Doc []fxLine `json:"doc"`
	// Text, where given, is the visible text the stored value reads as,
	// written by hand. Out and the round trip both come through the reader,
	// so a misreading on the first pass (asterisks inside a code span taken
	// for bold) would pass them; this does not.
	Text *string `json:"text,omitempty"`
	// Atoms, where given, names the test atoms (atom_test.go's testAtoms)
	// the case's field declares. atoms.json's Markdown cases go to the JS
	// codec with it; markdown.json's have none.
	Atoms []string `json:"atoms,omitempty"`
}

type fxLine struct {
	Kind string  `json:"kind"`
	Runs []fxRun `json:"runs"`
}

type fxRun struct {
	Text   string `json:"text"`
	Bold   bool   `json:"bold,omitempty"`
	Italic bool   `json:"italic,omitempty"`
	Href   string `json:"href,omitempty"`
}

var fxKinds = map[string]lineKind{
	"paragraph": kParagraph, "heading": kHeading, "subheading": kSubheading,
	"bullet": kBullet, "number": kNumber,
}

func (fx mdFixture) doc(t testing.TB) []line {
	t.Helper()
	doc := make([]line, 0, len(fx.Doc))
	for _, block := range fx.Doc {
		lineType, ok := fxKinds[block.Kind]
		if !ok {
			t.Fatalf("fixture %q names unknown line kind %q", fx.Name,
				block.Kind)
		}
		var runs []run
		for _, part := range block.Runs {
			runs = append(runs, run{text: part.Text, bold: part.Bold,
				italic: part.Italic, href: part.Href})
		}
		doc = append(doc, line{kind: lineType, runs: runs})
	}
	return doc
}

func loadMarkdownFixtures(t testing.TB) ([]mdFixture, []byte) {
	t.Helper()
	raw, err := os.ReadFile("testdata/codec/markdown.json")
	if err != nil {
		t.Fatal(err)
	}
	var fxs []mdFixture
	if err := json.Unmarshal(raw, &fxs); err != nil {
		t.Fatalf("parsing markdown.json: %v", err)
	}
	return fxs, raw
}

func TestMarkdownFixtures(t *testing.T) {
	fxs, _ := loadMarkdownFixtures(t)
	for _, fx := range fxs {
		t.Run(fx.Name, func(t *testing.T) {
			field := Field{Format: Markdown, Off: parseOff(t, fx.Off),
				Single: fx.Single}
			if fx.Doc != nil {
				if got := field.write(lower(fx.doc(t), field)); got != fx.Out {
					t.Errorf("write(doc)\n got %q\nwant %q", got, fx.Out)
				}
			} else if got := field.codec(fx.In); got != fx.Out {
				t.Errorf("codec(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
			}
			if fx.Text != nil {
				for label, value := range map[string]string{"in": fx.In,
					"out": fx.Out} {
					if got := field.Text(value); got != *fx.Text {
						t.Errorf("Text(%s) = %q, want %q", label, got, *fx.Text)
					}
				}
			}
			// Saving the stored value again unchanged must not drift.
			if got := field.codec(fx.Out); got != fx.Out {
				t.Errorf("codec(out) drifted\n got %q\nwant %q", got, fx.Out)
			}
		})
	}
}

func TestMarkdownRendersHTML(t *testing.T) {
	md := Field{Format: Markdown}
	for in, want := range map[string]string{
		"**a**": "<p><strong>a</strong></p>",
		"## T\n\n- a\n- " +
			"b\n\n1. c": "<h2>T</h2>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n" +
			"<ol>\n<li>c</li>\n</ol>",
		"[a](https://example.com)": `<p><a href="https://` +
			`example.com">a</a></p>`,
		"<script>alert(1)</script>": "<p>&lt;script&gt;alert(1)" +
			"&lt;/script&gt;</p>",
		"[a](javascript:alert(1))": "<p>a</p>",
		`[a](https://x/"onmouseover="alert(1))`: `<p><a href="https://x/` +
			`&quot;onmouseover=&quot;alert(1)">a</a></p>`,
	} {
		if got := string(md.Render(in)); got != want {
			t.Errorf("Render(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	if got := string(Field{Format: Markdown,
		Single: true}.Render("**a**\nb")); got != "<strong>a</strong> b" {
		t.Errorf("single Render = %q", got)
	}
}

func TestMarkdownText(t *testing.T) {
	got := Field{Format: Markdown}.Text("## T\n\n**a** [b](https://example." +
		"com)\n\n- \\*c")
	if want := "T\na b\n*c"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

// TestMarkdownNormalizeIsLinear holds the reader to time proportional to its
// input on the shapes that make a delimiter or bracket matcher quadratic: a
// POST is untrusted, and a few hundred kilobytes that cost the server
// seconds would be a denial of service.
func TestMarkdownNormalizeIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	field := Field{Format: Markdown}
	for name, in := range map[string]string{
		"openers":     strings.Repeat("*a ", 100000),
		"closers":     strings.Repeat("a* ", 100000),
		"underscores": strings.Repeat("_a ", 100000),
		"mixed runs":  strings.Repeat("**a* ", 60000),
		"brackets": strings.Repeat("[", 100000) + strings.Repeat("]",
			100000),
		"links after stars": strings.Repeat("*", 50000) +
			strings.Repeat("[a](https://x) ", 20000),
		"unclosed dests": strings.Repeat("[a](x(", 50000),
		"angle dests":    strings.Repeat("[a](<x ", 50000),
		"links under [": strings.Repeat("[", 200000) +
			strings.Repeat("[a](https://x)", 100000),
		"unclosed comments": strings.Repeat("<!-- a ", 100000),
		"unclosed quotes": strings.Repeat(`<a b="x `, 50000) +
			strings.Repeat(`<a b='x `, 50000),
		"backtick runs": strings.Repeat("`a ``b ", 100000),
		"autolink starts": strings.Repeat("<https:x ", 50000) +
			strings.Repeat("<a.b@c ", 50000),
		"attributes": strings.Repeat("<a b c d e f g ", 50000),
		"images under [": strings.Repeat("![", 100000) +
			strings.Repeat("![*a*](https://x)", 50000),
		"links in images": strings.Repeat("![[a](https://x)", 50000) +
			strings.Repeat("](u)", 50000),
		"unclosed tails": strings.Repeat("![*a*](x ", 50000) +
			strings.Repeat("[*a*](b c ", 50000),
		"titles": strings.Repeat(`![a](x "t `, 50000) +
			strings.Repeat(`[a](x 't (`, 50000),
		"closed tails": strings.Repeat(`![a](x "t)") `, 50000) +
			strings.Repeat("[*a*](b (c)) ", 50000),
	} {
		done := make(chan struct{})
		go func() { field.Normalize(in); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: Normalize of %d bytes took over 5s", name, len(in))
			<-done
		}
	}
}

// FuzzNormalizeMarkdown: saving is idempotent, a save keeps every word, and
// the page never shows markup outside the writer's set.
func FuzzNormalizeMarkdown(f *testing.F) {
	fxs, _ := loadMarkdownFixtures(f)
	for _, fx := range fxs {
		if fx.Doc == nil {
			f.Add(fx.In, uint16(parseOff(f, fx.Off)), fx.Single)
		}
	}
	for _, value := range hostileValues {
		f.Add(value, uint16(0), false)
	}
	f.Add("*a****b*c**", uint16(0), false)
	f.Add("_a_***b*c** [x **y**](<https://e.com/a b>)", uint16(0), false)
	f.Fuzz(func(t *testing.T, in string, off uint16, single bool) {
		fd := Field{Format: Markdown, Off: Feature(off), Single: single}
		once := fd.Normalize(in)
		twice := fd.Normalize(once)
		if twice != once {
			t.Fatalf("not idempotent for %q (off=%b single=%v)\n once "+
				"%q\ntwice %q", in, off, single, once, twice)
		}
		if before, after := fd.Text(once), fd.Text(twice); before != after {
			t.Fatalf("Text drifted for %q: %q then %q", in, before, after)
		}
		// Normalize is the codec plus one rule: a document that shows
		// nothing is stored as "". The checks on words below are the
		// codec's promise, so they read the codec's output, which keeps
		// even the invisible characters that rule drops.
		kept := fd.codec(in)
		doc, err := fd.read(in)
		if err != nil {
			t.Fatal(err)
		}
		if once != kept && !(once == "" && wordless(doc)) {
			t.Fatalf("Normalize(%q) = %q, but the codec wrote %q and the "+
				"document shows something", in, once, kept)
		}
		// The writer may move a mark off a space or drop an empty line,
		// never change a word: what the value said before the save, it
		// says after.
		if before, after := wordLines(fd.Text(in)),
			wordLines(fd.Text(kept)); before != after {
			t.Fatalf("a save changed the words of %q (off=%b "+
				"single=%v)\nbefore %q\n after %q\nstored %q", in, off, single,
				before, after, kept)
		}
		// That check reads both sides through the same reader, so a
		// misreading on the first pass passes it. This one does not use
		// the reader: the input's own characters, less the ones Markdown
		// syntax may consume, must all come out, in order.
		checkKeepsCharacters(t, in, kept, fd.Text(in), fd.Text(kept))
		onlyWriterMarkup(t, "Render", string(fd.Render(in)))
	})
}

// mdMayConsume are the characters the reader may take as syntax rather
// than words: emphasis delimiters, escaping backslashes, line markers (#, -,
// *, + and a number with . or )), and whitespace, which blank lines,
// markers and a single-line field's trimming remove and line joins add.
const mdMayConsume = "*_\\#-+.)0123456789" + htmlSpace

func keptChars(text string) []rune {
	var out []rune
	for _, char := range text {
		if !strings.ContainsRune(mdMayConsume, char) {
			out = append(out, char)
		}
	}
	return out
}

// checkKeepsCharacters is the reader-independent half of FuzzNormalizeMarkdown.
// Without a link the visible text must hold every character of the input
// that is not syntax, in order. A link's address is not text, so with `](`
// in the input the text need only be drawn from the input, in order: the
// reader can drop characters there, never invent or reorder them.
func checkKeepsCharacters(t *testing.T, in, stored string, texts ...string) {
	t.Helper()
	clean := strings.ReplaceAll(cleanHTML(in), "\r", "\n")
	want := keptChars(clean)
	for _, text := range texts {
		got := keptChars(text)
		if !strings.Contains(clean, "](") {
			if string(got) != string(want) {
				t.Fatalf("characters lost or invented reading %q\n text "+
					"%q\n kept %q\n want %q\nstored %q", in, text, string(got),
					string(want), stored)
			}
			continue
		}
		pos := 0
		for _, char := range got {
			for pos < len(want) && want[pos] != char {
				pos++
			}
			if pos == len(want) {
				t.Fatalf("text %q of %q holds characters not in the input, "+
					"or out of order\nstored %q", text, in, stored)
			}
			pos++
		}
	}
}

// wordLines is Text without the lines that hold no words, which Markdown
// cannot spell and the writer drops.
func wordLines(text string) string {
	var keep []string
	for _, block := range strings.Split(text, "\n") {
		if strings.Trim(block, htmlSpace) != "" {
			keep = append(keep, block)
		}
	}
	return strings.Join(keep, "\n")
}

// FuzzMarkdownWriter writes documents the reader never produces (any marks
// on any characters, Markdown's own punctuation as words, newlines inside a
// line) and reads them back. Every word must come back as written and every
// mark the writer promised must come back; the only marks it may drop are
// on spaces, and on a line whose marks it could not spell (spellInline).
func FuzzMarkdownWriter(f *testing.F) {
	for _, seed := range []string{"", "\x01a\x81b\xc1c",
		"\x40*\x41a\x82_\x03[\x04]", "\x10x\x91 y\x52 z"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkWriterRoundTrip(t, docFromBytes(data))
	})
}

// TestMarkdownWriterRoundTrip is FuzzMarkdownWriter over seeded random
// documents, so the property is checked on every run and not only under
// -fuzz. It also counts the lines whose marks the writer had to drop, which
// must stay rare: each is a person's formatting lost on save.
func TestMarkdownWriterRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 0x6d64))
	lines, degraded := 0, 0
	for range 20000 {
		data := make([]byte, rng.IntN(40))
		for index := range data {
			data[index] = byte(rng.UintN(256))
		}
		lost, dropped := checkWriterRoundTrip(t, docFromBytes(data))
		lines += lost
		degraded += dropped
		if t.Failed() {
			return
		}
	}
	t.Logf("%d of %d random lines lost marks the writer could not spell",
		degraded, lines)
	if degraded*100 > lines {
		t.Errorf("%d of %d lines lost marks: more than 1%%", degraded, lines)
	}
}

// checkWriterRoundTrip writes doc, reads it back, and holds the result to
// what the writer promised. It returns how many lines it checked and how
// many of them the writer degraded.
func checkWriterRoundTrip(t *testing.T, doc []line) (lines, degraded int) {
	t.Helper()
	fd := Field{Format: Markdown}
	doc = lower(doc, fd)
	stored := fd.write(doc)
	back, err := parseMarkdown(stored, fd)
	if err != nil {
		t.Fatal(err)
	}
	want := mdLines(doc)
	if len(back) != len(want) {
		t.Fatalf("doc %s\nwrote %q\nread back %d lines, want %d: %s",
			showDoc(doc), stored, len(back), len(want), showDoc(back))
	}
	for index, expected := range want {
		shaped := mdShape(expected.runs)
		_, promised := spellInline(expected.runs, true)
		readBack := back[index]
		switch {
		case readBack.kind != expected.kind:
			t.Fatalf("line %d: kind %d, want %d\ndoc %s\nwrote %q", index,
				readBack.kind, expected.kind, showDoc(doc), stored)
		case runsText(readBack.runs) != runsText(expected.runs):
			t.Fatalf("line %d: words %q, want %q\ndoc %s\nwrote %q", index,
				runsText(readBack.runs), runsText(expected.runs), showDoc(doc),
				stored)
		case !runsEqual(readBack.runs, promised):
			t.Fatalf("line %d: read back %s, writer promised %s\ndoc "+
				"%s\nwrote %q", index, showRuns(readBack.runs),
				showRuns(promised), showDoc(doc), stored)
		case !marksWithin(promised, shaped):
			t.Fatalf("line %d: writer promised %s, which adds marks to %s",
				index, showRuns(promised), showRuns(shaped))
		}
		lines++
		if !runsEqual(promised, shaped) {
			degraded++
		}
	}
	return lines, degraded
}

func runsText(runs []run) string {
	var builder strings.Builder
	for _, part := range runs {
		builder.WriteString(part.text)
	}
	return builder.String()
}

// marksWithin reports whether every character of a carries only marks the
// same character of b carries. Both hold the same text.
func marksWithin(left, right []run) bool {
	type mk struct {
		bold, italic bool
		href         string
	}
	per := func(runs []run) []mk {
		var out []mk
		for _, part := range runs {
			for range part.text {
				out = append(out, mk{part.bold, part.italic, part.href})
			}
		}
		return out
	}
	pa, pb := per(left), per(right)
	if len(pa) != len(pb) {
		return false
	}
	for index := range pa {
		if pa[index].bold && !pb[index].bold || pa[index].italic &&
			!pb[index].italic || pa[index].href != "" &&
			pa[index].href != pb[index].href {
			return false
		}
	}
	return true
}

func showRuns(runs []run) string {
	var builder strings.Builder
	for _, part := range runs {
		flags := ""
		if part.bold {
			flags += "b"
		}
		if part.italic {
			flags += "i"
		}
		if part.href != "" {
			flags += "@" + part.href
		}
		fmt.Fprintf(&builder, "[%q %s]", part.text, flags)
	}
	return builder.String()
}

func showDoc(doc []line) string {
	var builder strings.Builder
	for _, block := range doc {
		fmt.Fprintf(&builder, "\n  %d: %s", block.kind, showRuns(block.runs))
	}
	return builder.String()
}

// mdAlphabet leans on the characters Markdown gives meaning to, so random
// documents keep landing on the cases an escaper or a delimiter can get
// wrong.
var mdAlphabet = []string{
	"a", "b", "z", "1", "9", " ", " ", "\t", "*", "*", "_", "_", "[", "]",
	"(", ")",
	"\\", "#", "-", "+", ".", "<", ">", "`", "!", "é", " ", "\n", "\r", "&",
	":", " ",
}

var mdHrefs = []string{
	"https://example.com", "http://example.com/a b", "mailto:a@example.com",
	"https://example.com/(a)", `https://example.com/<\>`,
	"https://example.com/*_[]`",
}

// docFromBytes turns fuzz bytes into a document. Each byte's top two bits
// pick what it does: start a line (low bits the kind), start a run (low bits
// its marks and link), or add one character.
func docFromBytes(data []byte) []line {
	var doc []line
	cur := run{}
	for _, operation := range data {
		if len(doc) == 0 {
			doc = append(doc, line{kind: kParagraph})
		}
		block := &doc[len(doc)-1]
		switch operation >> 6 {
		case 0:
			block.runs = append(block.runs, cur)
			doc = append(doc, line{kind: lineKind(int(operation) % 5)})
			cur = run{bold: cur.bold, italic: cur.italic, href: cur.href}
		case 1:
			block.runs = append(block.runs, cur)
			cur = run{bold: operation&1 != 0, italic: operation&2 != 0}
			if operation&4 != 0 {
				cur.href = mdHrefs[int(operation>>3)%len(mdHrefs)]
			}
		default:
			cur.text += mdAlphabet[int(operation&0x3f)%len(mdAlphabet)]
		}
	}
	if len(doc) > 0 {
		doc[len(doc)-1].runs = append(doc[len(doc)-1].runs, cur)
	}
	return doc
}
