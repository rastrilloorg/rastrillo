package rte

import (
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// TestMarkdownCodecParityNode holds the editor's Markdown codec
// (static/rte-markdown.js) to the fixtures the Go codec is held to, byte for
// byte. The editor writes toStored's bytes into the field on every change, so
// where the two disagree the person sees one document and the server stores
// another. The Markdown codec needs no DOM, so plain Node runs it.
//
// atoms.json's Markdown cases run too, in a field declaring the test atoms,
// which testdata/test-atom.js registers on the JS side.
func TestMarkdownCodecParityNode(t *testing.T) {
	t.Parallel()
	fxs, raw := loadMarkdownFixtures(t)
	runMarkdownNode(t, raw, len(fxs))

	var atomCases []mdFixture
	for _, fx := range loadAtomFixtures(t) {
		if fx.Format == "markdown" {
			atomCases = append(atomCases,
				mdFixture{codecFixture: fx.codecFixture, Atoms: []string{"tag",
					"card"}})
		}
	}
	raw, err := json.Marshal(atomCases)
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, len(atomCases))
}

// TestMarkdownCodecAtomLinesNode runs atom_test.go's long atom lines through
// the JS codec: the same bytes as Go, and in time (nodetest's own timeout),
// since the editor rewrites the field on every keystroke.
func TestMarkdownCodecAtomLinesNode(t *testing.T) {
	t.Parallel()
	fd := Field{Format: Markdown, Atoms: testAtoms}
	var cases []mdFixture
	for name, in := range atomHeavyLines {
		cases = append(cases, mdFixture{codecFixture: codecFixture{Name: name,
			In: in, Out: fd.codec(in)}, Atoms: []string{"tag", "card"}})
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, len(cases))
}

// atomFragments are pieces of the atom tag shape, whole and broken, so random
// lines land on tags that are atoms, tags that nearly are, and atoms around
// and inside Markdown's own syntax.
var atomFragments = []string{
	`<span data-rst-atom="tag" data-id="7">seven</span>`,
	`<div data-rst-atom="card" data-id="1">C</div>`,
	`<span data-rst-atom="tag"`, `<span data-rst-atom="card">`,
	`<div data-rst-atom="tag">`, `<span data-rst-atom="nope">`,
	` data-id="`, ` data-size="`, ` data-x="`, `">`, `"`, `</span>`, `</div>`,
	`&amp;`, `&lt;`, `&quot;`, `&#10;`, `&`,
}

// TestMarkdownCodecParityNodeRandomAtoms is TestMarkdownCodecParityNodeRandom
// for a field declaring the test atoms, with atom tags among the fragments.
func TestMarkdownCodecParityNodeRandomAtoms(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(11, 0x6174))
	offs := [][]string{nil, nil, {"bold"}, {"link"}, {"heading", "numbers"}}
	var cases []mdFixture
	for index := range 3000 {
		var builder strings.Builder
		for range rng.IntN(20) {
			builder.WriteString(mdAlphabet[rng.IntN(len(mdAlphabet))])
			switch rng.IntN(6) {
			case 0:
				builder.WriteString(atomFragments[rng.IntN(len(atomFragments))])
			case 1:
				builder.WriteString(randomFragments[rng.IntN(len(
					randomFragments))])
			}
		}
		off := offs[rng.IntN(len(offs))]
		single := rng.IntN(5) == 0
		fd := Field{Format: Markdown, Off: parseOff(t, off), Single: single,
			Atoms: testAtoms}
		in := builder.String()
		cases = append(cases, mdFixture{codecFixture: codecFixture{
			Name: "random atom input " + strconv.Itoa(index), In: in,
			Out: fd.codec(in), Off: off, Single: single,
		}, Atoms: []string{"tag", "card"}})
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, len(cases))
}

// TestMarkdownCodecParityNodeRandom is the same comparison on seeded random
// input, with Go's output as the expectation: stored values heavy in
// Markdown's punctuation, and documents with any marks on any characters for
// the writer. Fixtures pin the cases someone thought of; this is for the
// emphasis and escaping corners nobody did, where two hand-written
// implementations drift first.
// randomFragments are pieces of syntax a random character rarely spells
// out alone: link and image parts, markers, and the openers and closers of
// the spans read whole (code, HTML tags, comments, autolinks).
var randomFragments = []string{
	"https://example.com", "](", "](<", ")", "**", "1. ", "## ", "- ",
	"![", "`", "``", "<a ", "<b>", "</b>", ` x="`, "<!--", "-->", "<https:",
	"@e.co>", "/>",
	`](x "`, ` 't'`, "]()", " (t)",
}

func TestMarkdownCodecParityNodeRandom(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 0x6a73))
	offs := [][]string{nil, nil, {"bold"}, {"italic"}, {"link"}, {"heading",
		"numbers"}}
	var cases []mdFixture
	for index := range 3000 {
		var builder strings.Builder
		for range rng.IntN(30) {
			builder.WriteString(mdAlphabet[rng.IntN(len(mdAlphabet))])
			if rng.IntN(8) == 0 {
				builder.WriteString(randomFragments[rng.IntN(len(
					randomFragments))])
			}
		}
		off := offs[rng.IntN(len(offs))]
		single := rng.IntN(5) == 0
		fd := Field{Format: Markdown, Off: parseOff(t, off), Single: single}
		in := builder.String()
		cases = append(cases, mdFixture{codecFixture: codecFixture{
			Name: "random input " + strconv.Itoa(index), In: in,
			Out: fd.codec(in), Off: off, Single: single,
		}})
	}
	for index := range 3000 {
		data := make([]byte, rng.IntN(40))
		for pos := range data {
			data[pos] = byte(rng.UintN(256))
		}
		doc := docFromBytes(data)
		fd := Field{Format: Markdown}
		fx := mdFixture{codecFixture: codecFixture{Name: "random doc " +
			strconv.Itoa(index), Out: fd.write(lower(doc, fd))},
			Doc: []fxLine{}}
		for _, block := range doc {
			var runs []fxRun
			for _, part := range block.runs {
				runs = append(runs, fxRun{Text: part.text, Bold: part.bold,
					Italic: part.italic, Href: part.href})
			}
			fx.Doc = append(fx.Doc, fxLine{Kind: []string{"paragraph",
				"heading", "subheading", "bullet", "number"}[block.kind],
				Runs: runs})
		}
		cases = append(cases, fx)
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, len(cases))
}

// TestMarkdownCodecLargeParagraphNode is one paragraph of 70,000 marked
// pieces inside a single bold stretch. The JS writer once passed every run of
// such a stretch to push() as arguments, and a big enough paragraph threw a
// RangeError in the editor on every keystroke instead of storing it.
func TestMarkdownCodecLargeParagraphNode(t *testing.T) {
	t.Parallel()
	in := "**" + strings.Repeat("a *b*", 70000) + "a**"
	fd := Field{Format: Markdown}
	raw, err := json.Marshal([]mdFixture{
		{codecFixture: codecFixture{Name: "large marked paragraph", In: in,
			Out: fd.codec(in)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, 1)
}

// runMarkdownNode feeds cases to markdown_node.mjs, which exits non-zero
// listing every mismatch (nodetest.Run fails the test with that listing),
// and checks it ran them all, so an early exit cannot pass as agreement.
func runMarkdownNode(t *testing.T, cases []byte, count int) {
	t.Helper()
	out := nodetest.Run(t, nodetest.Cmd{Args: []string{"markdown_node.mjs"},
		Stdin: cases})
	var got struct {
		Ran int `json:"ran"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, out)
	}
	if got.Ran != count {
		t.Fatalf("harness ran %d cases, sent %d", got.Ran, count)
	}
}

// TestMarkdownEditorShowsWhatItStoresNode runs marks_node.mjs: for seeded
// random documents dense in marks inside words, the document the editor
// shows (after keptMarks) is the one its stored Markdown reads back as,
// every non-space character carrying the same marks; and keptMarks takes an
// unspellable mark off the screen in the change that made it, keeping the
// selection and undoing with it. Before keptMarks the writer dropped such a
// mark from storage only, so the screen showed italic the field never had.
func TestMarkdownEditorShowsWhatItStoresNode(t *testing.T) {
	t.Parallel()
	out := nodetest.Run(t, nodetest.Cmd{Args: []string{"marks_node.mjs"}})
	var got struct {
		Docs int `json:"docs"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, out)
	}
	if got.Docs != 20000 {
		t.Fatalf("harness checked %d documents, want 20000", got.Docs)
	}
}
