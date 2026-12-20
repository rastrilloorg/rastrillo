// The HTML codec: how the editor reads a stored HTML value into a document and
// writes a document back. It is the twin of the Go codec (rte/html.go,
// rte/doc.go) and is held to the same fixtures, byte for byte
// (testdata/codec/html.json, codec_ui_test.go). The server normalises every
// write, so it stays the fence; this file is what keeps the screen honest,
// because the editor writes toStored's bytes into the field on every change
// and a difference from the server would mean the person saw one document
// and the server stored another.
//
// The rules are Go's, line for line, and a change to either side must be
// made to both. Where a rule looks odd, html.go's comment on the same rule
// has the reason.
//
// Stored values are parsed with the browser's DOMParser and walked by the
// reader below, not by ProseMirror's DOMParser: ProseMirror's rules are made
// for paste (they drop bare text's newlines, read br through the schema,
// skip what no rule matches) and would read the same bytes differently from
// the server.

import { Fragment, Slice } from "./prosemirror/prosemirror.js";
import { KIND_NODE, LINE_KINDS, isListKind, kindOf } from "./rte-schema.js";
import { DROPPED, wordsOf } from "./rte-dom.js";

const PARAGRAPH = "paragraph";
const HEADING = "heading";
const SUBHEADING = "subheading";
const BULLET = "bullet";
const NUMBER = "number";

const XHTML = "http://www.w3.org/1999/xhtml";

// SPACE is HTML's whitespace, the same set as Go's htmlSpace. Not \s: that
// takes in the no-break space and other Unicode spaces, which are characters
// a person typed, and the two codecs would then disagree about `<p>&nbsp;</p>`.
export const SPACE = " \t\n\f\r";
const isSpace = (c) => SPACE.includes(c);

function trimLeft(s) {
  let i = 0;
  while (i < s.length && isSpace(s[i])) i++;
  return s.slice(i);
}

function trimRight(s) {
  let n = s.length;
  while (n > 0 && isSpace(s[n - 1])) n--;
  return s.slice(0, n);
}

// linkOK reports whether a link address may be kept: https:, http: and
// mailto: in any letter case, and nothing else. It must agree with Go's
// linkOK exactly, or the editor would show a link the server then drops.
//
// A control character anywhere (C0, DEL, C1: Go's unicode.IsControl) refuses
// the address before its scheme is read, because a browser deletes tabs and
// newlines inside a URL and "java\tscript:" is javascript: to it. Only
// spaces are trimmed from the front, as Go trims. The scheme is lowercased
// as ASCII by hand: toLowerCase folds U+0130 to "i̇" and U+212A to "k", which
// would let a lookalike pass here that Go and the browser refuse.
export function linkOK(href) {
  const s = String(href ?? "");
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x20 || (c >= 0x7f && c <= 0x9f)) return false;
  }
  let start = 0;
  while (s[start] === " ") start++;
  const colon = s.indexOf(":", start);
  if (colon < 0) return false;
  const scheme = s.slice(start, colon).replace(/[A-Z]/g, (c) => String.fromCharCode(c.charCodeAt(0) + 32));
  return scheme === "https" || scheme === "http" || scheme === "mailto";
}

const INLINE = 0;
const DROP = 1;
const BREAK = 2;
const BLOCK = 3;
const LIST = 4;

const TOP = { kind: PARAGRAPH, inLine: false, list: "", bold: false, italic: false, href: "" };

// A line is { kind, runs }, a run is { text, bold, italic, href }: the same
// model as doc.go's line and run, so each rule below can be checked against
// its Go twin. An inline atom is a run with `atom` set and text "", and a
// block atom a line of kind ATOM with `atom` set and no runs; an atom is
// { name, attrs, text }, attrs holding every attribute its declaration names
// ("" for one the stored tag did not have), as Go's atomNode does.
const ATOM = "atom";

class Reader {
  // atoms is the field's, a Map by name (atomDefs).
  constructor(atoms) {
    this.doc = [];
    this.cur = [];
    this.open = false;
    this.kind = PARAGRAPH;
    this.atoms = atoms;
  }

  // enter starts an element and returns the frame its content reads in.
  // Only HTML elements carry meaning: an SVG <a> takes an href too, and
  // must not become a link.
  enter(el, sc) {
    const name = el.localName;
    if (DROPPED.has(name)) return { role: DROP };
    if (el.namespaceURI !== XHTML) return { role: INLINE, sc };
    switch (name) {
      case "br":
        this.flush(true, sc.kind);
        return { role: BREAK };
      case "strong":
      case "b":
        sc = { ...sc, bold: true };
        break;
      case "em":
      case "i":
        sc = { ...sc, italic: true };
        break;
      case "a": {
        // A refused address unlinks its words even inside a kept link, so
        // what reads as linked is always the address the markup says.
        // getAttribute gives the first href, as Go's reader takes it.
        const h = el.getAttribute("href");
        sc = { ...sc, href: h !== null && linkOK(h) ? h : "" };
        break;
      }
      case "ul":
        return this.enterList(sc, BULLET);
      case "ol":
        return this.enterList(sc, NUMBER);
      case "h1":
      case "h2":
        return this.enterBlock(sc, HEADING);
      case "h3":
      case "h4":
      case "h5":
      case "h6":
        return this.enterBlock(sc, SUBHEADING);
      case "li":
        // An item outside any list is only a line, like a div.
        return this.enterBlock(sc, sc.list || sc.kind);
      case "p":
      case "div":
        // A paragraph inside a heading or an item marks where a line starts
        // and ends but keeps the kind its container gave (<li><p>a</p></li>
        // is an item).
        return this.enterBlock(sc, sc.kind);
    }
    return { role: INLINE, sc };
  }

  enterBlock(sc, kind) {
    this.flush(false, sc.kind);
    return { role: BLOCK, sc: { ...sc, kind, inLine: true }, kind, start: this.doc.length };
  }

  // A list is not a line but is a boundary: words before a nested list
  // belong to the item above it.
  enterList(sc, kind) {
    this.flush(false, sc.kind);
    return { role: LIST, sc: { ...sc, list: kind } };
  }

  // A block that produced no line is an empty line of its own, so <p></p>
  // keeps an empty line while <div><p>a</p></div> stays one line.
  leave(f) {
    if (f.role === BLOCK) {
      this.flush(false, f.kind);
      if (this.doc.length === f.start) this.doc.push({ kind: f.kind, runs: [] });
    } else if (f.role === LIST) {
      this.flush(false, f.sc.kind);
    }
  }

  walk(node, sc) {
    for (let c = node.firstChild; c; c = c.nextSibling) {
      if (c.nodeType === Node.TEXT_NODE) this.text(c.data, sc);
      else if (c.nodeType === Node.ELEMENT_NODE) this.element(c, sc);
    }
  }

  element(el, sc) {
    const a = this.atomOf(el);
    if (a) {
      this.atom(a, el, sc);
      return;
    }
    const f = this.enter(el, sc);
    if (f.role === DROP || f.role === BREAK) return;
    this.walk(el, f.sc);
    this.leave(f);
  }

  // atomOf is the declared atom an element stores, or null: an HTML span
  // or div whose data-rst-atom names one. Anything else is read as the markup
  // it is, which keeps its words.
  atomOf(el) {
    if (!this.atoms.size || el.namespaceURI !== XHTML || (el.localName !== "span" && el.localName !== "div")) return null;
    const name = el.getAttribute("data-rst-atom");
    return name === null ? null : this.atoms.get(name) || null;
  }

  // atom reads a declared atom's element whole, keeping only its declared
  // attributes: an inline atom is a span among the words, wearing the marks
  // around it; a block atom a div outside every line and list. Anywhere else,
  // or spelt with the other tag, it is its words. html.go's atom has why.
  atom(a, el, sc) {
    const attrs = {};
    for (const k of a.keys) attrs[k] = el.getAttribute(`data-${k}`) ?? "";
    const node = { name: a.name, attrs, text: wordsOf(el) };
    if (!a.block && el.localName === "span") {
      if (!this.open) {
        this.open = true;
        this.kind = sc.kind;
        this.cur = [];
      }
      this.cur.push({ text: "", bold: sc.bold, italic: sc.italic, href: sc.href, atom: node });
    } else if (a.block && el.localName === "div" && !sc.inLine && !sc.list) {
      this.flush(false, sc.kind);
      this.doc.push({ kind: ATOM, runs: [], atom: node });
    } else {
      this.add(node.text, sc);
    }
  }

  // Text outside p, div, h1-h6 and li is bare, and a newline in it ends a
  // line: that is how a plain-text value, or a scriptless person typing
  // lines into the textarea, comes back as lines.
  text(s, sc) {
    if (sc.inLine) {
      this.add(s, sc);
      return;
    }
    s.split("\n").forEach((piece, i) => {
      if (i > 0) this.flush(false, sc.kind);
      this.add(piece, sc);
    });
  }

  add(s, sc) {
    if (s === "") return;
    if (!this.open) {
      this.open = true;
      this.kind = sc.kind;
      this.cur = [];
    }
    this.cur.push({ text: s, bold: sc.bold, italic: sc.italic, href: sc.href });
  }

  // flush ends the open line. A line of only whitespace is the indentation
  // between blocks, not a line; force (a br) emits it anyway, empty.
  flush(force, kind) {
    if (this.open && !blank(this.cur)) {
      this.doc.push({ kind: this.kind, runs: mergeRuns(this.cur) });
    } else if (force) {
      this.doc.push({ kind, runs: [] });
    }
    this.open = false;
    this.cur = [];
  }
}

// parse reads a stored value into lines, by html.go's tree-path rules. Go's
// token path, for input nested past 512 elements, has no twin here: the
// browser's parser has no such limit, and no editor writes such input.
function parse(stored, atoms) {
  let s = String(stored ?? "");
  // Go turns invalid UTF-8 into U+FFFD before parsing. A JS string's
  // equivalent is a lone surrogate, which the form would send as U+FFFD;
  // replacing it here keeps the field's bytes equal to the server's.
  if (typeof s.toWellFormed === "function") s = s.toWellFormed();
  // NUL goes entirely, as Go's cleanHTML does: Chrome skips a NUL before
  // the body where x/net lets it start the body, and the two would read a
  // <title> or <noscript> after it differently.
  s = s.replaceAll("\0", "");
  // A DOMParser document has scripting off, which is the mode Go parses in:
  // with scripting on, noscript's content would be text, not markup.
  const doc = new DOMParser().parseFromString(s, "text/html");
  // Not doc.body: that returns a frameset too, and a frameset document has
  // no words.
  let body = null;
  for (let c = doc.documentElement && doc.documentElement.firstElementChild; c; c = c.nextElementSibling) {
    if (c.localName === "body" && c.namespaceURI === XHTML) {
      body = c;
      break;
    }
  }
  if (!body) return [];
  const r = new Reader(atoms);
  r.walk(body, TOP);
  r.flush(false, PARAGRAPH);
  return r.doc;
}

// blank: a line with no words, nothing but HTML whitespace. An atom is not
// blank, whatever its words.
export const blank = (runs) => runs.every((r) => !r.atom && trimLeft(r.text) === "");

const sameMarks = (a, b) => a.bold === b.bold && a.italic === b.italic && a.href === b.href;

// mergeRuns drops empty runs and joins neighbours with equal marks, so
// <strong>a</strong><strong>b</strong> and <strong>ab</strong> are one
// document and write the same bytes. An atom is never empty and never joins.
export function mergeRuns(runs) {
  const kept = runs.filter((r) => r.atom || r.text !== "");
  const out = [];
  for (let i = 0; i < kept.length;) {
    let j = i + 1;
    while (!kept[i].atom && j < kept.length && !kept[j].atom && sameMarks(kept[j], kept[i])) j++;
    const text = j - i > 1 ? kept.slice(i, j).map((r) => r.text).join("") : kept[i].text;
    out.push({ ...kept[i], text });
    i = j;
  }
  return out;
}

// The feature each line kind needs, by the names `off` uses.
const KIND_FEATURE = { heading: "heading", subheading: "subheading", bullet: "bullets", number: "numbers" };

// lower brings lines down to what the field allows, as doc.go's lower does:
// a refused kind becomes a paragraph and a refused mark leaves its words, so
// turning a feature off never loses text.
function lower(lines, off, single) {
  const out = lines.map((l) => ({
    kind: off.has(KIND_FEATURE[l.kind]) ? PARAGRAPH : l.kind,
    runs: mergeRuns(l.runs.map((r) => ({
      text: r.text,
      bold: r.bold && !off.has("bold"),
      italic: r.italic && !off.has("italic"),
      href: off.has("link") ? "" : r.href,
      ...(r.atom ? { atom: r.atom } : {}),
    }))),
    ...(l.atom ? { atom: l.atom } : {}),
  }));
  return single ? [joinLines(out, true)] : out;
}

// joinLines folds lines into one for a single-line field: they join with a
// space and line breaks inside words become spaces. trim takes HTML
// whitespace off both ends, which the stored form needs (the parser drops
// whitespace at the start of a document, so a kept leading space would
// vanish on the next read); a paste into the middle of a line does not.
function joinLines(lines, trim) {
  const runs = [];
  for (let l of lines) {
    // A block atom has no place in one line: it becomes its words.
    if (l.kind === ATOM) l = { runs: l.atom.text ? [{ text: l.atom.text, bold: false, italic: false, href: "" }] : [] };
    if (l.runs.length === 0) continue;
    if (runs.length) runs.push({ text: " ", bold: false, italic: false, href: "" });
    for (const r of l.runs) runs.push({ ...r, text: r.text.replace(/[\r\n]/g, " ") });
  }
  if (trim) {
    // An atom at either end stops the trim, as in Go: its words are not
    // the line's whitespace.
    let a = 0;
    while (a < runs.length && !runs[a].atom) {
      runs[a] = { ...runs[a], text: trimLeft(runs[a].text) };
      if (runs[a].text !== "") break;
      a++;
    }
    let b = runs.length;
    while (b > a && !runs[b - 1].atom) {
      runs[b - 1] = { ...runs[b - 1], text: trimRight(runs[b - 1].text) };
      if (runs[b - 1].text !== "") break;
      b--;
    }
    return { kind: PARAGRAPH, runs: mergeRuns(runs.slice(a, b)) };
  }
  return { kind: PARAGRAPH, runs: mergeRuns(runs) };
}

// The escapes cover what would change meaning on the next read. A carriage
// return is among them because the parser reads a literal one as a newline,
// so text holding one (from "&#13;") would drift on every save.
const TEXT_ESC = { "&": "&amp;", "<": "&lt;", ">": "&gt;", "\r": "&#13;" };
const ATTR_ESC = { ...TEXT_ESC, '"': "&quot;" };
const escText = (s) => s.replace(/[&<>\r]/g, (c) => TEXT_ESC[c]);
const escAttr = (s) => s.replace(/[&<>"\r]/g, (c) => ATTR_ESC[c]);

// sortedAttrs is the keys of an atom's attributes that have a value, in name
// order, which is how both writers write them (html.go's storedAtomHTML has
// why). Keys are ASCII, so the default sort is Go's byte order.
export const sortedAttrs = (atom) => Object.keys(atom.attrs).filter((k) => atom.attrs[k] !== "").sort();

// atomTag is an atom's stored tag, a block atom's on a div: its attribute
// values escaped by escValue and its words by escWords. The Markdown codec
// writes the same tag with its own escaping.
export function atomTag(atom, block, escValue, escWords) {
  const tag = block ? "div" : "span";
  const attrs = sortedAttrs(atom).map((k) => ` data-${k}="${escValue(atom.attrs[k])}"`).join("");
  return `<${tag} data-rst-atom="${atom.name}"${attrs}>${escWords(atom.text)}</${tag}>`;
}

const storedAtom = (atom, block) => atomTag(atom, block, escAttr, escText);

// write is lines' stored form, one block per line, consecutive items of one
// list kind in one list: exactly writeHTML's bytes.
function write(lines) {
  // A field nobody filled in is stored empty, not as "<p></p>".
  if (lines.length === 0 || (lines.length === 1 && lines[0].kind === PARAGRAPH && mergeRuns(lines[0].runs).length === 0)) {
    return "";
  }
  const blocks = [];
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    switch (l.kind) {
      case PARAGRAPH:
        blocks.push(`<p>${writeRuns(l.runs)}</p>`);
        break;
      case HEADING:
        blocks.push(`<h2>${writeRuns(l.runs)}</h2>`);
        break;
      case SUBHEADING:
        blocks.push(`<h3>${writeRuns(l.runs)}</h3>`);
        break;
      case BULLET:
      case NUMBER: {
        const tag = l.kind === NUMBER ? "ol" : "ul";
        const out = [`<${tag}>\n`];
        for (; i < lines.length && lines[i].kind === l.kind; i++) out.push(`<li>${writeRuns(lines[i].runs)}</li>\n`);
        i--;
        out.push(`</${tag}>`);
        blocks.push(out.join(""));
        break;
      }
      case ATOM:
        blocks.push(storedAtom(l.atom, true));
        break;
    }
  }
  return blocks.join("\n");
}

// writeRuns is one line's inline content, link outside bold outside italic.
// The order is fixed so equal documents write equal bytes whatever order the
// input nested its tags in.
function writeRuns(runs) {
  const out = [];
  groups(mergeRuns(runs), (r) => r.href, (g, href) => {
    if (href) out.push(`<a href="${escAttr(href)}">`);
    groups(g, (r) => r.bold, (gb, bold) => {
      if (bold) out.push("<strong>");
      for (const r of gb) {
        const s = r.atom ? storedAtom(r.atom, false) : escText(r.text);
        out.push(r.italic ? `<em>${s}</em>` : s);
      }
      if (bold) out.push("</strong>");
    });
    if (href) out.push("</a>");
  });
  return out.join("");
}

// groups calls fn once per run of consecutive items with an equal key.
function groups(items, key, fn) {
  for (let i = 0; i < items.length;) {
    let j = i + 1;
    while (j < items.length && key(items[j]) === key(items[i])) j++;
    fn(items.slice(i, j), key(items[i]));
    i = j;
  }
}

// atomOfNode is a declared atom's node as the codec's atom, or null for any
// other node. The attributes are its declaration's, as strings: an app may
// insert a number, and the field stores text.
function atomOfNode(node, atoms) {
  const a = atoms.get(node.type.name);
  // An unfinished upload has no stored spelling. The form must also
  // report incomplete work in case submission bypasses validation.
  if (!a || node.isText || node.attrs.rtePending) return null;
  const attrs = {};
  for (const k of a.keys) attrs[k] = String(node.attrs[k] ?? "");
  return { name: a.name, attrs, text: String(node.attrs.text ?? "") };
}

// runsOf reads a node's words back into runs. An address linkOK refuses is
// written as plain words, as the server would store it; the paste mapper and
// the link popover should never let one in, and this keeps the field honest
// if one gets in some other way. An inline atom the field declares is a run
// of its own; any other leaf (an atom the field does not store) is not.
function runsOf(node, atoms) {
  const runs = [];
  node.forEach((child) => {
    const atom = atomOfNode(child, atoms);
    if (!child.isText && !(atom && child.isInline)) return;
    const mark = (name) => child.marks.find((m) => m.type.name === name);
    const link = mark("link");
    const href = link && linkOK(link.attrs.href) ? link.attrs.href : "";
    const run = { text: atom ? "" : child.text, bold: !!mark("bold"), italic: !!mark("italic"), href };
    if (atom) run.atom = atom;
    runs.push(run);
  });
  // A line of only whitespace reads back as an empty line, so it is written
  // as one: otherwise the field would hold `<p> </p>` and the server `<p></p>`.
  return blank(runs) ? [] : runs;
}

// linesOf is a document as lines.
function linesOf(doc, atoms) {
  if (doc.type.inlineContent) return [{ kind: PARAGRAPH, runs: runsOf(doc, atoms) }];
  const lines = [];
  doc.forEach((node) => {
    const kind = kindOf(node);
    const atom = kind ? null : atomOfNode(node, atoms);
    if (isListKind(kind)) node.forEach((item) => lines.push({ kind, runs: runsOf(item, atoms) }));
    else if (kind) lines.push({ kind, runs: runsOf(node, atoms) });
    else if (atom) lines.push({ kind: ATOM, runs: [], atom });
  });
  return lines;
}

// atomNode builds a declared atom's node, or null when the schema has no such
// node: its attributes, and its words on `text`, where the editor keeps them.
function atomNode(schema, atom, inline, marks) {
  const type = schema.nodes[atom.name];
  if (!type || type.isInline !== inline) return null;
  return type.create({ ...atom.attrs, text: atom.text }, null, marks);
}

// inlineNodes builds a line's text and atom nodes. A mark the schema does not
// have is left off, the words kept, as lowering would; so is an atom the
// schema does not have.
function inlineNodes(schema, runs) {
  const { link, bold, italic } = schema.marks;
  const out = [];
  for (const r of runs) {
    if (!r.atom && r.text === "") continue;
    const marks = [];
    if (r.href && link) marks.push(link.create({ href: r.href }));
    if (r.bold && bold) marks.push(bold.create());
    if (r.italic && italic) marks.push(italic.create());
    const node = r.atom && atomNode(schema, r.atom, true, marks);
    if (node) out.push(node);
    else if (r.atom ? r.atom.text : r.text) out.push(schema.text(r.atom ? r.atom.text : r.text, marks));
  }
  return out;
}

// lineNodes builds a document's top-level nodes, consecutive items of one
// kind in one list.
function lineNodes(schema, lines) {
  const nodes = [];
  let items = null;
  let listKind = "";
  const endList = () => {
    if (items) nodes.push(schema.nodes[KIND_NODE[listKind]].create(null, items));
    items = null;
  };
  for (const l of lines) {
    if (l.kind === ATOM) {
      endList();
      listKind = "";
      const text = l.atom.text ? [schema.text(l.atom.text)] : [];
      nodes.push(atomNode(schema, l.atom, false, null) || schema.nodes.paragraph.create(null, text));
      continue;
    }
    const content = inlineNodes(schema, l.runs);
    if (isListKind(l.kind)) {
      if (l.kind !== listKind) endList();
      if (!items) {
        items = [];
        listKind = l.kind;
      }
      items.push(schema.nodes.list_item.create(null, content));
      continue;
    }
    endList();
    listKind = "";
    nodes.push(schema.nodes[KIND_NODE[l.kind]].create(null, content));
  }
  endList();
  return nodes;
}

const FEATURES = ["heading", "subheading", "bullets", "numbers", "bold", "italic", "link"];

// offSet reads `off`: an ARRAY of feature names, the names Go's Field uses.
// An attribute's "heading numbers" is split by the caller; empty names are
// skipped so splitting an empty attribute is harmless. An unknown name
// throws: a misspelt one would leave the editor offering what the server
// lowers away.
function offSet(off) {
  const set = new Set();
  for (const name of off || []) {
    if (name === "") continue;
    if (!FEATURES.includes(name)) throw new Error(`rte: unknown feature ${JSON.stringify(name)} in off`);
    set.add(name);
  }
  return set;
}

// ATOM_WORD is what an atom's name and attribute keys must be, as Go's
// atomWord: lowercase, because the HTML parser lowercases attribute names.
export const ATOM_WORD = /^[a-z][a-z0-9-]*$/;
// RESERVED_ATOM_NAMES is every name rte-schema.js gives a node, a group or a
// mark, as Go's reservedAtomNames: an atom is a schema node under its own
// name, and ProseMirror reads a content expression's names as nodes before
// groups, so an atom called "line" or "inline" would take the place of every
// line or every word. TestAtomReservedNamesNode holds this list to Go's and
// to the schema.
export const RESERVED_ATOM_NAMES = new Set([
  // nodes
  "doc", "paragraph", "heading", "subheading", "bullet_list", "ordered_list", "list_item", "text",
  // groups
  "line", "inline",
  // marks
  "link", "bold", "italic",
]);
// RESERVED_ATOM_ATTRS are the attribute keys the stored form and the node
// keep for themselves, as Go's reservedAtomAttrs.
export const RESERVED_ATOM_ATTRS = new Set(["rst-atom", "text"]);

// atomDefs reads a field's atoms, {name: {block?, attrs: [keys]}}, into the
// Map the readers take, throwing on a name or key the stored form cannot
// carry, as Go's Check refuses it: an atom one side reads and the other does
// not would show one document and store another.
export function atomDefs(defs) {
  const out = new Map();
  for (const [name, def] of Object.entries(defs || {})) {
    if (!ATOM_WORD.test(name) || RESERVED_ATOM_NAMES.has(name)) throw new Error(`rte: atom name ${JSON.stringify(name)} is not [a-z][a-z0-9-]* or is the editor's own`);
    const keys = [...(def.attrs || [])];
    for (const k of keys) {
      if (!ATOM_WORD.test(k) || RESERVED_ATOM_ATTRS.has(k) || keys.indexOf(k) !== keys.lastIndexOf(k)) {
        throw new Error(`rte: atom ${name}: attribute ${JSON.stringify(k)} is not [a-z][a-z0-9-]*, is reserved or is repeated`);
      }
    }
    out.set(name, { name, block: !!def.block, keys });
  }
  return out;
}

// defineCodec makes the codec for one stored format out of its reader and
// its two writers: read(stored, single, atoms) gives lines, write(lines) a
// stored value, writeLine(runs) a single-line field's stored value. The rest
// (lowering, building the document, paste) is the model's and is shared, so
// the HTML and Markdown codecs cannot lower or paste differently, just as the
// Go side shares doc.go.
//
// kept(runs, single), given only for a format that cannot spell every
// arrangement of marks (Markdown), is what a line's runs read back as once
// stored, character for character; the codec then has unkept, below.
export function defineCodec({ read, write: writeLines, writeLine, kept = null }) {
  const make = (off, atoms) => ({
    // toDoc reads a stored value into a document, lowered to what the
    // field allows. A single-line schema (an inline doc) gets the
    // single-line rules: one line, joined and trimmed.
    toDoc(schema, stored) {
      const single = schema.nodes.doc.inlineContent;
      const lines = lower(read(stored, single, atoms), off, single);
      if (single) return schema.nodes.doc.create(null, inlineNodes(schema, lines[0].runs));
      const nodes = lineNodes(schema, lines);
      // The schema needs a line, and one empty paragraph is what "" means.
      return schema.nodes.doc.create(null, nodes.length ? nodes : [schema.nodes.paragraph.create()]);
    },

    // toStored writes a document as the server will store it. It lowers
    // first, as the server's read does, so a document holding something the
    // field refuses (an old value, a paste) is written as stored, not as
    // drawn.
    toStored(doc) {
      const single = doc.type.inlineContent;
      const lines = lower(linesOf(doc, atoms), off, single);
      return single ? writeLine(lines[0].runs) : writeLines(lines);
    },

    // partsToSlice turns a paste's parts ({text, bold, italic, link},
    // {kind}, and {text: "\n"} between lines; rte-paste.js) into what is
    // inserted, lowered and with refused links unlinked, so what appears
    // is what will be stored.
    partsToSlice(schema, parts) {
      const lines = [{ kind: PARAGRAPH, runs: [] }];
      for (const p of parts) {
        if (p.kind) {
          if (LINE_KINDS.includes(p.kind)) lines[lines.length - 1].kind = p.kind;
          continue;
        }
        if (p.text === undefined) continue;
        String(p.text).split("\n").forEach((seg, i) => {
          if (i) lines.push({ kind: PARAGRAPH, runs: [] });
          const href = p.link && linkOK(p.link) ? p.link : "";
          if (seg) lines[lines.length - 1].runs.push({ text: seg, bold: !!p.bold, italic: !!p.italic, href });
        });
      }
      const lowered = lower(lines, off, false);
      if (schema.nodes.doc.inlineContent) {
        return new Slice(Fragment.from(inlineNodes(schema, joinLines(lowered, false).runs)), 0, 0);
      }
      const nodes = lineNodes(schema, lowered);
      const open = (n) => (n && n.type.name === "paragraph" ? 1 : 0);
      return new Slice(Fragment.from(nodes), open(nodes[0]), open(nodes[nodes.length - 1]));
    },

    // unkept is where doc shows bold or italic that its stored form will
    // not have: [{from, to, mark}], one character each, for the editor to
    // take off the screen (rte-editor.js's keptMarks) so the person sees
    // what will be saved. Characters that are whitespace are left alone:
    // the writer moves marks off the spaces at a mark's edges, which shows
    // as nothing, and unmarking the space typed after a bold word would
    // turn bold off for the next word too.
    ...(kept ? {
      unkept(doc) {
        const out = [];
        const single = doc.type.inlineContent;
        const line = (node, start) => {
          const runs = runsOf(node, atoms);
          if (!runs.length) return;
          // One entry per character of the line, or per atom, in order:
          // runsOf skips nothing that has text, so this lines up with the
          // node's own children below.
          const back = [];
          for (const r of kept(runs, single)) {
            if (r.atom) back.push(r);
            else for (let i = 0; i < r.text.length; i++) back.push(r);
          }
          let u = 0;
          const check = (pos, has, want) => {
            for (const mark of ["bold", "italic"]) {
              if (want && has(mark) && !want[mark]) out.push({ from: pos, to: pos + 1, mark });
            }
          };
          node.forEach((child, offset) => {
            const pos = start + offset;
            const has = (name) => child.marks.some((m) => m.type.name === name);
            if (child.isText) {
              for (let i = 0; i < child.text.length; i++, u++) {
                if (!SPACE.includes(child.text[i])) check(pos + i, has, back[u]);
              }
            } else if (child.isInline && atomOfNode(child, atoms)) {
              check(pos, has, back[u++]);
            }
          });
        };
        if (single) line(doc, 0);
        else doc.descendants((node, pos) => (node.isTextblock ? (line(node, pos + 1), false) : true));
        return out;
      },
    } : {}),

    // withOff is the codec for a field that refuses exactly the features
    // named in `off` (see offSet), lowering the way Go's lower does. The
    // editor and the parity page both get their codec this way, so they
    // cannot lower differently.
    withOff(names) {
      return make(offSet(names), atoms);
    },

    // withAtoms is the codec for a field that declares exactly these atoms
    // (atomDefs has the shape), keeping its refused features. Only declared
    // atoms are read as atoms, and only their declared attributes kept, as
    // Go's Field.Atoms does.
    withAtoms(defs) {
      return make(off, atomDefs(defs));
    },
  });
  return make(new Set(), new Map());
}

// The HTML reader takes no notice of single: an HTML value says where its
// lines are, and lowering joins them.
// HTML spells every arrangement of marks, so it has no `kept`.
export const htmlCodec = defineCodec({ read: (stored, _single, atoms) => parse(stored, atoms), write, writeLine: writeRuns });
