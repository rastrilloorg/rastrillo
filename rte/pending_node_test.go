package rte

import (
	"encoding/json"
	"reflect"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// TestPendingNode holds rte-pending.js, and the parts of rte-upload.js that
// need no network or dialog, to their contracts under plain Node: no browser,
// no skip under -short.
//
// The cases that matter most are about history, because an atom finished by
// work that took time is easy to make lie about it: an undo that takes back
// the upload instead of the insert, a redo that brings back an atom still
// waiting on work that is long over, or an edit made while the work ran that
// can no longer be undone.
func TestPendingNode(t *testing.T) {
	t.Parallel()
	raw := nodetest.Run(t, nodetest.Cmd{Args: []string{"pending_node.mjs"}})
	var got struct {
		Errors   map[string]string `json:"errors"`
		DataFile *struct {
			Type string `json:"type"`
			Size int    `json:"size"`
		} `json:"dataFile"`
		DataFileWant    int      `json:"dataFileWant"`
		DataPlain       any      `json:"dataPlain"`
		DataNotImage    any      `json:"dataNotImage"`
		DataBroken      any      `json:"dataBroken"`
		Clipboard       []string `json:"clipboard"`
		ClipboardThrows []string `json:"clipboardThrows"`

		AInserted    string `json:"aInserted"`
		AHistoryMeta *bool  `json:"aHistoryMeta"`
		ASettled     string `json:"aSettled"`
		BRemoved     string `json:"bRemoved"`
		CKept        string `json:"cKept"`
		DBoth        string `json:"dBoth"`
		EUnknown     any    `json:"eUnknown"`
		FSettle      string `json:"fSettleAnswer"`
		FSettled     string `json:"fSettled"`
		FUndone      string `json:"fUndone"`
		FRedone      string `json:"fRedone"`
		F2Settle     string `json:"f2SettleAnswer"`
		F2Redone     string `json:"f2Redone"`
		GStray       string `json:"gStray"`
		Q1Inserted   string `json:"q1Inserted"`
		Q1PendingIn  int    `json:"q1PendingIn"`
		HBeforeUndo  string `json:"hBeforeUndo"`
		HAfterUndo   string `json:"hAfterUndo"`
		MarkPending  string `json:"markPending"`
		MarkUndoable bool   `json:"markUndoable"`
		MarkKept     string `json:"markKept"`
		Inserted     struct {
			TagAt    *int   `json:"tagAt"`
			TagName  string `json:"tagName"`
			CardAt   *int   `json:"cardAt"`
			CardName string `json:"cardName"`
		} `json:"inserted"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, raw)
	}
	for name, stack := range got.Errors {
		t.Errorf("case (%s) threw, so its assertions below read empty "+
			"results:\n%s", name, stack)
	}

	// ---- rte-upload.js -----------------------------------------------------
	if got.DataFile == nil || got.DataFile.Type != "image/png" ||
		got.DataFile.Size != got.DataFileWant {
		t.Errorf("fileFromDataURI on a PNG data URI = %+v, want an image/png "+
			"File of %d bytes", got.DataFile, got.DataFileWant)
	}
	if got.DataPlain != nil || got.DataNotImage != nil ||
		got.DataBroken != nil {
		t.Errorf("fileFromDataURI on plain words / a text data URI / "+
			"broken base64 = %v / %v / %v, want null for each",
			got.DataPlain, got.DataNotImage, got.DataBroken)
	}
	if want := []string{"a.png"}; !reflect.DeepEqual(got.Clipboard, want) {
		t.Errorf("clipboardFiles kept %v, want only the image %v",
			got.Clipboard, want)
	}
	if len(got.ClipboardThrows) != 0 {
		t.Errorf("clipboardFiles on a DataTransfer that throws = %v, want none",
			got.ClipboardThrows)
	}

	// ---- rte-pending.js ----------------------------------------------------
	const pendingCard = "paragraph:ab / <card id= note= pending=p1> / " +
		"paragraph:cd"
	if got.AInserted != pendingCard {
		t.Errorf("a registered pending card went in as %q, want %q",
			got.AInserted, pendingCard)
	}
	if got.AHistoryMeta == nil || *got.AHistoryMeta {
		t.Errorf("settleTr's addToHistory meta = %v, want false: settling "+
			"is not an edit anybody made", got.AHistoryMeta)
	}
	if want := "paragraph:Xab / <card id=9 note= pending=> / " +
		"paragraph:cd"; got.ASettled != want {
		t.Errorf("settling after typing moved the card = %q, want %q "+
			"(found by id, wherever it went)", got.ASettled, want)
	}
	if want := "paragraph:ab / paragraph:cd"; got.BRemoved != want {
		t.Errorf("a removed outcome = %q, want %q", got.BRemoved, want)
	}
	if want := "paragraph:ab / <card id= note= pending=> / " +
		"paragraph:cd"; got.CKept != want {
		t.Errorf("a kept outcome = %q, want %q (only the pending id cleared)",
			got.CKept, want)
	}
	if want := "<card id=9 note= pending=> / paragraph:x / <card id=9 " +
		"note= pending=>"; got.DBoth != want {
		t.Errorf("two cards carrying one id settled as %q, want both "+
			"settled %q", got.DBoth, want)
	}
	if got.EUnknown != nil {
		t.Errorf("settleTr for an id no atom carries = %v, want null",
			got.EUnknown)
	}

	// (f) history.
	if got.FSettle != "settled" {
		t.Errorf("settling a card still in the document answered %q, want "+
			"settled", got.FSettle)
	}
	if want := "paragraph:ab / <card id=9 note= pending=> / " +
		"paragraph:cd"; got.FSettled != want {
		t.Errorf("after settling: %q, want %q", got.FSettled, want)
	}
	if want := "paragraph:ab / paragraph:cd"; got.FUndone != want {
		t.Errorf("the first undo after an upload left %q, want %q: it must "+
			"take back the insert, not the upload", got.FUndone, want)
	}
	if want := "paragraph:ab / <card id=9 note= pending=> / " +
		"paragraph:cd"; got.FRedone != want {
		t.Errorf("redo brought back %q, want %q: the card its work finished, "+
			"not one still waiting", got.FRedone, want)
	}

	// (f2) the undo came while the work ran.
	if got.F2Settle != "gone" {
		t.Errorf("settling after the card was undone answered %q, want gone",
			got.F2Settle)
	}
	if want := "paragraph:ab / <card id=9 note= pending=> / " +
		"paragraph:cd"; got.F2Redone != want {
		t.Errorf("redo after an upload that finished while the card was "+
			"undone brought back %q, want %q: the remembered outcome "+
			"finishes it", got.F2Redone, want)
	}

	// (g) and Q1.
	if want := "paragraph:ab"; got.GStray != want {
		t.Errorf("a pending card nobody registered = %q, want %q (swept "+
			"out: nothing will finish it)", got.GStray, want)
	}
	if want := "paragraph:ab / <card id= note= pending=p5>"; got.Q1Inserted !=
		want {
		t.Errorf("awaitAtom's own insert left %q, want %q: the id must "+
			"be registered before the insert's sweep runs", got.Q1Inserted,
			want)
	}
	if got.Q1PendingIn != 1 {
		t.Errorf("pendingIn after awaitAtom's insert = %d, want 1",
			got.Q1PendingIn)
	}

	// (h) an edit to another attr made while the work ran.
	if want := "paragraph:ab / <card id=9 note=hello " +
		"pending=>"; got.HBeforeUndo != want {
		t.Errorf("before the undo: %q, want %q", got.HBeforeUndo, want)
	}
	if want := "paragraph:ab / <card id=9 note= pending=>"; got.HAfterUndo !=
		want {
		t.Errorf("undoing the note typed during the upload left %q, want "+
			"%q: the note goes, what the upload settled stays", got.HAfterUndo,
			want)
	}

	// markPending.
	if want := "paragraph:ab / <card id=old note= " +
		"pending=p8>"; got.MarkPending != want {
		t.Errorf("markPending = %q, want %q", got.MarkPending, want)
	}
	if got.MarkUndoable {
		t.Error("markPending made an undo step: an atom going pending is " +
			"not an edit anybody made")
	}
	if want := "paragraph:ab / <card id=old note= pending=>"; got.MarkKept !=
		want {
		t.Errorf("a failure that keeps a marked card = %q, want %q",
			got.MarkKept, want)
	}

	// insertedAtomPos.
	in := got.Inserted
	if in.TagAt == nil || *in.TagAt != 3 || in.TagName != "tag" {
		t.Errorf("insertedAtomPos for an inline atom = %v (%q), want 3 (tag)",
			in.TagAt, in.TagName)
	}
	if in.CardAt == nil || *in.CardAt != 4 || in.CardName != "card" {
		t.Errorf("insertedAtomPos for a card splitting a line = %v (%q), "+
			"want 4 (card)", in.CardAt, in.CardName)
	}
}
