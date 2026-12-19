package rte

import (
	"encoding/json"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// TestDropNode holds the pure half of rte-drop.js to its contracts under
// plain Node: no browser, no skip under -short.
//
// Where a dropped line-owning thing lands is a gap between lines, and a list
// has gaps inside it as well as at its own two edges. A move is one
// transaction, and so one undo, and a move to where the atom already is must
// be no transaction at all, or history records an empty step. Pending atoms
// dropped in go in registered, or their own insert sweeps them out.
func TestDropNode(t *testing.T) {
	t.Parallel()
	raw := nodetest.Run(t, nodetest.Cmd{Args: []string{"drop_node.mjs"}})
	var got struct {
		Errors map[string]string `json:"errors"`

		ABefore, AAfter, AFirstHalf, ASecondHalf int
		BEmpty                                   int
		CInnerAfter, CInnerAfterDepth            int
		CInnerBefore                             int
		CFirstBefore, CFirstBeforeDepth          int
		CLastAfter, CHoleAfter, CEndHoleAfter    int
		DCardAfter                               int
		ETagAfter, ETagBefore                    int
		FEnd                                     int
		GSingle                                  *int

		InsertAt     int
		InsertStored string
		InsertFirst  string
		ListStored   string
		ListShape    string
		ListFirst    *string

		MoveStored        string
		MoveSelected      bool
		MoveUndoDepth     int
		MoveUndone        string
		MoveOwnBefore     any
		MoveOwnAfter      any
		MoveNotAtom       any
		MoveIntoList      string
		MoveIntoListShape string
		MoveOnly          any
		MoveJoinedShape   string
		MoveJoinedStored  string
		MovePending       string
		MovePendingSet    string `json:"movePendingSettled"`

		PendingShape      string
		PendingDispatches int
		PendingIn         int
		PendingCaret      int
		PendingUndoDepth  int
		PendingUndone     string
		PendingLate       string
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, raw)
	}
	for name, stack := range got.Errors {
		t.Errorf("case (%s) threw, so its assertions below read empty "+
			"results:\n%s", name, stack)
	}

	// ---- snapToLineGap
	if got.ABefore != 5 || got.AAfter != 10 {
		t.Errorf("mid-line in one/two/three: before = %d, after = %d, want "+
			"5 and 10 (the edges of two)", got.ABefore, got.AAfter)
	}
	if got.AFirstHalf != 5 || got.ASecondHalf != 10 {
		t.Errorf("with no side: first half of two = %d, second half = %d, "+
			"want 5 and 10", got.AFirstHalf, got.ASecondHalf)
	}
	if got.BEmpty != 3 {
		t.Errorf("an empty line with no side = %d, want 3 (before it)",
			got.BEmpty)
	}
	if got.CInnerAfter != 7 || got.CInnerAfterDepth != 1 {
		t.Errorf("after the middle item of a list = %d at depth %d, want "+
			"7 at depth 1 (a gap inside the list)", got.CInnerAfter,
			got.CInnerAfterDepth)
	}
	if got.CInnerBefore != 4 {
		t.Errorf("before the middle item of a list = %d, want 4",
			got.CInnerBefore)
	}
	if got.CFirstBefore != 0 || got.CFirstBeforeDepth != 0 {
		t.Errorf("before a list's first item = %d at depth %d, want 0 at "+
			"depth 0 (the list's own edge)", got.CFirstBefore,
			got.CFirstBeforeDepth)
	}
	if got.CLastAfter != 11 {
		t.Errorf("after a list's last item = %d, want 11 (the list's own edge)",
			got.CLastAfter)
	}
	if got.CHoleAfter != 7 || got.CEndHoleAfter != 11 {
		t.Errorf("from the hole between items / at the list's end, after "+
			"= %d / %d, want 7 / 11 (the item after the hole, the last item)",
			got.CHoleAfter, got.CEndHoleAfter)
	}
	if got.DCardAfter != 1 {
		t.Errorf("after a card at the start = %d, want 1", got.DCardAfter)
	}
	if got.ETagAfter != 7 || got.ETagBefore != 0 {
		t.Errorf("an inline atom's position snaps to %d after / %d before, "+
			"want its line's edges 7 / 0", got.ETagAfter, got.ETagBefore)
	}
	if got.FEnd != 10 {
		t.Errorf("the document's end = %d, want 10 (itself)", got.FEnd)
	}
	if got.GSingle != nil {
		t.Errorf("a single-line document = %d, want null (it has no gaps "+
			"between lines)", *got.GSingle)
	}

	// ---- insertAtGap
	if got.InsertAt != 5 || got.InsertFirst != "a" ||
		got.InsertStored != "one\n[[card:a]]\n[[card:b]]\ntwo" {
		t.Errorf("two cards at the gap under one: at %d (first %q), stored "+
			"%q; want at 5 (a), one\\n[[card:a]]\\n[[card:b]]\\ntwo",
			got.InsertAt, got.InsertFirst, got.InsertStored)
	}
	if got.ListStored != "- a\n- b\n[[card:x]]\n- c" ||
		got.ListShape != "bullet_list[2] / <card id=x pending=> / "+
			"bullet_list[1]" {
		t.Errorf("a card at a gap inside a list stored %q (%s), want the "+
			"list split round it", got.ListStored, got.ListShape)
	}
	if got.ListFirst == nil || *got.ListFirst != "x" {
		t.Errorf("insertAtGap inside a list answered a position holding "+
			"%v, want the card", got.ListFirst)
	}

	// ---- moveAtomTr
	if got.MoveStored != "a\nb\nc\n[[card:5]]" || !got.MoveSelected {
		t.Errorf("moving the first card to the end stored %q (selected "+
			"%v), want a\\nb\\nc\\n[[card:5]] with the card selected",
			got.MoveStored, got.MoveSelected)
	}
	if got.MoveUndoDepth != 1 || got.MoveUndone != "[[card:5]]\na\nb\nc" {
		t.Errorf("a move made %d undo steps and undid to %q, want 1 step "+
			"back to [[card:5]]\\na\\nb\\nc", got.MoveUndoDepth, got.MoveUndone)
	}
	if got.MoveOwnBefore != nil || got.MoveOwnAfter != nil {
		t.Errorf("a move to the card's own edges = %v / %v, want null for "+
			"both (nothing would move)", got.MoveOwnBefore, got.MoveOwnAfter)
	}
	if got.MoveNotAtom != nil {
		t.Errorf("moveAtomTr from a line of words = %v, want null",
			got.MoveNotAtom)
	}
	if got.MoveIntoList != "- a\n[[card:5]]\n- b\n- c" ||
		got.MoveIntoListShape != "bullet_list[1] / <card id=5 pending=> "+
			"/ bullet_list[2]" {
		t.Errorf("a card moved into a gap inside a list stored %q (%s), "+
			"want the list split round it", got.MoveIntoList,
			got.MoveIntoListShape)
	}
	if got.MoveOnly != nil {
		t.Errorf("moving a card that is the only line = %v, want null",
			got.MoveOnly)
	}
	if got.MoveJoinedShape != "bullet_list[2] / <card id=5 pending=>" ||
		got.MoveJoinedStored != "- a\n- b\n[[card:5]]" {
		t.Errorf("a card moved out from between two bullet lists left %s "+
			"(%q), want one list of two", got.MoveJoinedShape,
			got.MoveJoinedStored)
	}
	if got.MovePending != "paragraph:a / paragraph:b / <card id= pending=p1>" {
		t.Errorf("a pending card moved to the end = %q, want it still "+
			"pending there", got.MovePending)
	}
	if got.MovePendingSet != "paragraph:a / paragraph:b / <card id=9 "+
		"pending=>" {
		t.Errorf("settling after a move = %q, want the card settled where "+
			"it was moved to", got.MovePendingSet)
	}

	// ---- insertPendingAtGap
	if got.PendingShape != "paragraph:one / <card id= pending=q1> / <card "+
		"id= pending=q2> / paragraph:two" || got.PendingIn != 2 {
		t.Errorf("two pending cards dropped under one = %q (%d waiting), "+
			"want both in order and both waiting", got.PendingShape,
			got.PendingIn)
	}
	if got.PendingCaret != 8 {
		t.Errorf("the caret after dropping two cards is at %d, want 8 (the "+
			"start of two)", got.PendingCaret)
	}
	if got.PendingDispatches != 1 {
		t.Errorf("dropping two pending cards took %d document-changing "+
			"transactions, want 1", got.PendingDispatches)
	}
	if got.PendingUndoDepth != 1 ||
		got.PendingUndone != "paragraph:one / paragraph:two" {
		t.Errorf("one drop of two made %d undo steps and undid to %q, want "+
			"1 step taking both out", got.PendingUndoDepth, got.PendingUndone)
	}
	if got.PendingLate != "paragraph:one / paragraph:two" {
		t.Errorf("a card registered after its insert = %q; the case the "+
			"ordering exists for no longer sweeps", got.PendingLate)
	}
}
