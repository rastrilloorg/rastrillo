package rte

import (
	"encoding/json"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// TestClipboardNode holds the HTML a copy out of the editor carries
// (rte-clipboard.js) to the shape other apps read it by, under plain Node: no
// browser, no skip under -short.
//
// ProseMirror's own clipboard HTML is one <p> per line and an empty <p> for a
// blank line. Google Docs, Word and Gmail give every <p> paragraph spacing and
// drop an empty one, so a message pasted there lost its blank lines and every
// line break became a paragraph break. The copy now joins the lines between
// blank lines with <br> in one paragraph, and an atom says its label rather
// than whatever its toDOM carries. A copy pasted back into the editor must
// still be exactly ProseMirror's own, which is what the round trip pins.
func TestClipboardNode(t *testing.T) {
	t.Parallel()
	raw := nodetest.Run(t, nodetest.Cmd{Args: []string{"clipboard_node.mjs"}})
	var got struct {
		Errors    map[string]string `json:"errors"`
		Message   string            `json:"message"`
		Kinds     string            `json:"kinds"`
		Blocks    string            `json:"blocks"`
		Subject   string            `json:"subject"`
		ChipLine  string            `json:"chipLine"`
		RoundTrip []struct {
			Name string `json:"name"`
			Got  string `json:"got"`
			Want string `json:"want"`
		} `json:"roundTrip"`
		Foreign struct {
			Before string `json:"before"`
			After  string `json:"after"`
		} `json:"foreign"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, raw)
	}
	for name, stack := range got.Errors {
		t.Errorf("case (%s) threw, so its assertions below read empty "+
			"results:\n%s", name, stack)
	}

	// Lines between blank lines are one paragraph joined by <br>; a blank line
	// is the boundary between two, carried as a marker on the one after it so
	// a paste back can restore it; chips say their label.
	const wantMessage = `<p data-rte-lines="">one</p>` +
		`<p data-rte-lines="" data-rte-after-blank="">two<br>three</p>` +
		`<p data-rte-lines="" data-rte-after-blank="">This is so much ` +
		`<strong>better</strong><br><span data-tag="person">Label ` +
		`person</span></p>` +
		`<p data-rte-lines="" data-rte-after-blank=""><span ` +
		`data-tag="ticket">Label ticket</span></p>`
	if got.Message != wantMessage {
		t.Errorf("the message copied as\n%s\nwant\n%s", got.Message,
			wantMessage)
	}

	// A blank line with no paragraph on both sides to divide is a line of its
	// own, <p><br></p>, because an empty <p> is dropped by the apps it pastes
	// into. Headings and lists keep their own markup; a block atom stands in
	// a <div> of its own, saying its label, so a blank line beside one is
	// always a line a foreign app can see.
	const wantKinds = `<p data-rte-blank=""><br></p>` +
		`<p data-rte-lines="">lead</p>` +
		`<h2>Title</h2>` +
		`<p data-rte-blank=""><br></p>` +
		`<p data-rte-lines="">after heading</p>` +
		`<ul><li>a</li><li>b</li></ul>` +
		`<p data-rte-lines="">x</p>` +
		`<div data-rte-block=""><div data-card="7">Card 7</div></div>` +
		`<p data-rte-lines="">y</p>` +
		`<p data-rte-blank=""><br></p>` +
		`<div data-rte-block=""><div data-card="8">Card 8</div></div>` +
		`<p data-rte-lines="">z</p>` +
		`<p data-rte-blank=""><br></p>` +
		`<p data-rte-blank=""><br></p>` +
		`<p data-rte-lines="">w</p>` +
		`<p data-rte-blank=""><br></p>`
	if got.Kinds != wantKinds {
		t.Errorf("every kind of line copied as\n%s\nwant\n%s", got.Kinds,
			wantKinds)
	}

	// A block drawn as an inline element (a <span>) standing for a whole line
	// is still a line of its own in a foreign app, and so is each blank line
	// beside it: two spans with only a marker between them run together.
	const wantBlocks = `<p data-rte-lines="">Your ticket</p>` +
		`<p data-rte-blank=""><br></p>` +
		`<div data-rte-block=""><span data-block="code">Block code</span>` +
		`</div>` +
		`<p data-rte-blank=""><br></p>` +
		`<div data-rte-block=""><span data-block="button">Block button</span>` +
		`</div>` +
		`<p data-rte-blank=""><br></p>` +
		`<p data-rte-lines="">See you</p>` +
		`<div data-rte-block=""><span data-block="code">Block code</span>` +
		`</div>` +
		`<div data-rte-block=""><span data-block="button">Block button</span>` +
		`</div>`
	if got.Blocks != wantBlocks {
		t.Errorf("blocks with blank lines around them copied as\n%s\nwant\n%s",
			got.Blocks, wantBlocks)
	}

	// Words with a chip between them are one line: no block wrapper, no
	// paragraph break, in a one-line field and in a line of a body.
	if want := `Hello <span data-tag="person">Label person</span> ` +
		`welcome`; got.Subject != want {
		t.Errorf("a subject with a chip in it copied as\n%s\nwant\n%s",
			got.Subject, want)
	}
	if want := `<p data-rte-lines="">Hello <span data-tag="person">Label ` +
		`person</span> welcome</p>`; got.ChipLine != want {
		t.Errorf("a line with a chip in the middle copied as\n%s\nwant\n%s",
			got.ChipLine, want)
	}

	if len(got.RoundTrip) != 9 {
		t.Fatalf("only %d round-trip cases came back", len(got.RoundTrip))
	}
	for _, rt := range got.RoundTrip {
		if rt.Got != rt.Want {
			t.Errorf("round trip (%s): unfolding the copy gave\n%s\nwant "+
				"ProseMirror's own\n%s", rt.Name, rt.Got, rt.Want)
		}
	}

	if got.Foreign.Before != got.Foreign.After || got.Foreign.Before == "" {
		t.Errorf("unfolding markup the editor did not write changed it: "+
			"%s → %s", got.Foreign.Before, got.Foreign.After)
	}
}
