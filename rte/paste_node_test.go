package rte

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// pasteFixtures is the shared table: real clipboard payloads from Google Docs,
// Word, Apple Notes and a plain editor, and what each one is allowed to become.
//
// It is read by two tests. This one runs it under plain Node, so the mapping is
// covered in the fast loop; the first app's browser test runs the SAME file
// through a real browser's DOMParser and its real clipboard. That pairing is
// what makes the Node harness's own small HTML parser safe to have: it is never
// the only reader of these bytes, so a place where it disagrees with a browser
// fails a test rather than quietly blessing a wrong expectation.
type pasteFixture struct {
	Name string `json:"name"`
	Why  string `json:"why"`
	// One of the two. HTML is a clipboard's text/html; Text is a paste that
	// carried no markup at all.
	HTML   string `json:"html"`
	Text   string `json:"text"`
	Single bool   `json:"single"`
	// Want is a READING of the mapped runs, not a storage format: "- " and
	// "# " head a bullet and a numbered item, **bold** wears its mark, and a
	// link reads [words](address). How an app stores the runs is the app's.
	Want string `json:"want"`
	// Remote counts the pictures a paste only LINKED to — the ones whose
	// bytes it never carried, so nothing could be uploaded for them.
	Remote int `json:"remote"`
	Tables int `json:"tables"`
}

func loadPasteFixtures(t *testing.T) ([]pasteFixture, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "paste", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []pasteFixture
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no paste fixtures: the table is what both paste tests " +
			"assert against")
	}
	return fixtures, raw
}

// TestPasteNode holds rte-paste.js to the fixture table under plain
// Node — no browser, no skip under -short.
//
// Every case in that table is something that was really broken on 2026-08-12,
// verified by driving the payload into the live composer before any of this
// existed: a Docs list arrived as a bullet on one line and its words on the
// next, a Docs document arrived entirely bold, Word's bullets arrived as ·
// characters, a table's cells ran together with no separator, and images went
// without a word.
func TestPasteNode(t *testing.T) {
	t.Parallel()
	fixtures, raw := loadPasteFixtures(t)
	out := nodetest.Run(t, nodetest.Cmd{Args: []string{"paste_node.mjs"},
		Stdin: raw})
	var got []struct {
		Name   string `json:"name"`
		Read   string `json:"read"`
		Remote int    `json:"remote"`
		Tables int    `json:"tables"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, out)
	}
	if len(got) != len(fixtures) {
		t.Fatalf("harness ran %d fixtures, table has %d", len(got),
			len(fixtures))
	}
	for index, fixture := range fixtures {
		if got[index].Read != fixture.Want {
			t.Errorf("%s\n  why: %s\n  got:  %q\n  want: %q", fixture.Name,
				fixture.Why, got[index].Read, fixture.Want)
		}
		// What could not come with it is counted, because the organizer is
		// told: a silent drop is the thing this feature exists to stop.
		if got[index].Remote != fixture.Remote {
			t.Errorf("%s: left out %d linked pictures, want %d", fixture.Name,
				got[index].Remote, fixture.Remote)
		}
		if got[index].Tables != fixture.Tables {
			t.Errorf("%s: flattened %d tables, want %d", fixture.Name,
				got[index].Tables, fixture.Tables)
		}
	}
}
