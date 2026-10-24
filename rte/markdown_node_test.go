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
func TestMarkdownCodecParityNode(t *testing.T) {
	t.Parallel()
	fxs, raw := loadMarkdownFixtures(t)
	runMarkdownNode(t, raw, len(fxs))
}

// TestMarkdownCodecParityNodeRandom is the same comparison on seeded random
// input, with Go's output as the expectation: stored values heavy in
// Markdown's punctuation, and documents with any marks on any characters for
// the writer. Fixtures pin the cases someone thought of; this is for the
// emphasis and escaping corners nobody did, where two hand-written
// implementations drift first.
func TestMarkdownCodecParityNodeRandom(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 0x6a73))
	offs := [][]string{nil, nil, {"bold"}, {"italic"}, {"link"}, {"heading", "numbers"}}
	var cases []mdFixture
	for i := range 3000 {
		var b strings.Builder
		for range rng.IntN(30) {
			b.WriteString(mdAlphabet[rng.IntN(len(mdAlphabet))])
			if rng.IntN(8) == 0 {
				b.WriteString([]string{"https://example.com", "](", "](<", ")", "**", "1. ", "## ", "- "}[rng.IntN(8)])
			}
		}
		off := offs[rng.IntN(len(offs))]
		single := rng.IntN(5) == 0
		fd := Field{Format: Markdown, Off: parseOff(t, off), Single: single}
		in := b.String()
		cases = append(cases, mdFixture{codecFixture: codecFixture{
			Name: "random input " + strconv.Itoa(i), In: in, Out: fd.Normalize(in), Off: off, Single: single,
		}})
	}
	for i := range 3000 {
		data := make([]byte, rng.IntN(40))
		for j := range data {
			data[j] = byte(rng.UintN(256))
		}
		doc := docFromBytes(data)
		fd := Field{Format: Markdown}
		fx := mdFixture{codecFixture: codecFixture{Name: "random doc " + strconv.Itoa(i), Out: fd.write(lower(doc, fd))}, Doc: []fxLine{}}
		for _, l := range doc {
			var runs []fxRun
			for _, r := range l.runs {
				runs = append(runs, fxRun{Text: r.text, Bold: r.bold, Italic: r.italic, Href: r.href})
			}
			fx.Doc = append(fx.Doc, fxLine{Kind: []string{"paragraph", "heading", "subheading", "bullet", "number"}[l.kind], Runs: runs})
		}
		cases = append(cases, fx)
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownNode(t, raw, len(cases))
}

// runMarkdownNode feeds cases to markdown_node.mjs, which exits non-zero
// listing every mismatch (nodetest.Run fails the test with that listing),
// and checks it ran them all, so an early exit cannot pass as agreement.
func runMarkdownNode(t *testing.T, cases []byte, n int) {
	t.Helper()
	out := nodetest.Run(t, nodetest.Cmd{Args: []string{"markdown_node.mjs"}, Stdin: cases})
	var got struct {
		Ran int `json:"ran"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, out)
	}
	if got.Ran != n {
		t.Fatalf("harness ran %d cases, sent %d", got.Ran, n)
	}
}
