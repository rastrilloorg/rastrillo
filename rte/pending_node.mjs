// pending_node: rte-pending.js and the pure half of rte-upload.js under plain
// Node. No stdin; one JSON object of named results on stdout, which
// pending_node_test.go asserts.
//
// The editor here is a stand-in view — a state and a dispatch that applies to
// it — because everything the pending plugin decides, it decides from the
// state and its transactions. This file lives at the package root, outside the
// embedded static/, so it never ships in the binary.
import { EditorState, TextSelection, history, undo, redo, closeHistory } from "./static/prosemirror/prosemirror.js";
import { makeSchema } from "./static/rte-schema.js";
import { insertAtom, insertedAtomPos } from "./static/rte-commands.js";
import { pendingPlugin, settleTr, registerPending, awaitAtom, markPending, pendingIn } from "./static/rte-pending.js";
import { fileFromDataURI, clipboardFiles } from "./static/rte-upload.js";

const schema = makeSchema({
  inlineAtoms: {
    tag: { attrs: { name: {} }, text: (n) => n.attrs.name, toDOM: (n) => ["span", { "data-tag": n.attrs.name }] },
  },
  blockAtoms: {
    card: {
      attrs: { id: { default: "" }, note: { default: "" }, pending: { default: "" } },
      text: (n) => n.attrs.id,
      toDOM: (n) => ["div", { "data-card": n.attrs.id }],
    },
  },
});
const s = schema.nodes;
const p = (t) => s.paragraph.create(null, t ? schema.text(t) : null);
const doc = (...kids) => s.doc.create(null, kids);

// shape reads a document one line per line; a card reads as its attrs.
function shape(d) {
  const out = [];
  d.forEach((n) => {
    if (n.isTextblock) out.push(`${n.type.name}:${n.textContent}`);
    else if (n.type.name === "card") out.push(`<card id=${n.attrs.id} note=${n.attrs.note} pending=${n.attrs.pending}>`);
    else out.push(`<${n.type.name}>`);
  });
  return out.join(" / ");
}

// view is a stand-in EditorView over a state: what the plugin's API uses.
function view(d, selection) {
  const state = EditorState.create({
    doc: d,
    selection: selection ? TextSelection.create(d, selection) : undefined,
    plugins: [history({ newGroupDelay: 500 }), pendingPlugin({ attr: "pending" })],
  });
  return {
    state,
    isDestroyed: false,
    dispatch(tr) { this.state = this.state.apply(tr); },
  };
}

function cardPos(state) {
  let at = -1;
  state.doc.forEach((n, off) => { if (at < 0 && n.type.name === "card") at = off; });
  return at;
}

const out = { errors: {} };
function section(name, fn) {
  try {
    fn();
  } catch (err) {
    out.errors[name] = String((err && err.stack) || err);
  }
}

// A 1×1 PNG.
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";

section("upload", () => {
  const f = fileFromDataURI("data:image/png;base64," + PNG);
  out.dataFile = f ? { type: f.type, size: f.size, name: f.name } : null;
  out.dataFileWant = Buffer.from(PNG, "base64").length;
  out.dataPlain = fileFromDataURI("just words");
  out.dataNotImage = fileFromDataURI("data:text/plain;base64,aGk=");
  out.dataBroken = fileFromDataURI("data:image/png;base64,@@@@");
  out.clipboard = clipboardFiles({ files: [{ type: "image/png", name: "a.png" }, { type: "text/plain", name: "b.txt" }] }).map((x) => x.name);
  out.clipboardThrows = clipboardFiles({ get files() { throw new Error("no"); } });
});

// (a) settle finds the card wherever typing moved it, and stays out of history.
section("a", () => {
  const v = view(doc(p("ab"), p("cd")), 3);
  registerPending(v, "p1");
  insertAtom("card", { pending: "p1" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr));
  out.aInserted = shape(v.state.doc);
  v.dispatch(v.state.tr.insertText("X", 1));
  const tr = settleTr(v.state, "p1", { attrs: { id: "9" } });
  out.aHistoryMeta = tr.getMeta("addToHistory");
  v.dispatch(tr);
  out.aSettled = shape(v.state.doc);
});

// (b) removed; (c) kept.
section("bc", () => {
  const v = view(doc(p("ab"), p("cd")), 3);
  registerPending(v, "p1");
  insertAtom("card", { pending: "p1" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr));
  out.bRemoved = shape(v.state.apply(settleTr(v.state, "p1", { removed: true })).doc);
  out.cKept = shape(v.state.apply(settleTr(v.state, "p1", { kept: true })).doc);
});

// (d) two atoms carrying one id (a copy) both settle; (e) an unknown id is null.
section("de", () => {
  const v = view(doc(s.card.create({ pending: "p2" }), p("x"), s.card.create({ pending: "p2" })));
  out.dBoth = shape(v.state.apply(settleTr(v.state, "p2", { attrs: { id: "9" } })).doc);
  out.eUnknown = settleTr(v.state, "nobody", { removed: true });
});

// (f) history: undo takes back the insert in one step; redo brings back the
// SETTLED atom, not a pending one.
section("f", () => {
  const v = view(doc(p("ab"), p("cd")), 3);
  const handle = registerPending(v, "p3");
  insertAtom("card", { pending: "p3" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr));
  out.fSettleAnswer = handle.settle({ attrs: { id: "9" } });
  out.fSettled = shape(v.state.doc);
  undo(v.state, (tr) => v.dispatch(tr));
  out.fUndone = shape(v.state.doc);
  redo(v.state, (tr) => v.dispatch(tr));
  out.fRedone = shape(v.state.doc);
});

// (f2) the undo comes while the work is still running. The upload then finds
// nothing to settle, and the redo that brings the card back brings back the
// PENDING card it took away. Only the remembered outcome can finish it.
section("f2", () => {
  const v = view(doc(p("ab"), p("cd")), 3);
  const handle = registerPending(v, "p4");
  insertAtom("card", { pending: "p4" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr));
  undo(v.state, (tr) => v.dispatch(tr));
  out.f2SettleAnswer = handle.settle({ attrs: { id: "9" } });
  redo(v.state, (tr) => v.dispatch(tr));
  out.f2Redone = shape(v.state.doc);
});

// (g) an atom whose id was never registered is swept straight out.
section("g", () => {
  const v = view(doc(p("ab")), 3);
  insertAtom("card", { pending: "stray" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr));
  out.gStray = shape(v.state.doc);
});

// Q1: an atom inserted in the same tick its id is registered survives the
// sweep that runs on its own insert.
section("q1", () => {
  const v = view(doc(p("ab")), 3);
  awaitAtom(v, "p5", new Promise(() => {}), {
    insert: () => insertAtom("card", { pending: "p5" }, { ownLine: true })(v.state, (tr) => v.dispatch(tr)),
  });
  out.q1Inserted = shape(v.state.doc);
  out.q1PendingIn = pendingIn(v.state);
});

// (h) an edit made to another attr while the work ran is undone on its own:
// settling never becomes something that edit's undo can put a stale value
// back over, or lose track of.
section("h", () => {
  const v = view(doc(p("ab")), 3);
  const handle = registerPending(v, "p6");
  insertAtom("card", { pending: "p6" }, { ownLine: true })(v.state, (tr) => v.dispatch(closeHistory(tr)));
  v.dispatch(closeHistory(v.state.tr.setNodeAttribute(cardPos(v.state), "note", "hello")));
  handle.settle({ attrs: { id: "9" } });
  out.hBeforeUndo = shape(v.state.doc);
  undo(v.state, (tr) => v.dispatch(tr));
  out.hAfterUndo = shape(v.state.doc);
});

// markPending puts the id on an atom already there, out of history; a failure
// that keeps the atom clears it again and changes nothing else.
section("mark", () => {
  const v = view(doc(p("ab"), s.card.create({ id: "old" })));
  const handle = registerPending(v, "p8");
  markPending(v, cardPos(v.state), "p8");
  out.markPending = shape(v.state.doc);
  out.markUndoable = undo(v.state, null);
  handle.settle({ kept: true });
  out.markKept = shape(v.state.doc);
});

// insertedAtomPos, for an inline atom and for a card that splits a line.
section("inserted", () => {
  const d = doc(p("abcd"));
  let tagAt = null, tagName = "";
  insertAtom("tag", { name: "n" })(EditorState.create({ doc: d, selection: TextSelection.create(d, 3) }), (tr) => {
    tagAt = insertedAtomPos(tr);
    tagName = tagAt === null ? "" : tr.doc.nodeAt(tagAt).type.name;
  });
  let cardAt = null, cardName = "";
  insertAtom("card", { id: "7" }, { ownLine: true })(EditorState.create({ doc: d, selection: TextSelection.create(d, 3) }), (tr) => {
    cardAt = insertedAtomPos(tr);
    cardName = cardAt === null ? "" : tr.doc.nodeAt(cardAt).type.name;
  });
  out.inserted = { tagAt, tagName, cardAt, cardName };
});

process.stdout.write(JSON.stringify(out));
