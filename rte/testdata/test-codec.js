// A codec for the test page only: a small markdown-like string, so the browser
// tests can assert on stored bytes a person can read at a glance.
//
//   lines joined by "\n"; "# " heads a heading, "## " a subheading,
//   "- " a bullet, "1. " a numbered item
//   **bold**, _italic_, [words](address)
//   {tag:NAME} is the inline atom; a line holding only [[card:ID]] is the
//   block atom
//
// It is deliberately loose — a test fixture, never a format anyone stores —
// and it knows the two atoms the test page declares by name.

import { Fragment, Slice } from "../static/prosemirror/prosemirror.js";

const HEADS = [["## ", "subheading"], ["# ", "heading"], ["- ", "bullet"], ["1. ", "number"]];
const PREFIX = { heading: "# ", subheading: "## ", bullet: "- ", number: "1. " };
const LIST = { bullet: "bullet_list", number: "ordered_list" };

export const testCodec = {
  toDoc(schema, stored) {
    if (schema.nodes.doc.inlineContent) {
      return schema.nodes.doc.create(null, inline(schema, String(stored || "").replace(/\n/g, " ")));
    }
    const lines = String(stored || "").split("\n").map((raw) => {
      const card = /^\[\[card:([^\]]*)\]\]$/.exec(raw);
      if (card) return { atom: schema.nodes.card.create({ id: card[1] }) };
      for (const [head, kind] of HEADS) {
        if (raw.startsWith(head)) return { kind, text: raw.slice(head.length) };
      }
      return { kind: "paragraph", text: raw };
    });
    return schema.nodes.doc.create(null, toNodes(schema, lines));
  },

  toStored(doc) {
    if (doc.type.inlineContent) return runs(doc);
    const out = [];
    doc.forEach((node) => {
      const name = node.type.name;
      if (name === "bullet_list" || name === "ordered_list") {
        const prefix = name === "bullet_list" ? "- " : "1. ";
        node.forEach((item) => out.push(prefix + runs(item)));
      } else if (node.isTextblock) {
        out.push((PREFIX[name] || "") + runs(node));
      } else if (name === "card" && !node.attrs.pending) {
        // A pending card is still waiting on its work: nothing to store yet,
        // not even its line.
        out.push(`[[card:${node.attrs.id}]]`);
      }
    });
    return out.join("\n");
  },

  // partsToSlice takes a paste's runs: {text, bold, italic, link}, {kind},
  // and {text: "\n"} between lines.
  partsToSlice(schema, parts) {
    if (schema.nodes.doc.inlineContent) {
      const text = parts.map((p) => p.text || "").join("");
      return new Slice(Fragment.from(text ? schema.text(text) : []), 0, 0);
    }
    const lines = [{ kind: "paragraph", runs: [] }];
    for (const p of parts) {
      if (p.kind) { lines[lines.length - 1].kind = p.kind; continue; }
      if (p.text === undefined) continue;
      p.text.split("\n").forEach((seg, i) => {
        if (i) lines.push({ kind: "paragraph", runs: [] });
        if (seg) lines[lines.length - 1].runs.push({ ...p, text: seg });
      });
    }
    const nodes = toNodes(schema, lines);
    const open = (n) => (n && n.type.name === "paragraph" ? 1 : 0);
    return new Slice(Fragment.from(nodes), open(nodes[0]), open(nodes[nodes.length - 1]));
  },
};

function toNodes(schema, lines) {
  const nodes = [];
  let list = null;
  for (const l of lines) {
    const content = l.runs ? l.runs.map((r) => schema.text(r.text, marks(schema, r))) : l.atom ? null : inline(schema, l.text);
    if (l.kind && LIST[l.kind]) {
      if (!list || list.kind !== l.kind) {
        list = { kind: l.kind, items: [] };
        nodes.push(list);
      }
      list.items.push(schema.nodes.list_item.create(null, content));
      continue;
    }
    list = null;
    nodes.push(l.atom || schema.nodes[l.kind].create(null, content));
  }
  return nodes.map((n) => (n.items ? schema.nodes[LIST[n.kind]].create(null, n.items) : n));
}

function marks(schema, r) {
  const out = [];
  if (!schema.marks.bold) return out;
  if (r.link) out.push(schema.marks.link.create({ href: r.link }));
  if (r.bold) out.push(schema.marks.bold.create());
  if (r.italic) out.push(schema.marks.italic.create());
  return out;
}

// inline reads one line's words: links, bold, italic and the inline atom.
function inline(schema, s) {
  const out = [];
  const state = { bold: false, italic: false };
  const hasMarks = !!schema.marks.bold;
  let text = "";
  const flush = () => {
    if (text) out.push(schema.text(text, marks(schema, state)));
    text = "";
  };
  for (let i = 0; i < s.length;) {
    const tag = /^\{tag:([^}]*)\}/.exec(s.slice(i));
    if (tag && schema.nodes.tag) {
      flush();
      out.push(schema.nodes.tag.create({ name: tag[1] }, null, marks(schema, state)));
      i += tag[0].length;
      continue;
    }
    if (hasMarks && s.startsWith("**", i)) { flush(); state.bold = !state.bold; i += 2; continue; }
    if (hasMarks && s[i] === "_") { flush(); state.italic = !state.italic; i++; continue; }
    if (hasMarks && s[i] === "[") {
      const close = /^\[([^\]]*)\]\(([^)]*)\)/.exec(s.slice(i));
      if (close) {
        flush();
        const link = schema.marks.link.create({ href: close[2] });
        for (const n of inline(schema, close[1])) out.push(n.mark(link.addToSet(n.marks)));
        i += close[0].length;
        continue;
      }
    }
    text += s[i];
    i++;
  }
  flush();
  return out;
}

// runs writes one line's words back, each run in its own marks. Adjacent runs
// in one link each carry the link, which reads back as the same link.
function runs(node) {
  let out = "";
  node.forEach((child) => {
    const has = (name) => child.marks.find((m) => m.type.name === name);
    let s = child.isText ? child.text : child.type.name === "tag" ? `{tag:${child.attrs.name}}` : "";
    if (has("italic")) s = `_${s}_`;
    if (has("bold")) s = `**${s}**`;
    const link = has("link");
    if (link) s = `[${s}](${link.attrs.href})`;
    out += s;
  });
  return out;
}
