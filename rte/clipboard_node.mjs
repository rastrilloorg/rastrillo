// clipboard_node: what a copy out of the editor puts on the clipboard as
// HTML, under plain Node. No stdin; one JSON object of named results on stdout,
// which clipboard_node_test.go asserts.
//
// ProseMirror's serializer only ever asks a document for createElement,
// createTextNode and createDocumentFragment, and the unfolding a paste does
// only walks and moves nodes, so the small tree below is enough to run both.
// It is TEST-ONLY and not taken on faith: the first app's browser test makes a
// real copy in a real Chrome and pastes it back.
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import { DOMSerializer } from "./static/prosemirror/prosemirror.js";
import { makeSchema } from "./static/rte-schema.js";
import { clipboardSerializer, unfoldClipboard } from "./static/rte-clipboard.js";

// ---- a tree just big enough -------------------------------------------------
class FakeNode {
  constructor(doc, nodeType, nodeName) {
    this.ownerDocument = doc;
    this.nodeType = nodeType;
    this.nodeName = nodeName;
    this.childNodes = [];
    this.parentNode = null;
    this.attributes = [];
    this.nodeValue = null;
  }
  get firstChild() { return this.childNodes[0] || null; }
  get nextSibling() {
    if (!this.parentNode) return null;
    const kids = this.parentNode.childNodes;
    return kids[kids.indexOf(this) + 1] || null;
  }
  appendChild(child) {
    if (child.nodeType === 11) {
      for (const c of [...child.childNodes]) this.appendChild(c);
      return child;
    }
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }
  insertBefore(child, ref) {
    if (!ref) return this.appendChild(child);
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.childNodes.splice(this.childNodes.indexOf(ref), 0, child);
    return child;
  }
  removeChild(child) {
    this.childNodes.splice(this.childNodes.indexOf(child), 1);
    child.parentNode = null;
    return child;
  }
  setAttribute(name, value) {
    const a = this.attributes.find((x) => x.name === name);
    if (a) a.value = String(value);
    else this.attributes.push({ name, value: String(value) });
  }
  getAttribute(name) {
    const a = this.attributes.find((x) => x.name === name);
    return a ? a.value : null;
  }
  hasAttribute(name) { return this.getAttribute(name) !== null; }
  removeAttribute(name) { this.attributes = this.attributes.filter((x) => x.name !== name); }
}

const fakeDoc = {
  createElement: (tag) => new FakeNode(fakeDoc, 1, tag.toUpperCase()),
  createTextNode: (text) => {
    const n = new FakeNode(fakeDoc, 3, "#text");
    n.nodeValue = text;
    return n;
  },
  createDocumentFragment: () => new FakeNode(fakeDoc, 11, "#document-fragment"),
};

const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const inner = (node) => node.childNodes.map(html).join("");
function html(node) {
  if (node.nodeType === 3) return esc(node.nodeValue);
  const kids = inner(node);
  if (node.nodeType !== 1) return kids;
  const tag = node.nodeName.toLowerCase();
  const attrs = node.attributes.map((a) => ` ${a.name}="${esc(a.value).replace(/"/g, "&quot;")}"`).join("");
  return tag === "br" ? `<br${attrs}>` : `<${tag}${attrs}>${kids}</${tag}>`;
}

// ---- documents ---------------------------------------------------------------
const schema = makeSchema({
  inlineAtoms: {
    tag: { attrs: { name: {} }, text: (n) => n.attrs.name, toDOM: (n) => ["span", { "data-tag": n.attrs.name }, n.attrs.name] },
  },
  blockAtoms: {
    card: { attrs: { id: {} }, text: (n) => n.attrs.id, toDOM: (n) => ["div", { "data-card": n.attrs.id }, n.attrs.id] },
    // The shape the first app's blocks really have: an INLINE element standing
    // for a whole line, which a foreign app runs into its neighbours unless
    // the copy puts it in a paragraph-level element of its own.
    block: { attrs: { path: {} }, text: (n) => n.attrs.path, toDOM: (n) => ["span", { "data-block": n.attrs.path }, n.attrs.path] },
  },
});
const s = schema.nodes;
const bold = schema.marks.bold.create();
const p = (...kids) => s.paragraph.create(null, kids.map((k) => (typeof k === "string" ? schema.text(k) : k)));
const doc = (...kids) => s.doc.create(null, kids);
const tag = (name) => s.tag.create({ name });
const card = (id) => s.card.create({ id });
const li = (t) => s.list_item.create(null, schema.text(t));
const block = (path) => s.block.create({ path });
const labels = (n) => (n.type.name === "tag" ? `Label ${n.attrs.name}`
  : n.type.name === "card" ? `Card ${n.attrs.id}`
    : n.type.name === "block" ? `Block ${n.attrs.path}` : null);

const out = { errors: {} };
function section(name, fn) {
  try {
    fn();
  } catch (e) {
    out.errors[name] = e.stack || String(e);
  }
}

const copied = (d, atomText = labels) => {
  const wrap = fakeDoc.createElement("div");
  wrap.appendChild(clipboardSerializer(d.type.schema, atomText).serializeFragment(d.content, { document: fakeDoc }));
  return wrap;
};

// A one-line field (a subject): its document is words and chips directly.
const singleSchema = makeSchema({
  single: true,
  inlineAtoms: {
    tag: { attrs: { name: {} }, text: (n) => n.attrs.name, toDOM: (n) => ["span", { "data-tag": n.attrs.name }, n.attrs.name] },
  },
});
const subject = singleSchema.nodes.doc.create(null, [
  singleSchema.text("Hello "), singleSchema.nodes.tag.create({ name: "person" }), singleSchema.text(" welcome"),
]);
const chipLine = doc(p("Hello ", tag("person"), " welcome"));

// The message a copy into Google Docs lost the shape of: lines, blank lines,
// a bold word, and two chips each on a line of their own.
const message = doc(
  p("one"), p(), p("two"), p("three"), p(),
  p("This is so much ", schema.text("better", [bold])),
  p(tag("person")), p(), p(tag("ticket")),
);

section("message", () => {
  out.message = inner(copied(message));
});

// Everything else a line can be.
const kinds = doc(
  p(), p("lead"),
  s.heading.create(null, schema.text("Title")), p(), p("after heading"),
  s.bullet_list.create(null, [li("a"), li("b")]),
  p("x"), card("7"), p("y"), p(), card("8"),
  p("z"), p(), p(), p("w"), p(),
);
section("kinds", () => {
  out.kinds = inner(copied(kinds));
});

// Words with a chip between them are one line, in a subject and in a body.
section("inline", () => {
  out.subject = inner(copied(subject));
  out.chipLine = inner(copied(chipLine));
});

// A ticket code and a button, each with blank lines around it.
const blocks = doc(
  p("Your ticket"), p(), block("code"), p(), block("button"), p(), p("See you"),
  block("code"), block("button"),
);
section("blocks", () => {
  out.blocks = inner(copied(blocks));
});

// Unfolding what was copied gives back exactly what ProseMirror's own
// serializer writes, which is what its parser reads a copy by.
section("roundTrip", () => {
  out.roundTrip = [];
  const docs = {
    message, kinds,
    single: doc(p("only")),
    blanks: doc(p(), p(), p()),
    slice: doc(p("ne"), p(), p("tw")),
    blocks,
    leadingBlock: doc(block("code"), p("after")),
    subject,
    chipLine,
  };
  for (const [name, d] of Object.entries(docs)) {
    const wrap = copied(d, () => null);
    unfoldClipboard(wrap);
    const want = fakeDoc.createElement("div");
    want.appendChild(DOMSerializer.fromSchema(d.type.schema).serializeFragment(d.content, { document: fakeDoc }));
    out.roundTrip.push({ name, got: inner(wrap), want: inner(want) });
  }
});

// A copy ProseMirror did not make, or one from another editor, is left alone.
section("foreign", () => {
  const wrap = fakeDoc.createElement("div");
  const para = wrap.appendChild(fakeDoc.createElement("p"));
  para.appendChild(fakeDoc.createTextNode("a"));
  para.appendChild(fakeDoc.createElement("br"));
  para.appendChild(fakeDoc.createTextNode("b"));
  const before = inner(wrap);
  unfoldClipboard(wrap);
  out.foreign = { before, after: inner(wrap) };
});

process.stdout.write(JSON.stringify(out));
