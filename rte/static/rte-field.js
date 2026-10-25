// The entry module an app links: it finds every field ui's rte-field partial
// drew and mounts an editor over it.
//
// Everything a field needs is on the page, so nothing here is app code: the
// textarea carries the stored format, the features the field refuses and the
// link popover's words as data-rst-rte-* attributes, and the toolbar and the
// popover sit beside it under the field's name. The server decided all of it
// from the field's rte.Field, so the editor refuses exactly what the server's
// Normalize will lower away, and speaks the page's language without a catalog
// of its own.
//
// Mounting waits for DOMContentLoaded. Every deferred and module script has
// run by then, so an app's own module that registers its atoms here
// (registerAtom) has done so before any editor is built, whichever order the
// page lists the two in.

import { Plugin, Schema, keymap } from "./prosemirror/prosemirror.js";
import { mountAll } from "./rte-editor.js";
import { makeSchema } from "./rte-schema.js";
import { toggleMarkCmd } from "./rte-commands.js";
import { linkPlugin, openLinkPopover } from "./rte-links.js";
import { htmlCodec, linkOK } from "./rte-html.js";
import { markdownCodec } from "./rte-markdown.js";
import { pasteParts, plainParts } from "./rte-paste.js";

// The stored formats, by the name rte.Field.FormatName gives them. A format
// not listed here fails the mount, and mountAll puts the textarea back: a
// guessed codec would rewrite what is stored in a format it is not.
const CODECS = { html: htmlCodec, markdown: markdownCodec };

// The schema's name for each feature a field can refuse (rte.Field's Off).
// A refused feature is taken out of the schema, not only out of the toolbar,
// so nothing can put it on the screen: a key, a paste out of another editor
// on the page (ProseMirror's own, parsed by the schema) or a drop would
// otherwise draw a heading or a bold the server then lowers away.
const OFF_NODE = { heading: "heading", subheading: "subheading", bullets: "bullet_list", numbers: "ordered_list" };
const OFF_MARK = { bold: "bold", italic: "italic", link: "link" };

// The registered atoms, by name. No field can declare one yet (the partial
// draws data-rst-rte-atoms empty), so nothing reads this until one can; the
// registry exists now so an app's atom module has its import to call.
const atoms = new Map();

// registerAtom declares an app's atom under the name its fields list in
// data-rst-rte-atoms: {inline?: spec, block?: spec, nodeView?, plugins?}, the
// spec as makeSchema takes it. Call it from a module the page loads; editors
// mount after every module has run.
export function registerAtom(name, { inline, block, nodeView, plugins } = {}) {
  atoms.set(name, { inline, block, nodeView, plugins });
}

// validateLink is the link popover's and the paste reader's rule: the address
// to store, or "" to refuse it. It is linkOK, the rule Go's Normalize keeps
// links by, so a link the editor makes is a link the server keeps.
function validateLink(typed) {
  const href = String(typed ?? "").trim();
  return linkOK(href) ? href : "";
}

// schemaFor is the document shape for one field: one line or many, without
// what it refuses. A single-line field keeps its marks, as Go's Field does,
// though makeSchema's own default for one line is none.
//
// The schema's own parse rules are the second way into a document, beside
// the codec: ProseMirror reads a clipboard in its own shape (data-pm-slice,
// what a copy out of any ProseMirror editor carries) and a drop through them.
// So they refuse what the codec refuses. A link keeps only an address
// validateLink accepts, otherwise its words come in plain; and a line's
// `only` condition, which no stored format holds, is not read at all.
function schemaFor(single, off) {
  const base = single ? makeSchema({ single: true, marks: true }) : makeSchema();
  let { nodes, marks } = base.spec;
  for (const name of off) {
    if (OFF_NODE[name]) nodes = nodes.remove(OFF_NODE[name]);
    if (OFF_MARK[name]) marks = marks.remove(OFF_MARK[name]);
  }
  const link = marks.get("link");
  if (link) {
    marks = marks.update("link", {
      ...link,
      parseDOM: link.parseDOM.map((rule) => ({
        ...rule,
        getAttrs: (el) => {
          const attrs = rule.getAttrs ? rule.getAttrs(el) : null;
          if (!attrs) return attrs;
          const href = validateLink(attrs.href);
          return href ? { ...attrs, href } : false;
        },
      })),
    });
  }
  for (const name of ["paragraph", "heading", "subheading", "list_item"]) {
    const spec = nodes.get(name);
    if (!spec) continue;
    // null: the rule matches, with the default attrs ("" for only).
    nodes = nodes.update(name, { ...spec, parseDOM: spec.parseDOM.map((rule) => ({ ...rule, getAttrs: () => null })) });
  }
  return new Schema({ nodes, marks });
}

// beside finds the field's toolbar or popover: the partial draws them next to
// the textarea, keyed by its name, so two forms on one page each find their
// own. A page that draws them elsewhere is searched as a whole.
function beside(field, attr) {
  const sel = `[${attr}="${CSS.escape(field.name)}"]`;
  return (field.parentElement && field.parentElement.querySelector(sel)) || field.ownerDocument.querySelector(sel);
}

// readClipboard reads one type off a clipboard or a drag, "" when it holds
// none (Safari throws for a type it will not hand over).
function readClipboard(data, type) {
  try {
    return (data && data.getData(type)) || "";
  } catch {
    return "";
  }
}

// clipboardParts reads what a paste or a drop carries into runs (rte-paste.js);
// the field's codec then lowers them to what it allows. The parts are never
// asked to be one line, even for a single-line field: rte-paste's one line
// drops the marks such a field keeps, and the codec joins the lines itself.
function clipboardParts(data) {
  const html = readClipboard(data, "text/html");
  if (html) return pasteParts(readQuietly(html), { link: validateLink }).parts;
  const text = readClipboard(data, "text/plain");
  return text ? plainParts(text).parts : null;
}

// ---- reading pasted HTML under a strict CSP ---------------------------------
//
// A page served with Rastrillo's default policy (no 'unsafe-inline' for
// styles) has the browser report a violation, in the console, for every style
// attribute any HTML parser in that page reads, even into a document that is
// never shown, and for every <style> element parsed into a whole document.
// What is pasted out of Word, Google Docs or a web page is full of both, so
// every such paste would put errors in the console, and ProseMirror parses
// the clipboard's HTML itself before the editor's own paste handler runs.
//
// Nothing needs the browser to apply those styles, only to read them (a
// span's font-weight is how Docs says bold), so style attributes are renamed
// before any parse and read back under their own name, and the HTML is read
// into an element that is never connected, where a <style> is inert. A
// rename this scanner misses costs one console line, never words or marks
// that should not be there.

const QUIET = "data-rte-style";

// Elements whose content the HTML parser reads as text, so a "<b style=" in
// them is words and not a tag.
const RAW_TEXT = new Set(["script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes"]);

// quietStyles renames each style attribute in an HTML string to QUIET,
// walking tags as the HTML tokenizer does: quoted values may hold ">", and
// comments and raw-text elements are copied as they are.
export function quietStyles(html) {
  const s = String(html ?? "");
  let out = "";
  let i = 0;
  const space = (c) => c === " " || c === "\t" || c === "\n" || c === "\f" || c === "\r";
  while (i < s.length) {
    const lt = s.indexOf("<", i);
    if (lt < 0) break;
    out += s.slice(i, lt);
    i = lt;
    if (s.startsWith("<!--", i)) {
      const end = s.indexOf("-->", i + 4);
      const stop = end < 0 ? s.length : end + 3;
      out += s.slice(i, stop);
      i = stop;
      continue;
    }
    if (!/[A-Za-z]/.test(s[i + 1] || "")) {
      out += "<";
      i++;
      continue;
    }
    // A start tag: its name, then attributes up to ">".
    let j = i + 1;
    while (j < s.length && !space(s[j]) && s[j] !== "/" && s[j] !== ">") j++;
    const tag = s.slice(i + 1, j).toLowerCase();
    out += s.slice(i, j);
    for (;;) {
      let k = j;
      while (k < s.length && (space(s[k]) || s[k] === "/")) k++;
      out += s.slice(j, k);
      j = k;
      if (j >= s.length || s[j] === ">") break;
      // The name runs to a space, "/", ">" or "=" (an "=" first is part of it).
      k = j + 1;
      while (k < s.length && !space(s[k]) && s[k] !== "/" && s[k] !== ">" && s[k] !== "=") k++;
      const name = s.slice(j, k);
      out += name.toLowerCase() === "style" ? QUIET : name;
      j = k;
      while (k < s.length && space(s[k])) k++;
      if (s[k] !== "=") continue;
      k++;
      while (k < s.length && space(s[k])) k++;
      if (s[k] === '"' || s[k] === "'") {
        const close = s.indexOf(s[k], k + 1);
        k = close < 0 ? s.length : close + 1;
      } else {
        while (k < s.length && !space(s[k]) && s[k] !== ">") k++;
      }
      out += s.slice(j, k);
      j = k;
    }
    if (j < s.length) {
      out += ">";
      j++;
    }
    i = j;
    if (RAW_TEXT.has(tag)) {
      const end = new RegExp("</" + tag, "ig");
      end.lastIndex = i;
      const stop = end.exec(s) ? end.lastIndex - tag.length - 2 : s.length;
      out += s.slice(i, stop);
      i = stop;
    }
  }
  return out + s.slice(i);
}

// readQuietly parses pasted HTML into a tree rte-paste can walk, with every
// style attribute readable under its own name again. rte-paste reads only
// nodeType, nodeName, nodeValue, childNodes and getAttribute, so a plain copy
// of the tree is all it needs.
function readQuietly(html) {
  const holder = document.implementation.createHTMLDocument("").createElement("div");
  holder.innerHTML = quietStyles(html);
  const copy = (node) => ({
    nodeType: node.nodeType,
    nodeName: node.nodeName,
    nodeValue: node.nodeValue,
    getAttribute: node.nodeType === 1 ? (name) => node.getAttribute(name === "style" ? QUIET : name) : undefined,
    childNodes: [...node.childNodes].map(copy),
  });
  return copy(holder);
}

// joinLists keeps one list per run of items of one kind, which is the model
// every stored format writes: consecutive bullet lines are one list. A list
// pasted or dropped into the middle of an item splits it into three lists
// side by side, which the codec stores as one, so the screen would show gaps
// between lists the page will not have after a save. Joining them after
// every change keeps the two the same, whatever made the change.
const LISTS = new Set(["bullet_list", "ordered_list"]);
const joinLists = () => new Plugin({
  appendTransaction(trs, _old, state) {
    if (!trs.some((tr) => tr.docChanged) || state.doc.type.inlineContent) return null;
    const doc = state.doc;
    let tr = null;
    // From the end, so a join leaves the positions still to visit as they
    // were.
    let pos = doc.content.size;
    for (let i = doc.childCount - 1; i > 0; i--) {
      const node = doc.child(i);
      pos -= node.nodeSize;
      if (LISTS.has(node.type.name) && doc.child(i - 1).type === node.type) (tr ||= state.tr).join(pos);
    }
    return tr;
  },
});

// quietPaste has ProseMirror's own reading of a clipboard (a paste it parses
// before the editor's handler runs, and a drop) see the same renamed HTML.
const quietPaste = () => new Plugin({ props: { transformPastedHTML: quietStyles } });

// optionsFor reads one field's mount options off the page. Anything wrong
// with the markup throws, and mountAll leaves that field the plain textarea
// it was, marked data-rte-failed.
export function optionsFor(field) {
  const d = field.dataset;
  const base = CODECS[d.rstRteFormat];
  if (!base) throw new Error(`rte: unknown format ${JSON.stringify(d.rstRteFormat ?? "")} on #${field.id}`);
  // withOff takes an array and refuses an unknown name, so a misspelt
  // feature fails the mount instead of being quietly allowed.
  const off = (d.rstRteOff || "").split(/\s+/).filter(Boolean);
  const codec = base.withOff(off);
  const single = field.hasAttribute("data-rst-rte-single");
  const schema = schemaFor(single, off);

  if (field.placeholder && !d.placeholder) d.placeholder = field.placeholder;

  let links = null;
  if (schema.marks.link) {
    const popover = beside(field, "data-rst-rte-popover");
    if (popover) {
      links = {
        popover,
        validate: validateLink,
        words: {
          label: d.rstRteLinkLabel, hint: d.rstRteLinkHint, add: d.rstRteLinkAdd,
          cancel: d.rstRteLinkCancel, remove: d.rstRteLinkRemove, invalid: d.rstRteLinkInvalid,
        },
      };
    }
  }

  // mountEditor gives a single-line editor no mark keys and no link popover,
  // since its own single-line schema has no marks. This one has them, so they
  // come in as plugins, which run ahead of its own keys: Mod-b, Mod-i and
  // Mod-k behave as in any other field, and the link button has a popover.
  const plugins = [quietPaste(), joinLists()];
  if (single) {
    const keys = { "Mod-b": toggleMarkCmd("bold"), "Mod-i": toggleMarkCmd("italic") };
    if (links) {
      plugins.push(linkPlugin(links));
      keys["Mod-k"] = openLinkPopover;
    }
    plugins.push(keymap(keys));
  }

  return {
    schema,
    codec,
    single,
    toolbar: beside(field, "data-rst-rte-toolbar"),
    links,
    plugins,
    paste: { parts: clipboardParts },
  };
}

// labelEditor names the editor after the field's label. mountEditor points
// the label's for at the editor, but a label only names a form control, and
// the editor is a div; without aria-labelledby a screen reader on it would
// hear a textbox with no name.
function labelEditor(handle) {
  const root = handle.view.dom;
  if (root.hasAttribute("aria-labelledby") || root.hasAttribute("aria-label")) return;
  const labels = [...root.ownerDocument.querySelectorAll(`label[for="${CSS.escape(root.id)}"]`)];
  labels.forEach((label, i) => {
    if (!label.id) label.id = `${handle.field.id}-label${i ? `-${i}` : ""}`;
  });
  if (labels.length) root.setAttribute("aria-labelledby", labels.map((l) => l.id).join(" "));
}

function mount() {
  mountAll("textarea[data-rst-rte]", optionsFor, { afterMount: labelEditor });
}

// Not readyState === "loading": module scripts run while it is
// "interactive", before DOMContentLoaded, so that test would mount ahead of
// the app's later modules. A module imported after DOMContentLoaded has gone
// cannot know it has, so load is listened for too; mountAll skips a field it
// has already mounted or put back, so the second call does nothing.
if (document.readyState === "complete") mount();
else {
  document.addEventListener("DOMContentLoaded", mount, { once: true });
  window.addEventListener("load", mount, { once: true });
}
