// schema_node: the schema pieces and commands under plain Node. No stdin; one
// JSON object of named results on stdout, which schema_node_test.go asserts.
//
// Documents here are built by hand and commands run against EditorState
// directly, with no view: everything a command decides, it decides from the
// state, which is what lets this run without a DOM.
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import {
  EditorState, TextSelection, NodeSelection, AllSelection, baseKeymap,
} from "./static/prosemirror/prosemirror.js";
import { makeSchema } from "./static/rte-schema.js";
import { fieldSetup, registerAtom } from "./static/rte-field.js";
import {
  setLineKind, toggleMarkCmd, insertAtom, isLineKindActive, isMarkActive,
  selectPictureBackward, backspaceOutOfList, exitEmptyListItem, exitHeadingAtEnd,
} from "./static/rte-commands.js";
import { plainTextOf } from "./static/rte-editor.js";

const schema = makeSchema({
  inlineAtoms: {
    tag: { attrs: { name: {} }, text: (n) => n.attrs.name, toDOM: (n) => ["span", { "data-tag": n.attrs.name }] },
  },
  blockAtoms: {
    card: { attrs: { id: {} }, text: (n) => n.attrs.id, toDOM: (n) => ["div", { "data-card": n.attrs.id }] },
  },
});
const single = makeSchema({ single: true });
const s = schema.nodes;
const p = (t) => s.paragraph.create(null, t ? schema.text(t) : null);
const doc = (...kids) => s.doc.create(null, kids);

// shape reads a document as one line per line: kind, then words, atoms by name.
function shape(d) {
  const out = [];
  const words = (n) => {
    let t = "";
    n.forEach((c) => { t += c.isText ? c.text : `<${c.type.name}>`; });
    return t;
  };
  d.forEach((n) => {
    if (n.type.name.endsWith("_list")) {
      const items = [];
      n.forEach((it) => items.push(words(it)));
      out.push(`${n.type.name}[${items.join("|")}]`);
    } else if (n.isTextblock) {
      out.push(`${n.type.name}:${words(n)}`);
    } else {
      out.push(`<${n.type.name}>`);
    }
  });
  return out.join(" / ");
}

// run applies a command for real and returns the new state.
function run(state, cmd) {
  let next = state;
  const ok = cmd(state, (tr) => { next = state.apply(tr); });
  return { ok, state: next };
}

const out = { errors: {} };

// section runs one case, so a case that throws is reported by name and the
// cases after it still run.
function section(name, fn) {
  try {
    fn();
  } catch (err) {
    out.errors[name] = String((err && err.stack) || err);
  }
}

// (a) marks nest in schema order whatever order they were added in.
section("a", () => {
  const text = schema.text("x", [schema.marks.italic.create(), schema.marks.bold.create(), schema.marks.link.create({ href: "h" })]);
  out.markOrder = text.marks.map((m) => m.type.name);
});

// (b) bullet over three lines makes one list of three; again takes it off.
section("b", () => {
  const d = doc(p("one"), p("two"), p("three"));
  let st = EditorState.create({ doc: d, selection: TextSelection.create(d, 2, d.content.size - 2) });
  const once = run(st, setLineKind("bullet"));
  out.bulletOn = shape(once.state.doc);
  out.bulletActive = isLineKindActive(once.state, "bullet");
  const twice = run(once.state, setLineKind("bullet"));
  out.bulletOff = shape(twice.state.doc);
});

// (c) heading on the middle item of a list splits the list around it.
section("c", () => {
  const list = s.bullet_list.create(null, ["a", "b", "c"].map((t) => s.list_item.create(null, schema.text(t))));
  const d = doc(list);
  // Inside "b": list(0) item a (1..4) item b starts at 4, its words at 5.
  const st = EditorState.create({ doc: d, selection: TextSelection.create(d, 6) });
  const r = run(st, setLineKind("heading"));
  out.headingInList = shape(r.state.doc);
  out.headingInListCaret = r.state.selection.$from.parent.type.name;
});

// (d) every command asked with no dispatch answers, and changes nothing.
section("d", () => {
  const d = doc(p("hello"), s.bullet_list.create(null, [s.list_item.create()]), s.heading.create(null, schema.text("H")));
  const states = [
    EditorState.create({ doc: d, selection: TextSelection.create(d, 3) }),
    EditorState.create({ doc: d, selection: TextSelection.create(d, 1, 6) }),
    EditorState.create({ doc: d, selection: TextSelection.create(d, 9) }), // empty list item
    EditorState.create({ doc: d, selection: TextSelection.create(d, d.content.size - 1) }), // end of heading
  ];
  const commands = {
    "setLineKind(paragraph)": setLineKind("paragraph"),
    "setLineKind(heading)": setLineKind("heading"),
    "setLineKind(subheading)": setLineKind("subheading"),
    "setLineKind(bullet)": setLineKind("bullet"),
    "setLineKind(number)": setLineKind("number"),
    "toggleMarkCmd(bold)": toggleMarkCmd("bold"),
    "toggleMarkCmd(italic)": toggleMarkCmd("italic"),
    "insertAtom(tag)": insertAtom("tag", { name: "n" }),
    "insertAtom(card)": insertAtom("card", { id: "1" }, { ownLine: true }),
    selectPictureBackward,
    backspaceOutOfList,
    exitEmptyListItem,
    exitHeadingAtEnd,
  };
  out.dryRun = [];
  for (const [name, cmd] of Object.entries(commands)) {
    states.forEach((st, i) => {
      let answer, error = "";
      try {
        answer = cmd(st, undefined);
      } catch (err) {
        error = String(err && err.message || err);
      }
      out.dryRun.push({ name: `${name} #${i}`, boolean: typeof answer === "boolean", error, unchanged: st.doc.eq(d) });
    });
  }
  // And the dry answer is the real one: a command that says it can run does.
  out.dryAgrees = [];
  for (const [name, cmd] of Object.entries(commands)) {
    states.forEach((st, i) => {
      try {
        const dry = cmd(st, undefined);
        const wet = run(st, cmd).ok;
        if (dry !== wet) out.dryAgrees.push(`${name} #${i}: dry ${dry}, real ${wet}`);
      } catch (err) {
        out.dryAgrees.push(`${name} #${i}: threw ${err && err.message}`);
      }
    });
  }
});

// (e) a block atom mid-line splits the line around it; the caret follows it.
section("e", () => {
  const d = doc(p("abcd"));
  const st = EditorState.create({ doc: d, selection: TextSelection.create(d, 3) });
  const r = run(st, insertAtom("card", { id: "7" }, { ownLine: true }));
  out.cardMidLine = shape(r.state.doc);
  out.cardCaret = r.state.selection.$from.parent.textContent + "@" + r.state.selection.$from.parentOffset;
  const atEnd = EditorState.create({ doc: d, selection: TextSelection.create(d, 5) });
  out.cardAtEnd = shape(run(atEnd, insertAtom("card", { id: "7" }, { ownLine: true })).state.doc);
  const tag = run(EditorState.create({ doc: d, selection: TextSelection.create(d, 3) }), insertAtom("tag", { name: "n" }));
  out.tagMidLine = shape(tag.state.doc);
});

// App commands can run on a selection without going through the file picker.
section("insert beside a picture", () => {
  registerAtom("card", { block: true });
  registerAtom("tag", {});
  const { schema } = fieldSetup({ format: "html", pictures: true, atoms: ["card", "tag"] });
  const { doc, paragraph, picture } = schema.nodes;
  const line = paragraph.create(null, schema.text("abc"));
  const saved = picture.create({ ref: "saved", text: "Pier" });
  const body = doc.create(null, [line, saved, line]);
  const start = line.nodeSize;
  const command = insertAtom("card", { text: "new" }, { ownLine: true });
  out.pictureSelections = [];
  for (const selection of [
    NodeSelection.create(body, start),
    TextSelection.create(body, 2, body.content.size - 2),
    new AllSelection(body),
  ]) {
    const state = EditorState.create({ doc: body, selection });
    const added = run(state, command).state.doc;
    const tag = insertAtom("tag", { text: "new" });
    out.pictureSelections.push({
      selection: selection.toJSON().type,
      shape: shape(added),
      saved: added.maybeChild(1)?.eq(saved) ?? false,
      refusedInline: !tag(state) && !run(state, tag).ok,
    });
  }
  const words = EditorState.create({ doc: body, selection: TextSelection.create(body, 1, 3) });
  out.replacedWords = shape(run(words, command).state.doc);
  const card = schema.nodes.card.create({ text: "old" });
  const app = EditorState.create({ doc: doc.create(null, [card, line]) });
  const replaced = run(app, command).state.doc;
  out.replacedCard = shape(replaced) + " " + replaced.firstChild.attrs.text;
});

// The list handles the first Backspace. Its former item may now be
// an empty paragraph, which the picture command must leave alone.
section("Backspace after leaving a list below a picture", () => {
  const { schema } = fieldSetup({ format: "html", pictures: true });
  const { doc, picture, ordered_list, list_item } = schema.nodes;
  const saved = picture.create({ ref: "saved", text: "Pier" });
  const one = list_item.create(null, schema.text("one"));
  const two = list_item.create(null, schema.text("two"));
  function leave(first, offset) {
    const body = doc.create(null, [saved, ordered_list.create(null, [first, two])]);
    const pos = saved.nodeSize + 2 + offset;
    const state = EditorState.create({ doc: body, selection: TextSelection.create(body, pos) });
    const lifted = run(state, backspaceOutOfList).state;
    const dry = selectPictureBackward(lifted);
    const next = run(lifted, selectPictureBackward);
    if (dry !== next.ok) out.dryAgrees.push("selectPictureBackward at " + pos);
    const after = next.ok ? next.state : run(lifted, baseKeymap.Backspace).state;
    return [shape(after.doc), after.selection.node?.attrs.ref || ""];
  }
  out.afterList = [leave(one, 0), leave(list_item.create(), 0), leave(one, one.nodeSize)];
});

// (f) a list item cannot hold a list.
section("f", () => {
  // The inner item is empty, so the only thing check() can object to is the
  // list itself.
  const inner = s.bullet_list.create(null, [s.list_item.create()]);
  try {
    s.list_item.create(null, [inner]).check();
    out.nestedList = "accepted";
  } catch {
    out.nestedList = "refused";
  }
});

// A8: Backspace at the start of an item, and Enter on an empty one, leave the
// list — splitting it around the line.
section("a8", () => {
  const list = s.bullet_list.create(null, ["a", "b", "c"].map((t) => s.list_item.create(null, schema.text(t))));
  const d = doc(list);
  const st = EditorState.create({ doc: d, selection: TextSelection.create(d, 5) }); // start of "b"
  out.backspaceOut = shape(run(st, backspaceOutOfList).state.doc);
  const mid = EditorState.create({ doc: d, selection: TextSelection.create(d, 6) });
  out.backspaceMid = run(mid, backspaceOutOfList).ok;

  const withEmpty = doc(s.bullet_list.create(null, [s.list_item.create(null, schema.text("a")), s.list_item.create()]));
  const e = EditorState.create({ doc: withEmpty, selection: TextSelection.create(withEmpty, 5) });
  out.enterEmptyItem = shape(run(e, exitEmptyListItem).state.doc);

  const h = doc(s.heading.create(null, schema.text("Title")));
  const he = EditorState.create({ doc: h, selection: TextSelection.create(h, 6) });
  const hr = run(he, exitHeadingAtEnd);
  out.enterHeadingEnd = shape(hr.state.doc) + " caret in " + hr.state.selection.$from.parent.type.name;
});

// Marks: a bold toggle at a caret is stored for the next word; single has none.
section("marks", () => {
  const d = doc(p("ab"));
  const st = EditorState.create({ doc: d, selection: TextSelection.create(d, 2) });
  out.boldStored = isMarkActive(run(st, toggleMarkCmd("bold")).state, "bold");
  const sd = single.nodes.doc.create(null, single.text("x"));
  const ss = EditorState.create({ doc: sd });
  out.singleBold = toggleMarkCmd("bold")(ss, undefined);
  out.singleHeading = setLineKind("heading")(ss, undefined);
  out.singleMarks = Object.keys(single.marks);
  out.selectCard = NodeSelection.create(doc(s.card.create({ id: "1" })), 0).node.type.name;
});

// Plain text out: one line per line joined by one newline, an empty line kept,
// every list item its own line, atoms as their text — or as atomText says.
section("plain", () => {
  const d = doc(
    p("a"),
    p(""),
    s.bullet_list.create(null, [s.list_item.create(null, schema.text("b")), s.list_item.create(null, schema.text("c"))]),
    s.card.create({ id: "7" }),
    s.paragraph.create(null, [schema.text("x"), s.tag.create({ name: "n" })]),
  );
  out.plainText = plainTextOf(d.content);
  out.plainTextOverride = plainTextOf(d.content, () => "LABEL");
  out.plainTextFallsBack = plainTextOf(d.content, (n) => (n.type.name === "tag" ? null : "CARD"));
  // Words from inside one line are a line of their own.
  out.plainTextInline = plainTextOf(d.slice(1, 2).content) + "|" + plainTextOf(d.lastChild.content);
});

process.stdout.write(JSON.stringify(out));
