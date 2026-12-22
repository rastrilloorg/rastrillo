// drop_node: the pure half of rte-drop.js under plain Node. No stdin; one
// JSON object of named results on stdout, which drop_node_test.go asserts.
//
// Where a drop lands and how a move is built are decided from the document
// alone, so they are tested here on hand-built documents; what a real drag
// does with them is TestEditorAtomsUI's. This file lives at the package root,
// outside the embedded static/, so it never ships in the binary.
import { EditorState, TextSelection, NodeSelection, history, undo, undoDepth } from "./static/prosemirror/prosemirror.js";
import { makeSchema } from "./static/rte-schema.js";
import { pendingPlugin, settleTr, registerPending, pendingIn } from "./static/rte-pending.js";
import { snapToLineGap, insertAtGap, moveAtomTr, insertPendingAtGap } from "./static/rte-drop.js";
import { testCodec } from "./testdata/test-codec.js";

const schema = makeSchema({
  inlineAtoms: {
    tag: { attrs: { name: {} }, text: (n) => n.attrs.name, toDOM: (n) => ["span", { "data-tag": n.attrs.name }] },
  },
  blockAtoms: {
    card: {
      attrs: { id: { default: "" }, pending: { default: "" } },
      text: (n) => n.attrs.id,
      toDOM: (n) => ["div", { "data-card": n.attrs.id }],
    },
  },
});
const subject = makeSchema({ single: true });
const s = schema.nodes;
const p = (...kids) => s.paragraph.create(null, kids.map((k) => (typeof k === "string" ? schema.text(k) : k)).filter((k) => !k.isText || k.text));
const li = (t) => s.list_item.create(null, t ? schema.text(t) : null);
const ul = (...items) => s.bullet_list.create(null, items.map(li));
const card = (id, pending = "") => s.card.create({ id, pending });
const doc = (...kids) => s.doc.create(null, kids);
const stored = (d) => testCodec.toStored(d);

// shape reads a document one top-level node per entry, a card with its attrs.
function shape(d) {
  const out = [];
  d.forEach((n) => {
    if (n.type.name === "card") out.push(`<card id=${n.attrs.id} pending=${n.attrs.pending}>`);
    else if (n.isTextblock) out.push(`${n.type.name}:${n.textContent}`);
    else out.push(`${n.type.name}[${n.childCount}]`);
  });
  return out.join(" / ");
}

// view is a stand-in EditorView over a state: what insertPendingAtGap uses.
function view(d) {
  return {
    state: EditorState.create({ doc: d, plugins: [history({ newGroupDelay: 500 }), pendingPlugin({ attr: "pending" })] }),
    isDestroyed: false,
    dispatch(tr) { this.state = this.state.apply(tr); },
  };
}

const out = { errors: {} };
function section(name, fn) {
  try {
    fn();
  } catch (err) {
    out.errors[name] = String((err && err.stack) || err);
  }
}

section("snap", () => {
  // (a) one / two / three: two is 5..10, its words 6..9.
  const a = doc(p("one"), p("two"), p("three"));
  out.aBefore = snapToLineGap(a, 7, "before");
  out.aAfter = snapToLineGap(a, 7, "after");
  out.aFirstHalf = snapToLineGap(a, 7);
  out.aSecondHalf = snapToLineGap(a, 8);
  // (b) an empty line: 3..5.
  out.bEmpty = snapToLineGap(doc(p("a"), p(), p("b")), 4);
  // (c) a list of three: a 1..4, b 4..7, c 7..10, the list 0..11.
  const c = doc(ul("a", "b", "c"));
  out.cInnerAfter = snapToLineGap(c, 5, "after");
  out.cInnerAfterDepth = c.resolve(out.cInnerAfter).depth;
  out.cInnerBefore = snapToLineGap(c, 5, "before");
  out.cFirstBefore = snapToLineGap(c, 2, "before");
  out.cFirstBeforeDepth = c.resolve(out.cFirstBefore).depth;
  out.cLastAfter = snapToLineGap(c, 8, "after");
  // R8: a position in the hole between two items is the item after it; the
  // hole at the list's end is its last item.
  out.cHoleAfter = snapToLineGap(c, 4, "after");
  out.cEndHoleAfter = snapToLineGap(c, 10, "after");
  // (d) a card at 0.
  out.dCardAfter = snapToLineGap(doc(card("5"), p("x")), 0, "after");
  // (e) an inline tag inside ab{tag}cd: the paragraph 0..7, the tag at 3.
  const e = doc(p("ab", s.tag.create({ name: "n" }), "cd"));
  out.eTagAfter = snapToLineGap(e, 3, "after");
  out.eTagBefore = snapToLineGap(e, 3, "before");
  // (f) the very end.
  out.fEnd = snapToLineGap(doc(p("one"), p("two")), 10);
  // (g) one line.
  out.gSingle = snapToLineGap(subject.nodes.doc.create(null, subject.text("hi")), 1);
});

section("insert", () => {
  const d = doc(p("one"), p("two"));
  const tr = EditorState.create({ doc: d }).tr;
  out.insertAt = insertAtGap(tr, 5, [card("a"), card("b")]);
  out.insertStored = stored(tr.doc);
  out.insertFirst = tr.doc.nodeAt(out.insertAt).attrs.id;
  const l = EditorState.create({ doc: doc(ul("a", "b", "c")) }).tr;
  const at = insertAtGap(l, 7, [card("x")]);
  out.listStored = stored(l.doc);
  out.listShape = shape(l.doc);
  out.listFirst = l.doc.nodeAt(at) ? l.doc.nodeAt(at).attrs.id : null;
});

section("move", () => {
  const state = EditorState.create({ doc: doc(card("5"), p("a"), p("b"), p("c")), plugins: [history()] });
  const tr = moveAtomTr(state, 0, 10);
  const moved = state.apply(tr);
  out.moveStored = stored(moved.doc);
  out.moveSelected = moved.selection instanceof NodeSelection && moved.selection.node.type.name === "card";
  out.moveUndoDepth = undoDepth(moved);
  let back = moved;
  undo(moved, (t) => { back = moved.apply(t); });
  out.moveUndone = stored(back.doc);
  out.moveOwnBefore = moveAtomTr(state, 0, 0);
  out.moveOwnAfter = moveAtomTr(state, 0, 1);
  out.moveNotAtom = moveAtomTr(state, 1, 10);

  const l = EditorState.create({ doc: doc(card("5"), ul("a", "b", "c")) });
  out.moveIntoList = stored(l.apply(moveAtomTr(l, 0, 5)).doc);
  out.moveIntoListShape = shape(l.apply(moveAtomTr(l, 0, 5)).doc);

  out.moveOnly = moveAtomTr(EditorState.create({ doc: doc(card("5")) }), 0, 1);

  // Out from between two lists of one kind: they become one.
  const j = EditorState.create({ doc: doc(ul("a"), card("5"), ul("b")) });
  const joined = j.apply(moveAtomTr(j, 5, 11)).doc;
  out.moveJoinedShape = shape(joined);
  out.moveJoinedStored = stored(joined);

  // A pending card keeps its id through a move and settles where it went.
  const v = view(doc(card("", "p1"), p("a"), p("b")));
  registerPending(v, "p1");
  v.dispatch(moveAtomTr(v.state, 0, 7));
  out.movePending = shape(v.state.doc);
  v.dispatch(settleTr(v.state, "p1", { attrs: { id: "9" } }));
  out.movePendingSettled = shape(v.state.doc);
});

section("pending", () => {
  const v = view(doc(p("one"), p("two")));
  // Counted rather than inferred from history: two inserts dispatched one
  // after the other in the same tick also undo in one step, because history
  // groups adjacent steps. What "one undo step" is meant to pin is that the
  // whole batch is ONE transaction.
  const sent = v.dispatch.bind(v);
  let dispatched = 0;
  v.dispatch = (tr) => {
    if (tr.docChanged) dispatched++;
    sent(tr);
  };
  insertPendingAtGap(v, 5, [{ id: "q1", node: card("", "q1") }, { id: "q2", node: card("", "q2") }]);
  out.pendingDispatches = dispatched;
  v.dispatch = sent;
  out.pendingShape = shape(v.state.doc);
  out.pendingIn = pendingIn(v.state);
  out.pendingCaret = v.state.selection instanceof TextSelection ? v.state.selection.from : -1;
  out.pendingUndoDepth = undoDepth(v.state);
  undo(v.state, (t) => v.dispatch(t));
  out.pendingUndone = shape(v.state.doc);

  // What the ordering prevents: registered after the insert, the insert's own
  // sweep has already taken the cards out.
  const late = view(doc(p("one"), p("two")));
  const tr = late.state.tr;
  insertAtGap(tr, 5, [card("", "q3")]);
  late.dispatch(tr);
  registerPending(late, "q3");
  out.pendingLate = shape(late.state.doc);
});

process.stdout.write(JSON.stringify(out));
