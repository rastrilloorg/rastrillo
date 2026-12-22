package rte

import (
	"encoding/json"
	"reflect"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// TestSchemaNode holds rte-schema.js and rte-commands.js to the document shape
// the editor promises, under plain Node: no browser, no skip under -short.
//
// The cases that matter most are the ones a browser test would find only by
// luck. A command asked "could you run?" with no dispatch must answer and do
// nothing, because the toolbar asks every button that on every keystroke; and
// the order marks nest in has to come from the schema, because a stored format
// that writes link outside bold outside italic relies on the document already
// being in that order.
func TestSchemaNode(t *testing.T) {
	t.Parallel()
	raw := nodetest.Run(t, nodetest.Cmd{Args: []string{"schema_node.mjs"}})
	var got struct {
		Errors             map[string]string `json:"errors"`
		MarkOrder          []string          `json:"markOrder"`
		BulletOn           string            `json:"bulletOn"`
		BulletActive       bool              `json:"bulletActive"`
		BulletOff          string            `json:"bulletOff"`
		HeadingInList      string            `json:"headingInList"`
		HeadingInListCaret string            `json:"headingInListCaret"`
		DryRun             []struct {
			Name      string `json:"name"`
			Boolean   bool   `json:"boolean"`
			Error     string `json:"error"`
			Unchanged bool   `json:"unchanged"`
		} `json:"dryRun"`
		DryAgrees         []string `json:"dryAgrees"`
		PictureSelections []struct {
			Selection     string `json:"selection"`
			Shape         string `json:"shape"`
			Saved         bool   `json:"saved"`
			RefusedInline bool   `json:"refusedInline"`
		} `json:"pictureSelections"`
		AfterList [][2]string `json:"afterList"`

		ReplacedWords  string   `json:"replacedWords"`
		ReplacedCard   string   `json:"replacedCard"`
		CardMidLine    string   `json:"cardMidLine"`
		CardCaret      string   `json:"cardCaret"`
		CardAtEnd      string   `json:"cardAtEnd"`
		TagMidLine     string   `json:"tagMidLine"`
		NestedList     string   `json:"nestedList"`
		BackspaceOut   string   `json:"backspaceOut"`
		BackspaceMid   bool     `json:"backspaceMid"`
		EnterEmptyItem string   `json:"enterEmptyItem"`
		EnterHeadEnd   string   `json:"enterHeadingEnd"`
		BoldStored     bool     `json:"boldStored"`
		SingleBold     bool     `json:"singleBold"`
		SingleHeading  bool     `json:"singleHeading"`
		SingleMarks    []string `json:"singleMarks"`
		PlainText      string   `json:"plainText"`
		PlainOverride  string   `json:"plainTextOverride"`
		PlainFallsBack string   `json:"plainTextFallsBack"`
		PlainInline    string   `json:"plainTextInline"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, raw)
	}
	for name, stack := range got.Errors {
		t.Errorf("case (%s) threw, so its assertions below read empty "+
			"results:\n%s", name, stack)
	}

	// (a) Added italic, bold, link — the reverse — and read back in schema
	// order.
	if want := []string{"link", "bold",
		"italic"}; !reflect.DeepEqual(got.MarkOrder, want) {
		t.Errorf("marks nest as %v, want %v: the stored nesting order is "+
			"the schema's declaration order", got.MarkOrder, want)
	}

	// (b) One button, both directions.
	if want := "bullet_list[one|two|three]"; got.BulletOn != want {
		t.Errorf("bullet over three lines = %q, want %q (one list, three "+
			"items)", got.BulletOn, want)
	}
	if !got.BulletActive {
		t.Error("after bulleting three lines, bullet does not read as active")
	}
	if want := "paragraph:one / paragraph:two / " +
		"paragraph:three"; got.BulletOff != want {
		t.Errorf("bullet again = %q, want %q", got.BulletOff, want)
	}

	// (c) A heading out of the middle of a list splits the list.
	if want := "bullet_list[a] / heading:b / " +
		"bullet_list[c]"; got.HeadingInList != want {
		t.Errorf("heading on a list item = %q, want %q", got.HeadingInList,
			want)
	}
	if got.HeadingInListCaret != "heading" {
		t.Errorf("caret after heading a list item is in %q, want the heading",
			got.HeadingInListCaret)
	}

	// (d) The dry run.
	if len(got.DryRun) < 12 {
		t.Fatalf("only %d dry-run cases came back: the harness stopped "+
			"checking commands", len(got.DryRun))
	}
	for _, testCase := range got.DryRun {
		if testCase.Error != "" || !testCase.Boolean || !testCase.Unchanged {
			t.Errorf("%s with no dispatch: boolean=%v unchanged=%v error=%q "+
				"— a state check must answer and change nothing",
				testCase.Name, testCase.Boolean, testCase.Unchanged,
				testCase.Error)
		}
	}
	for _, result := range got.DryAgrees {
		t.Errorf("a command's dry answer disagrees with running it: %s", result)
	}

	// (e) Block atoms own their line.
	if want := "paragraph:ab / <card> / paragraph:cd"; got.CardMidLine != want {
		t.Errorf("card mid-line = %q, want %q", got.CardMidLine, want)
	}
	if want := "cd@0"; got.CardCaret != want {
		t.Errorf("caret after inserting a card = %q, want %q (start of "+
			"the words after it)", got.CardCaret, want)
	}
	if want := "paragraph:abcd / <card>"; got.CardAtEnd != want {
		t.Errorf("card at the end of a line = %q, want %q (no empty line "+
			"left behind)", got.CardAtEnd, want)
	}
	if want := "paragraph:ab<tag>cd"; got.TagMidLine != want {
		t.Errorf("inline atom mid-line = %q, want %q", got.TagMidLine, want)
	}

	const kept = "paragraph:abc / <picture> / <card> / paragraph:abc"
	if len(got.PictureSelections) != 3 {
		t.Fatal("missing node, range or whole-document selection")
	}
	for _, result := range got.PictureSelections {
		if result.Shape != kept || !result.Saved || !result.RefusedInline {
			t.Errorf("an insertion could overwrite the picture: %+v", result)
		}
	}
	const words = "<card> / paragraph:c / <picture> / paragraph:abc"
	if got.ReplacedWords != words ||
		got.ReplacedCard != "<card> / paragraph:abc new" {
		t.Errorf("changed ordinary replacements: %q, %q",
			got.ReplacedWords, got.ReplacedCard)
	}

	// (f) Flat lists by construction.
	if got.NestedList != "refused" {
		t.Error("a list_item accepted a list inside it: nesting must be " +
			"unrepresentable")
	}

	wantItems := [][2]string{
		{"<picture> / paragraph:one / ordered_list[two]", "saved"},
		{"<picture> / ordered_list[two]", "saved"},
		{"<picture> / ordered_list[onetwo]", ""},
	}
	if !reflect.DeepEqual(got.AfterList, wantItems) {
		t.Errorf("after leaving the list, document and picture selected "+
			"on the next press = %q, want %q", got.AfterList, wantItems)
	}

	// A8: the two ways out of a list.
	if want := "bullet_list[a] / paragraph:b / " +
		"bullet_list[c]"; got.BackspaceOut != want {
		t.Errorf("Backspace at the start of an item = %q, want %q",
			got.BackspaceOut, want)
	}
	if got.BackspaceMid {
		t.Error("Backspace in the middle of an item took it out of the list")
	}
	if want := "bullet_list[a] / paragraph:"; got.EnterEmptyItem != want {
		t.Errorf("Enter on an empty item = %q, want %q", got.EnterEmptyItem,
			want)
	}
	if want := "heading:Title / paragraph: caret in " +
		"paragraph"; got.EnterHeadEnd != want {
		t.Errorf("Enter at the end of a heading = %q, want %q",
			got.EnterHeadEnd, want)
	}

	if !got.BoldStored {
		t.Error("bold toggled at a caret is not active for the next word")
	}
	if got.SingleBold || got.SingleHeading || len(got.SingleMarks) != 0 {
		t.Errorf("a single-line editor offers bold=%v heading=%v marks=%v, "+
			"want none", got.SingleBold, got.SingleHeading, got.SingleMarks)
	}

	// Plain text out of the editor reads as the text does. ProseMirror's own
	// serializer puts a blank line between every pair of blocks and drops an
	// atom's words, so a copy pasted into a plain text box came out
	// double-spaced and with its names missing.
	if want := "a\n\nb\nc\n7\nxn"; got.PlainText != want {
		t.Errorf("plainTextOf = %q, want %q: one newline per line, an "+
			"empty line kept, atoms as their text", got.PlainText, want)
	}
	if want := "a\n\nb\nc\nLABEL\nxLABEL"; got.PlainOverride != want {
		t.Errorf("plainTextOf with atomText = %q, want %q: the app's words "+
			"for an atom win", got.PlainOverride, want)
	}
	if want := "a\n\nb\nc\nCARD\nxn"; got.PlainFallsBack != want {
		t.Errorf("plainTextOf with atomText answering null for one atom "+
			"= %q, want %q", got.PlainFallsBack, want)
	}
	if want := "a|xn"; got.PlainInline != want {
		t.Errorf("plainTextOf of words from inside a line = %q, want %q",
			got.PlainInline, want)
	}
}
