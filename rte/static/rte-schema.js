// The editor's document shape: which lines and marks exist, and how an app
// adds its own atoms to them.
//
// The line kinds are a CLOSED set, and an app may not add one. The stored
// formats this editor is built for hold one kind per line and no nesting, so a
// kind the codec cannot write would be a thing on screen that is not in the
// message. What an app adds is atoms: pieces of content it owns (a name that is
// filled in later, a picture) that the editor moves around whole.
//
// Mark ORDER is the other load-bearing thing here. ProseMirror keeps a node's
// marks sorted by the order the schema declares them, so declaring link, then
// bold, then italic makes "a link outside bold outside italic" a property of
// every document rather than something each serializer has to remember.

import { Schema } from "./prosemirror/prosemirror.js";
import { boldness, italicness } from "./rte-dom.js";

// LINE_KINDS is every kind a line can be, in the words the commands take.
export const LINE_KINDS = ["paragraph", "heading", "subheading", "bullet", "number"];

// The node each kind is drawn as. A list kind names the LIST, because a line of
// that kind is a list_item inside one.
export const KIND_NODE = {
  paragraph: "paragraph",
  heading: "heading",
  subheading: "subheading",
  bullet: "bullet_list",
  number: "ordered_list",
};

// makeSchema builds the schema an editor runs on.
//
// single: one line of inline content (a subject, a title). It has no line
// kinds and no block atoms, and no marks unless `marks` asks for them.
//
// Atom specs, for both kinds: { attrs: {name: {default?}}, toDOM(node),
// parseDOM: [rules], text(node) → string, draggable?: bool }. `text` is what
// the atom reads as in plain text, which is what a copy out of the editor
// carries. Inline atoms flow with the words; block atoms own a line.
// A block can set keepOnInsert when replacing the selection could
// silently discard an attachment.
//
// linkHref turns a stored link address into the href the editor draws. The
// address itself rides on data-rte-href, so a copy and paste inside the editor
// gets back exactly what was stored even when the app draws something else.
export function makeSchema({
  single = false,
  marks = !single,
  inlineAtoms = {},
  blockAtoms = {},
  linkHref = (href) => href,
} = {}) {
  const nodes = {};
  if (single) {
    nodes.doc = { content: "inline*" };
  } else {
    // paragraph comes first among the line nodes on purpose: ProseMirror
    // takes the first node that fits as the default, and a new line after a
    // heading is an ordinary line.
    nodes.doc = { content: "line+" };
    nodes.paragraph = textLine("p", [{ tag: "p" }]);
    nodes.heading = textLine("h2", [{ tag: "h1" }, { tag: "h2" }]);
    nodes.subheading = textLine("h3", [{ tag: "h3" }, { tag: "h4" }, { tag: "h5" }, { tag: "h6" }]);
    nodes.bullet_list = list("ul");
    nodes.ordered_list = list("ol");
    // Content is inline directly, never a paragraph inside the item: a list
    // inside a list is then something the schema cannot hold, rather than
    // something every command has to refuse.
    nodes.list_item = {
      content: "inline*",
      defining: true,
      attrs: { only: { default: "" } },
      parseDOM: [{ tag: "li", getAttrs: (el) => ({ only: onlyOf(el) }) }],
      toDOM: (n) => ["li", onlyDOM(n), 0],
    };
  }
  nodes.text = { group: "inline" };
  for (const [name, spec] of Object.entries(inlineAtoms)) {
    nodes[name] = atom(spec, { group: "inline", inline: true });
  }
  if (!single) {
    for (const [name, spec] of Object.entries(blockAtoms)) {
      nodes[name] = atom(spec, {
        group: "line", draggable: spec.draggable !== false,
        keepOnInsert: !!spec.keepOnInsert,
      });
    }
  }

  const markSpecs = {};
  if (marks) {
    markSpecs.link = {
      attrs: { href: {} },
      // Typing at the end of a link does not extend it: the next word is
      // almost never part of the address's words.
      inclusive: false,
      parseDOM: [{
        tag: "a[href]",
        getAttrs: (el) => ({ href: el.getAttribute("data-rte-href") ?? el.getAttribute("href") }),
      }],
      toDOM: (mark) => ["a", { href: linkHref(mark.attrs.href), "data-rte-href": mark.attrs.href }, 0],
    };
    markSpecs.bold = {
      parseDOM: [
        // An inline weight wins over the tag (rte-dom.js has why), so a bold
        // tag that says normal is not bold.
        { tag: "b, strong", getAttrs: (el) => (boldness(el) === false ? false : null) },
        { style: "font-weight", getAttrs: (v) => (boldness(styleOnly("font-weight", v)) ? null : false) },
      ],
      toDOM: () => ["strong", 0],
    };
    markSpecs.italic = {
      parseDOM: [
        { tag: "i, em", getAttrs: (el) => (italicness(el) === false ? false : null) },
        { style: "font-style", getAttrs: (v) => (italicness(styleOnly("font-style", v)) ? null : false) },
      ],
      toDOM: () => ["em", 0],
    };
  }

  return new Schema({ nodes, marks: markSpecs });
}

// Every line of words carries `only`: an app's condition on the line, a
// short token, or "" for a line that always goes out (the order email's note
// marks paragraphs for one ticket or for several). rte knows nothing about
// what a token means. It keeps it on the line through the commands below and
// through a copy and paste, and an app draws and edits it (note-conditions.js
// in the instance). It is an attribute and not a node wrapping lines, because
// the stored formats hold lines and no nesting: a condition is one more thing
// a line IS, like its kind.
function textLine(tag, parseDOM) {
  return {
    group: "line",
    content: "inline*",
    attrs: { only: { default: "" } },
    parseDOM: parseDOM.map((rule) => ({ ...rule, getAttrs: (el) => ({ only: onlyOf(el) }) })),
    toDOM: (n) => [tag, onlyDOM(n), 0],
  };
}

// onlyOf reads a line's condition back off markup, refusing anything that is
// not a plain token rather than carrying whatever a paste brought.
function onlyOf(el) {
  const v = el.getAttribute ? el.getAttribute("data-only") || "" : "";
  return /^[a-z][a-z_]{0,19}$/.test(v) ? v : "";
}

const onlyDOM = (n) => (n.attrs.only ? { "data-only": n.attrs.only } : {});

function list(tag) {
  return { group: "line", content: "list_item+", parseDOM: [{ tag }], toDOM: () => [tag, 0] };
}

function atom(spec, extra) {
  return {
    ...extra,
    atom: true,
    selectable: true,
    attrs: spec.attrs || {},
    toDOM: spec.toDOM,
    parseDOM: spec.parseDOM || [],
    leafText: spec.text || (() => ""),
  };
}

// styleOnly is a stand-in element carrying one inline declaration, so a style
// rule reads a value with the same reader a tag rule uses.
function styleOnly(prop, value) {
  return { nodeName: "SPAN", getAttribute: (n) => (n === "style" ? `${prop}: ${value}` : null) };
}

// kindOf is the kind of a top-level line node, or "" for anything that is not
// a line of words (a block atom).
export function kindOf(node) {
  switch (node.type.name) {
    case "paragraph": return "paragraph";
    case "heading": return "heading";
    case "subheading": return "subheading";
    case "bullet_list": return "bullet";
    case "ordered_list": return "number";
  }
  return "";
}

// isListKind: a kind drawn as an item inside a list.
export const isListKind = (kind) => kind === "bullet" || kind === "number";
