// marks_node: what the Markdown editor shows is what it stores, under plain
// Node. Prints {"docs": n} when every check holds; exits non-zero listing
// each failure.
//
// Markdown cannot spell every arrangement of bold and italic inside one
// word, and the writer then drops a mark (markdown.go's spellInline). The
// editor must drop it from the screen too (rte-editor.js's keptMarks), or the
// person sees formatting the field does not store. Two checks:
//
//   - a property over seeded random documents dense in marks inside words:
//     with keptMarks' fix applied, reading the stored value back gives the
//     same lines and words, and every character that is not whitespace
//     carries the same bold, italic and link (the writer moves marks off a
//     mark's edge spaces, which shows as nothing and is not compared);
//   - keptMarks in an editor state: a change that leaves an unspellable mark
//     loses it in the same transaction, the selection stays, and one undo
//     takes back both.
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import { EditorState, Plugin, TextSelection, Transform, history, undo } from "./static/prosemirror/prosemirror.js";
import { fieldSetup } from "./static/rte-field.js";
import * as editor from "./static/rte-editor.js";
import "./testdata/test-atom.js";

const failures = [];
const fail = (what) => failures.push(what);

// mulberry32: a small seeded generator, so a failure can be run again.
function rng(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Mostly word characters, so marks land inside words where only `*` can
// spell them, with Markdown's own punctuation among them.
const ALPHABET = ["a", "b", "9", "é", "a", "b", "9", "é", " ", ".", "*", "_", "#", "-", "[", "]", "\\", "`", "!", "<"];
const KINDS = ["paragraph", "paragraph", "heading", "subheading", "bullet", "number"];
const LIST = { bullet: "bullet_list", number: "ordered_list" };

const setups = {
  lines: fieldSetup({ format: "markdown", atoms: ["tag"] }),
  single: fieldSetup({ format: "markdown", single: true, atoms: ["tag"] }),
};

// randomLine is one line's inline nodes: 1 to 6 runs of 1 to 3 characters
// with random marks, an atom now and then, and no whitespace at either end
// (a stored line has none to give back).
function randomLine(schema, next) {
  const { bold, italic, link } = schema.marks;
  const pieces = [];
  const n = 1 + Math.floor(next() * 6);
  for (let i = 0; i < n; i++) {
    const marks = [];
    if (next() < 0.15) marks.push(link.create({ href: "https://example.com" }));
    if (next() < 0.5) marks.push(bold.create());
    if (next() < 0.5) marks.push(italic.create());
    if (next() < 0.1) {
      pieces.push(schema.nodes.tag.create({ id: "7", text: "seven" }, null, marks));
      continue;
    }
    let text = "";
    const len = 1 + Math.floor(next() * 3);
    for (let j = 0; j < len; j++) text += ALPHABET[Math.floor(next() * ALPHABET.length)];
    pieces.push({ text, marks });
  }
  // Trim the line's ends, then build: text pieces merge with their
  // neighbours when the schema makes the fragment.
  const isText = (p) => p.text !== undefined;
  while (pieces.length && isText(pieces[0]) && !(pieces[0].text = pieces[0].text.replace(/^ +/, ""))) pieces.shift();
  while (pieces.length && isText(pieces[pieces.length - 1]) && !(pieces[pieces.length - 1].text = pieces[pieces.length - 1].text.replace(/ +$/, ""))) pieces.pop();
  if (!pieces.length) pieces.push({ text: "a", marks: [] });
  return pieces.map((p) => (isText(p) ? schema.text(p.text, p.marks) : p));
}

function randomDoc(schema, single, next) {
  if (single) return schema.nodes.doc.create(null, randomLine(schema, next));
  const nodes = [];
  const lines = 1 + Math.floor(next() * 4);
  for (let i = 0; i < lines; i++) {
    const kind = KINDS[Math.floor(next() * KINDS.length)];
    const content = randomLine(schema, next);
    if (LIST[kind]) {
      const last = nodes[nodes.length - 1];
      const item = schema.nodes.list_item.create(null, content);
      // Consecutive items of one kind are one list, as the editor keeps them.
      if (last && last.type.name === LIST[kind]) nodes[nodes.length - 1] = last.copy(last.content.addToEnd(item));
      else nodes.push(schema.nodes[LIST[kind]].create(null, [item]));
    } else {
      nodes.push(schema.nodes[kind].create(null, content));
    }
  }
  return schema.nodes.doc.create(null, nodes);
}

// shown is a document as its lines, each a list of characters (an atom is
// one) with the marks it carries.
function shown(doc) {
  const lines = [];
  const line = (node, kind) => {
    const chars = [];
    node.forEach((child) => {
      const marks = (name) => child.marks.find((m) => m.type.name === name);
      const m = { bold: !!marks("bold"), italic: !!marks("italic"), href: marks("link") ? marks("link").attrs.href : "" };
      if (child.isText) for (const ch of child.text) chars.push({ ch, ...m });
      else chars.push({ ch: `<${child.type.name}>`, ...m });
    });
    lines.push({ kind, chars });
  };
  if (doc.type.inlineContent) line(doc, "single");
  else doc.descendants((node, _pos, parent) => (node.isTextblock ? (line(node, parent === doc ? node.type.name : parent.type.name), false) : true));
  return lines;
}

const describe = (doc) => JSON.stringify(shown(doc).map((l) => l.kind + ":" + l.chars.map((c) => (c.bold ? "B" : "") + (c.italic ? "I" : "") + (c.href ? "L" : "") + c.ch).join("|")));

// fixed is doc with keptMarks' fix applied, or doc itself for a codec that
// has none (which every codec had before keptMarks existed).
function fixed(doc, codec) {
  if (!codec.unkept) return doc;
  const tr = new Transform(doc);
  for (const { from, to, mark } of codec.unkept(doc)) tr.removeMark(from, to, doc.type.schema.marks[mark]);
  return tr.doc;
}

const SPACE = " \t\n\f\r";

let docs = 0;
const next = rng(0x6d6b);
for (let i = 0; i < 20000; i++) {
  const single = next() < 0.2;
  const { schema, codec } = single ? setups.single : setups.lines;
  const doc = fixed(randomDoc(schema, single, next), codec);
  const stored = codec.toStored(doc);
  const back = codec.toDoc(schema, stored);
  docs++;
  const a = shown(doc);
  const b = shown(back);
  const bad = a.length !== b.length || a.some((l, n) => {
    const m = b[n];
    if (l.kind !== m.kind || l.chars.length !== m.chars.length) return true;
    return l.chars.some((c, k) => {
      const d = m.chars[k];
      if (c.ch !== d.ch) return true;
      if (SPACE.includes(c.ch)) return false;
      return c.bold !== d.bold || c.italic !== d.italic || c.href !== d.href;
    });
  });
  if (bad) {
    fail(`random doc ${i}: the editor shows ${describe(doc)}\n  stored ${JSON.stringify(stored)}\n  which reads back as ${describe(back)}`);
    if (failures.length >= 5) break;
  }
}

// keptMarks in an editor state. Without it (the editor before it existed)
// it stands in as a plugin that does nothing, and the checks say what shows.
const keptMarks = editor.keptMarks || (() => new Plugin({}));
{
  const { schema, codec } = setups.lines;
  const { bold, italic } = schema.marks;
  const t = (text, ...marks) => schema.text(text, marks.map((m) => m.create()));
  // x a9b9abéa: italic on x, bold on a9b9. Spellable as it stands.
  const doc = schema.nodes.doc.create(null, [schema.nodes.paragraph.create(null, [
    t("x", italic), t(" "), t("a9b9", bold), t("abéa"),
  ])]);
  let state = EditorState.create({ schema, doc, plugins: [history(), keptMarks(codec)] });
  // Italic on "9abé" leaves bold a9b, bold italic 9, italic abé: no
  // spelling reads that back, so the writer drops the line's italic, and
  // the screen must follow, x included.
  const sel = TextSelection.create(state.doc, 6, 10);
  state = state.apply(state.tr.setSelection(sel));
  state = state.apply(state.tr.addMark(6, 10, italic.create()));
  const after = describe(state.doc);
  const plain = '["paragraph:x| |Ba|B9|Bb|B9|a|b|é|a"]';
  if (after !== plain) fail(`keptMarks: after italic on 9abé the editor shows ${after}, want ${plain} (stores ${JSON.stringify(codec.toStored(state.doc))})`);
  if (state.selection.from !== 6 || state.selection.to !== 10) fail(`keptMarks moved the selection to ${state.selection.from}-${state.selection.to}, want 6-10`);
  let undone = null;
  undo(state, (tr) => { undone = state.apply(tr); });
  if (!undone || describe(undone.doc) !== describe(doc)) fail(`keptMarks: one undo gives ${undone && describe(undone.doc)}, want the document before the change, ${describe(doc)}`);

  // Bold a9é with italic on a and é is spellable (***a*****9*****é***),
  // so the italic stays.
  let s2 = EditorState.create({
    schema,
    doc: schema.nodes.doc.create(null, [schema.nodes.paragraph.create(null, [t("a9é", bold)])]),
    plugins: [history(), keptMarks(codec)],
  });
  s2 = s2.apply(s2.tr.addMark(1, 2, italic.create()).addMark(3, 4, italic.create()));
  const kept = '["paragraph:BIa|B9|BIé"]';
  if (describe(s2.doc) !== kept) fail(`keptMarks: bold a9é with italic a and é shows ${describe(s2.doc)}, want ${kept}`);
  if (codec.toStored(s2.doc) !== "***a*****9*****é***") fail(`bold a9é with italic a and é stores ${JSON.stringify(codec.toStored(s2.doc))}`);
}

if (failures.length) {
  process.stderr.write(failures.join("\n") + "\n");
  process.exit(1);
}
process.stdout.write(JSON.stringify({ docs }));
