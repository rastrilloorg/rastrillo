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

import { Plugin, Schema, Selection, TextSelection, keymap } from "./prosemirror/prosemirror.js";
import { mountAll } from "./rte-editor.js";
import { makeSchema } from "./rte-schema.js";
import { initialCaret, toggleMarkCmd } from "./rte-commands.js";
import { linkPlugin, openLinkPopover } from "./rte-links.js";
import { ATOM_WORD, RESERVED_ATOM_ATTRS, RESERVED_ATOM_NAMES, htmlCodec, linkOK } from "./rte-html.js";
import { markdownCodec } from "./rte-markdown.js";
import { pasteParts, plainParts } from "./rte-paste.js";
import { withoutDropped, wordsOf } from "./rte-dom.js";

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

// ---- atoms -----------------------------------------------------------------
//
// An app's atom is declared twice under one name: rte.Atom in Go, which the
// server reads, writes and renders by, and registerAtom here, which the
// editor draws by. A field lists the names it declares in
// data-rst-rte-atoms, and only those become nodes of its schema and atoms to
// its codec.
//
// The registry is kept on the page's global object, not in this module. An
// app's module imports this file by its plain name while the page links it by
// its content-hashed one (rte.Assets), and to the browser those are two
// modules with two of everything at module level; a Map here would hold the
// app's atoms in a copy no editor reads. Both copies mount (mountAll mounts a
// field once), and both read this one registry. `mounting` is shared for the
// same reason: it says the page has reached its first mount, in either copy.
const REGISTRY = Symbol.for("rastrillo.rte.atoms");
const shared = (globalThis[REGISTRY] ||= { atoms: new Map(), mounting: false });
const atoms = shared.atoms;

// registerAtom declares an app's atom under the name its fields list in
// data-rst-rte-atoms, the name its rte.Atom has:
//
//   registerAtom("mention", {
//     spec: { attrs: { id: {} }, toDOM, parseDOM, text, draggable },
//     block: false,   // true: owns a line, as rte.Atom's Block
//     nodeView,       // a ProseMirror node view for it, optional
//     plugins,        // ProseMirror plugins it needs (a menu), optional
//   });
//
// spec is makeSchema's atom spec. Its attrs are the data-* keys the atom
// keeps, without "data-", and must be the keys rte.Atom's Attrs names; the
// node also has "text", the atom's words. Every part of spec is optional:
// toDOM draws the stored tag, parseDOM reads it back, text is the words. An
// app's own parseDOM returns the words as `text` beside the attrs. Whatever
// it returns, only the declared attrs and text are kept, as strings, so a
// paste out of another page cannot hang anything else on the atom.
//
// A spec's toDOM is app code drawing untrusted values: the attrs came from
// stored content. ProseMirror sets them as attributes and text, never as
// markup, which is safe; a node view that writes innerHTML is not.
//
// Call it from a module the page loads, at any time. Registered before the
// page's first mount (DOMContentLoaded), it is simply there when editors are
// built. Registered later (a module imported after load), it mounts the
// fields that were waiting for it, once every atom they declare is in (see
// mount). A bad name or key throws, as Go's Field.Check refuses it.
export function registerAtom(name, { spec = {}, block = false, nodeView = null, plugins = [] } = {}) {
  if (!ATOM_WORD.test(name) || RESERVED_ATOM_NAMES.has(name)) throw new Error(`rte: atom name ${JSON.stringify(name)} is not [a-z][a-z0-9-]* or is the editor's own`);
  for (const k of Object.keys(spec.attrs || {})) {
    if (!ATOM_WORD.test(k) || RESERVED_ATOM_ATTRS.has(k)) throw new Error(`rte: atom ${name}: attribute ${JSON.stringify(k)} is not [a-z][a-z0-9-]* or is reserved`);
  }
  atoms.set(name, { spec, block: !!block, nodeView, plugins: plugins || [] });
  if (shared.mounting && typeof document !== "undefined") mount();
}

// declaredAtoms is the registered atoms a field names. A name nobody
// registered throws: an editor without the atom would read it as its words,
// and the next save would store them in its place. mount never asks for a
// field still waiting on one, so on a page this is a guard, not the route.
function declaredAtoms(names) {
  return names.map((name) => {
    const a = atoms.get(name);
    if (!a) throw new Error(`rte: atom ${JSON.stringify(name)} is not registered (registerAtom)`);
    return { name, keys: Object.keys(a.spec.attrs || {}), ...a };
  });
}

// atomSpec is the schema spec for a declared atom: the app's spec with the
// stored shape filled in where it gave none, its attrs defaulting to "", and
// its parse rules held to the declared attrs.
function atomSpec({ name, keys, block, spec, pending }) {
  const tag = block ? "div" : "span";
  const attrs = { text: { default: "" } };
  // Pending IDs must never be readable from the clipboard or storage.
  if (pending) attrs.rtePending = { default: "" };
  for (const k of keys) attrs[k] = { default: spec.attrs[k] && spec.attrs[k].default !== undefined ? spec.attrs[k].default : "" };
  const stored = (node) => {
    if (node.attrs.rtePending) return [tag, {}, String(node.attrs.text ?? "")];
    const dom = { "data-rst-atom": name };
    for (const k of keys) if (node.attrs[k] !== "" && node.attrs[k] != null) dom[`data-${k}`] = String(node.attrs[k]);
    return [tag, dom, String(node.attrs.text ?? "")];
  };
  // The words as the codecs read them: textContent would keep a script's
  // source or a style sheet as the atom's words (wordsOf).
  const readStored = (el) => {
    const got = { text: wordsOf(el) };
    for (const k of keys) got[k] = el.getAttribute(`data-${k}`) ?? "";
    return got;
  };
  const rules = spec.parseDOM || [{ tag: `${tag}[data-rst-atom="${name}"]`, getAttrs: readStored }];
  return {
    ...spec,
    attrs,
    toDOM: spec.toDOM || stored,
    text: spec.text || ((node) => String(node.attrs.text ?? "")),
    parseDOM: rules.map((rule) => ({
      ...rule,
      getAttrs: (el) => {
        const got = rule.getAttrs ? rule.getAttrs(el) : null;
        if (got === false) return false;
        const kept = { text: String((got && got.text) ?? "") };
        for (const k of keys) kept[k] = String((got && got[k]) ?? attrs[k].default);
        return kept;
      },
    })),
  };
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
//
// An atom is a node of it only when the field declares it, and its parse
// rules keep only its declared attrs (atomSpec), as the codec does.
function schemaFor(single, off, declared = []) {
  const inlineAtoms = {};
  const blockAtoms = {};
  for (const a of declared) (a.block ? blockAtoms : inlineAtoms)[a.name] = atomSpec(a);
  const base = makeSchema({ single, marks: true, inlineAtoms, blockAtoms });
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

// The checkbox is the HTML discriminator with or without script. Until an
// edit actually writes HTML, native submission must still send exactly the
// source and choice that were visible to the writer (rte.EditorMark in Go).
const EDITOR_MARK = ".rte";

function sourceControls(field) {
  const box = beside(field, "data-rst-rte-source");
  const mark = box?.querySelector("input");
  if (box && mark?.name !== field.name + EDITOR_MARK) throw new Error("rte: missing source switch");
  const active = field.ownerDocument.activeElement === field;
  const start = field.selectionStart;
  const end = field.selectionEnd;
  const backwards = field.selectionDirection === "backward";
  let value, checked;
  function remember() {
    value = field.value;
    checked = mark?.checked;
  }
  return {
    read() {
      remember();
      // One paragraph per line keeps empty lines when a slow module arrives
      // between Return and the next keystroke. Never write into the textarea
      // just to pass an escaped version to the HTML reader.
      if (!mark || checked) return value;
      const text = value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
      return text.split("\n").map((line) => "<p>" + line + "</p>").join("");
    },
    changed: () => value !== field.value || checked !== mark?.checked,
    written() {
      if (mark) mark.checked = true;
      remember();
    },
    mounted(view) {
      if (box) box.hidden = true;
      if (!active) return;
      const doc = view.state.doc;
      // A plain paragraph adds an opening position and one extra position
      // per line break. Source markup has no 1:1 mapping to positions.
      const pos = (offset) => {
        if (doc.inlineContent) return Math.min(offset, doc.content.size);
        const breaks = value.slice(0, offset).split("\n").length;
        return Math.min(offset + breaks, doc.content.size - 1);
      };
      const selection = !mark || checked ? initialCaret(Selection.atEnd(doc)) :
        TextSelection.create(doc, pos(backwards ? end : start), pos(backwards ? start : end));
      view.dispatch(view.state.tr.setSelection(selection));
      view.focus();
    },
    destroy() {
      if (box) box.hidden = false;
    },
  };
}

// beside finds the field's toolbar or popover: the partial draws them next to
// the textarea, keyed by its name, so two forms on one page each find their
// own. A page that draws them elsewhere is searched as a whole.
function beside(field, attr) {
  const sel = `[${attr}="${CSS.escape(field.name)}"]`;
  const local = field.parentElement?.querySelector(sel);
  if (local || field.parentElement?.hasAttribute("rst-field")) return local;
  return (field.form || field.ownerDocument).querySelector(sel);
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
function clipboardParts(data, pictures) {
  const html = readClipboard(data, "text/html");
  if (html) {
    const parts = pasteParts(readQuietly(html), { link: validateLink }).parts;
    // Some applications supply only a thumbnail in the HTML flavour.
    if (parts.length || !pictures || !data.files?.length) return parts;
  }
  const text = readClipboard(data, "text/plain");
  return text ? plainParts(text).parts : null;
}

// An Office selection can carry a PNG alongside its words. Inspect
// the inert markup so neither style sheets nor image URLs go live.
function clipboardHasWords(data) {
  if (readClipboard(data, "text/plain").trim()) return true;
  const html = readClipboard(data, "text/html");
  if (!html) return false;
  const holder = document.createElement("template");
  holder.innerHTML = withoutDropped(quietStyles(html));
  return !!wordsOf(holder.content).trim();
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
  const holder = document.createElement("template");
  holder.innerHTML = quietStyles(html);
  const copy = (node) => ({
    nodeType: node.nodeType,
    nodeName: node.nodeName,
    nodeValue: node.nodeValue,
    getAttribute: node.nodeType === 1 ? (name) => node.getAttribute(name === "style" ? QUIET : name) : undefined,
    childNodes: [...node.childNodes].map(copy),
  });
  return copy(holder.content);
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
// before the editor's handler runs, and a drop) see the same renamed HTML,
// with what is never words already gone (withoutDropped): ProseMirror reads
// it into a live document, where a <style> would apply, against the CSP.
const quietPaste = () => new Plugin({ props: { transformPastedHTML: (html) => withoutDropped(quietStyles(html)) } });

// fieldSetup is a field's schema and codec from what its markup says: its
// stored format by name, whether it is one line, the features it refuses and
// the atoms it declares, by the names rte.Field gives them. optionsFor reads
// those off the textarea; the codec parity tests call this directly, so they
// hold the same schema and codec the editor gets.
export function fieldSetup({ format, single = false, off = [], atoms: names = [], pictures = false }) {
  const base = CODECS[format];
  if (!base) throw new Error(`rte: unknown format ${JSON.stringify(format ?? "")}`);
  const declared = declaredAtoms(names);
  if (pictures) {
    if (single || names.includes("picture")) throw new Error("rte: incompatible picture field");
    declared.push({
      name: "picture", block: true, pending: true, keys: ["ref"],
      spec: { attrs: { ref: {} }, keepOnInsert: true }, plugins: [],
    });
  }
  const defs = {};
  for (const a of declared) defs[a.name] = { block: a.block, attrs: a.keys };
  // withOff takes an array and refuses an unknown name, so a misspelt
  // feature fails the mount instead of being quietly allowed.
  const codec = base.withOff(off).withAtoms(defs);
  return { schema: schemaFor(single, off, declared), codec, declared };
}

// optionsFor reads one field's mount options off the page. Anything wrong
// with the markup throws, and mountAll leaves that field the plain textarea
// it was, marked data-rte-failed.
const split = (v) => (v || "").split(/\s+/).filter(Boolean);

export function optionsFor(field) {
  const d = field.dataset;
  const off = split(d.rstRteOff);
  const single = field.hasAttribute("data-rst-rte-single");
  const panel = beside(field, "data-rst-rte-pictures");
  let setup;
  try {
    setup = fieldSetup({ format: d.rstRteFormat, single, off, atoms: split(d.rstRteAtoms), pictures: !!panel });
  } catch (err) {
    throw new Error(`${err.message} on #${field.id}`);
  }
  const { schema, codec, declared } = setup;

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
  const nodeViews = {};
  for (const a of declared) {
    plugins.push(...a.plugins);
    if (a.nodeView) nodeViews[a.name] = a.nodeView;
  }
  if (single) {
    const keys = { "Mod-b": toggleMarkCmd("bold"), "Mod-i": toggleMarkCmd("italic") };
    if (links) {
      plugins.push(linkPlugin(links));
      keys["Mod-k"] = openLinkPopover;
    }
    plugins.push(keymap(keys));
  }

  const pictures = panel ? shared.pictureTools(field, panel, clipboardHasWords) : null;
  if (pictures) {
    plugins.push(...pictures.plugins);
    nodeViews.picture = pictures.nodeView;
  }
  return {
    source: sourceControls(field),
    commands: pictures ? { picture: pictures.pick } : {},
    validate: pictures?.validate,
    drop: pictures?.drop,
    schema,
    codec,
    single,
    toolbar: beside(field, "data-rst-rte-toolbar"),
    links,
    plugins,
    nodeViews,
    paste: { parts: (data) => clipboardParts(data, pictures) },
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

// mount mounts every field that can be mounted now. A field declaring an
// atom no module has registered yet waits instead, as the plain textarea it
// is (usable, posting its value), marked data-rte-waiting with the missing
// names. It is not failed: mountAll never retries a failed field, and an
// app's module may yet register the atom, which calls this again (an
// atom module imported after the page loaded runs after the first mount).
// If the atom never comes the field stays the textarea. That is said once,
// with console.warn rather than console.error: nothing is broken and nothing
// is lost, only the editor is missing, and the page's own error watchers
// (Rastrillo's harness fails a test on any console error) should not hear a
// slow module as a failure.
export function mount() {
  shared.mounting = true;
  for (const field of document.querySelectorAll("textarea[data-rst-rte]")) {
    if (field.dataset.rteWired || field.dataset.rteFailed) continue;
    // Keep the uploader out of text-only pages. Both copies of this
    // entry module can see the same field during an asynchronous import.
    if (!shared.pictureTools && beside(field, "data-rst-rte-pictures")) {
      field.dataset.rteWaiting = "picture";
      shared.loadingPictures ||= import("./rte-pictures.js").then((module) => {
        shared.pictureTools = module.pictureTools;
        mount();
      }).catch((error) => {
        console.error("rte: loading the picture editor failed", error);
      });
      continue;
    }
    const missing = split(field.dataset.rstRteAtoms).filter((name) => !atoms.has(name)).join(" ");
    if (!missing) {
      delete field.dataset.rteWaiting;
      continue;
    }
    if (field.dataset.rteWaiting !== missing) {
      console.warn(`rte: #${field.id} waits for atom ${missing} (registerAtom); until then it is a plain textarea`);
    }
    field.dataset.rteWaiting = missing;
  }
  mountAll("textarea[data-rst-rte]:not([data-rte-waiting])", optionsFor, {
    afterMount: labelEditor,
  });
}

// Not readyState === "loading": module scripts run while it is
// "interactive", before DOMContentLoaded, so that test would mount ahead of
// the app's later modules. A module imported after DOMContentLoaded has gone
// cannot know it has, so load is listened for too; mountAll skips a field it
// has already mounted or put back, so the second call does nothing.
//
// Where there is no page (a test importing this file under Node for
// fieldSetup) there is nothing to mount.
if (typeof document !== "undefined") {
  if (document.readyState === "complete") mount();
  else {
    document.addEventListener("DOMContentLoaded", mount, { once: true });
    window.addEventListener("load", mount, { once: true });
  }
}
