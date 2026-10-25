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
	for _, l := range fx.Doc {
		k, ok := fxKinds[l.Kind]
		if !ok {
			t.Fatalf("fixture %q names unknown line kind %q", fx.Name, l.Kind)
		}
		var runs []run
		for _, r := range l.Runs {
			runs = append(runs, run{text: r.Text, bold: r.Bold, italic: r.Italic, href: r.Href})
		}
		doc = append(doc, line{kind: k, runs: runs})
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
			f := Field{Format: Markdown, Off: parseOff(t, fx.Off), Single: fx.Single}
			if fx.Doc != nil {
				if got := f.write(lower(fx.doc(t), f)); got != fx.Out {
					t.Errorf("write(doc)\n got %q\nwant %q", got, fx.Out)
				}
			} else if got := f.codec(fx.In); got != fx.Out {
				t.Errorf("codec(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
			}
			if fx.Text != nil {
				for label, v := range map[string]string{"in": fx.In, "out": fx.Out} {
					if got := f.Text(v); got != *fx.Text {
						t.Errorf("Text(%s) = %q, want %q", label, got, *fx.Text)
					}
				}
			}
			// Saving the stored value again unchanged must not drift.
			if got := f.codec(fx.Out); got != fx.Out {
				t.Errorf("codec(out) drifted\n got %q\nwant %q", got, fx.Out)
			}
		})
	}
}

func TestMarkdownRendersHTML(t *testing.T) {
	md := Field{Format: Markdown}
	for in, want := range map[string]string{
		"**a**":                                 "<p><strong>a</strong></p>",
		"## T\n\n- a\n- b\n\n1. c":              "<h2>T</h2>\n<ul>\n<li>a</li>\n<li>b</li>\n</ul>\n<ol>\n<li>c</li>\n</ol>",
		"[a](https://example.com)":              `<p><a href="https://example.com">a</a></p>`,
		"<script>alert(1)</script>":             "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>",
		"[a](javascript:alert(1))":              "<p>a</p>",
		`[a](https://x/"onmouseover="alert(1))`: `<p><a href="https://x/&quot;onmouseover=&quot;alert(1)">a</a></p>`,
	} {
		if got := string(md.Render(in)); got != want {
			t.Errorf("Render(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	if got := string(Field{Format: Markdown, Single: true}.Render("**a**\nb")); got != "<strong>a</strong> b" {
		t.Errorf("single Render = %q", got)
	}
}

func TestMarkdownText(t *testing.T) {
	got := Field{Format: Markdown}.Text("## T\n\n**a** [b](https://example.com)\n\n- \\*c")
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
	f := Field{Format: Markdown}
	for name, in := range map[string]string{
		"openers":           strings.Repeat("*a ", 100000),
		"closers":           strings.Repeat("a* ", 100000),
		"underscores":       strings.Repeat("_a ", 100000),
		"mixed runs":        strings.Repeat("**a* ", 60000),
		"brackets":          strings.Repeat("[", 100000) + strings.Repeat("]", 100000),
		"links after stars": strings.Repeat("*", 50000) + strings.Repeat("[a](https://x) ", 20000),
		"unclosed dests":    strings.Repeat("[a](x(", 50000),
		"angle dests":       strings.Repeat("[a](<x ", 50000),
		"links under [":     strings.Repeat("[", 200000) + strings.Repeat("[a](https://x)", 100000),
		"unclosed comments": strings.Repeat("<!-- a ", 100000),
		"unclosed quotes":   strings.Repeat(`<a b="x `, 50000) + strings.Repeat(`<a b='x `, 50000),
		"backtick runs":     strings.Repeat("`a ``b ", 100000),
		"autolink starts":   strings.Repeat("<https:x ", 50000) + strings.Repeat("<a.b@c ", 50000),
		"attributes":        strings.Repeat("<a b c d e f g ", 50000),
		"images under [":    strings.Repeat("![", 100000) + strings.Repeat("![*a*](https://x)", 50000),
		"links in images":   strings.Repeat("![[a](https://x)", 50000) + strings.Repeat("](u)", 50000),
		"unclosed tails":    strings.Repeat("![*a*](x ", 50000) + strings.Repeat("[*a*](b c ", 50000),
		"titles":            strings.Repeat(`![a](x "t `, 50000) + strings.Repeat(`[a](x 't (`, 50000),
		"closed tails":      strings.Repeat(`![a](x "t)") `, 50000) + strings.Repeat("[*a*](b (c)) ", 50000),
	} {
		done := make(chan struct{})
		go func() { f.Normalize(in); close(done) }()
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
	for _, v := range hostileValues {
		f.Add(v, uint16(0), false)
	}
	f.Add("*a****b*c**", uint16(0), false)
	f.Add("_a_***b*c** [x **y**](<https://e.com/a b>)", uint16(0), false)
	f.Fuzz(func(t *testing.T, in string, off uint16, single bool) {
		fd := Field{Format: Markdown, Off: Feature(off), Single: single}
		once := fd.Normalize(in)
		twice := fd.Normalize(once)
		if twice != once {
			t.Fatalf("not idempotent for %q (off=%b single=%v)\n once %q\ntwice %q", in, off, single, once, twice)
		}
		if a, b := fd.Text(once), fd.Text(twice); a != b {
			t.Fatalf("Text drifted for %q: %q then %q", in, a, b)
		}
		// Normalize is the codec plus one rule: a document that shows
		// nothing is stored as "". The checks on words below are the
		// codec's promise, so they read the codec's output, which keeps
		// even the invisible characters that rule drops.
		kept := fd.codec(in)
		if once != kept && !(once == "" && wordless(fd.read(in))) {
			t.Fatalf("Normalize(%q) = %q, but the codec wrote %q and the document shows something", in, once, kept)
		}
		// The writer may move a mark off a space or drop an empty line,
		// never change a word: what the value said before the save, it
		// says after.
		if a, b := wordLines(fd.Text(in)), wordLines(fd.Text(kept)); a != b {
			t.Fatalf("a save changed the words of %q (off=%b single=%v)\nbefore %q\n after %q\nstored %q", in, off, single, a, b, kept)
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

func keptChars(s string) []rune {
	var out []rune
	for _, c := range s {
		if !strings.ContainsRune(mdMayConsume, c) {
			out = append(out, c)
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
				t.Fatalf("characters lost or invented reading %q\n text %q\n kept %q\n want %q\nstored %q", in, text, string(got), string(want), stored)
			}
			continue
		}
		j := 0
		for _, c := range got {
			for j < len(want) && want[j] != c {
				j++
			}
			if j == len(want) {
				t.Fatalf("text %q of %q holds characters not in the input, or out of order\nstored %q", text, in, stored)
			}
			j++
		}
	}
}

// wordLines is Text without the lines that hold no words, which Markdown
// cannot spell and the writer drops.
func wordLines(text string) string {
	var keep []string
	for _, l := range strings.Split(text, "\n") {
		if strings.Trim(l, htmlSpace) != "" {
			keep = append(keep, l)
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
	for _, seed := range []string{"", "\x01a\x81b\xc1c", "\x40*\x41a\x82_\x03[\x04]", "\x10x\x91 y\x52 z"} {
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
		for i := range data {
			data[i] = byte(rng.UintN(256))
		}
		l, d := checkWriterRoundTrip(t, docFromBytes(data))
		lines += l
		degraded += d
		if t.Failed() {
			return
		}
	}
	t.Logf("%d of %d random lines lost marks the writer could not spell", degraded, lines)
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
	back := parseMarkdown(stored, fd)
	want := mdLines(doc)
	if len(back) != len(want) {
		t.Fatalf("doc %s\nwrote %q\nread back %d lines, want %d: %s", showDoc(doc), stored, len(back), len(want), showDoc(back))
	}
	for i, w := range want {
		shaped := mdShape(w.runs)
		_, promised := spellInline(w.runs, true)
		b := back[i]
		switch {
		case b.kind != w.kind:
			t.Fatalf("line %d: kind %d, want %d\ndoc %s\nwrote %q", i, b.kind, w.kind, showDoc(doc), stored)
		case runsText(b.runs) != runsText(w.runs):
			t.Fatalf("line %d: words %q, want %q\ndoc %s\nwrote %q", i, runsText(b.runs), runsText(w.runs), showDoc(doc), stored)
		case !runsEqual(b.runs, promised):
			t.Fatalf("line %d: read back %s, writer promised %s\ndoc %s\nwrote %q", i, showRuns(b.runs), showRuns(promised), showDoc(doc), stored)
		case !marksWithin(promised, shaped):
			t.Fatalf("line %d: writer promised %s, which adds marks to %s", i, showRuns(promised), showRuns(shaped))
		}
		lines++
		if !runsEqual(promised, shaped) {
			degraded++
		}
	}
	return lines, degraded
}

func runsText(runs []run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.text)
	}
	return b.String()
}

// marksWithin reports whether every character of a carries only marks the
// same character of b carries. Both hold the same text.
func marksWithin(a, b []run) bool {
	type mk struct {
		bold, italic bool
		href         string
	}
	per := func(runs []run) []mk {
		var out []mk
		for _, r := range runs {
			for range r.text {
				out = append(out, mk{r.bold, r.italic, r.href})
			}
		}
		return out
	}
	pa, pb := per(a), per(b)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i].bold && !pb[i].bold || pa[i].italic && !pb[i].italic || pa[i].href != "" && pa[i].href != pb[i].href {
			return false
		}
	}
	return true
}

func showRuns(runs []run) string {
	var b strings.Builder
	for _, r := range runs {
		flags := ""
		if r.bold {
			flags += "b"
		}
		if r.italic {
			flags += "i"
		}
		if r.href != "" {
			flags += "@" + r.href
		}
		fmt.Fprintf(&b, "[%q %s]", r.text, flags)
	}
	return b.String()
}

func showDoc(doc []line) string {
	var b strings.Builder
	for _, l := range doc {
		fmt.Fprintf(&b, "\n  %d: %s", l.kind, showRuns(l.runs))
	}
	return b.String()
}

// mdAlphabet leans on the characters Markdown gives meaning to, so random
// documents keep landing on the cases an escaper or a delimiter can get
// wrong.
var mdAlphabet = []string{
	"a", "b", "z", "1", "9", " ", " ", "\t", "*", "*", "_", "_", "[", "]", "(", ")",
	"\\", "#", "-", "+", ".", "<", ">", "`", "!", "é", " ", "\n", "\r", "&", ":", " ",
}

var mdHrefs = []string{
	"https://example.com", "http://example.com/a b", "mailto:a@example.com",
	"https://example.com/(a)", `https://example.com/<\>`, "https://example.com/*_[]`",
}

// docFromBytes turns fuzz bytes into a document. Each byte's top two bits
// pick what it does: start a line (low bits the kind), start a run (low bits
// its marks and link), or add one character.
func docFromBytes(data []byte) []line {
	var doc []line
	cur := run{}
	for _, c := range data {
		if len(doc) == 0 {
			doc = append(doc, line{kind: kParagraph})
		}
		l := &doc[len(doc)-1]
		switch c >> 6 {
		case 0:
			l.runs = append(l.runs, cur)
			doc = append(doc, line{kind: lineKind(int(c) % 5)})
			cur = run{bold: cur.bold, italic: cur.italic, href: cur.href}
		case 1:
			l.runs = append(l.runs, cur)
			cur = run{bold: c&1 != 0, italic: c&2 != 0}
			if c&4 != 0 {
				cur.href = mdHrefs[int(c>>3)%len(mdHrefs)]
			}
		default:
			cur.text += mdAlphabet[int(c&0x3f)%len(mdAlphabet)]
		}
	}
	if len(doc) > 0 {
		doc[len(doc)-1].runs = append(doc[len(doc)-1].runs, cur)
	}
	return doc
}
