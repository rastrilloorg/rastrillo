// The editor, mounted over a form field that stays the field.
//
// The textarea or input an app renders is still what the form posts, and with
// script off it is still what a person types into. Mounting hides it and puts
// a ProseMirror view after it; every change to the document is written back to
// the field through the app's codec, so the field always holds what would be
// saved. rte never knows how that string is shaped — the codec does.
//
// What this file owns is everything that is the same for every app: the keys
// and their order, history, the toolbar's buttons and their pressed state, the
// field's input and change events, the placeholder, and taking it all down
// again. Words come from the app (`words`, and the field's own data-*
// attributes); rte has none of its own.

import {
  EditorState, EditorView, Plugin, keymap, baseKeymap, chainCommands,
  history, undo, redo, gapCursor, dropCursor, NodeSelection, GapCursor, TextSelection,
  DOMParser as SchemaParser,
} from "./prosemirror/prosemirror.js";
import { clipboardSerializer, unfoldClipboard } from "./rte-clipboard.js";
import {
  setLineKind, toggleMarkCmd, isLineKindActive, isMarkActive,
  backspaceOutOfList, exitEmptyListItem, exitHeadingAtEnd,
} from "./rte-commands.js";
import { linkPlugin, openLinkPopover, linkOverSelection } from "./rte-links.js";
import { dropPlugin } from "./rte-drop.js";
import { removeDropped } from "./rte-dom.js";

// The toolbar's data-cmd values, and what each runs and reports as pressed.
// The names are the ones contenteditable toolbars have always used, so an
// app's existing toolbar markup binds as it is.
const TOOLBAR = {
  bold: { run: toggleMarkCmd("bold"), pressed: (s) => isMarkActive(s, "bold") },
  italic: { run: toggleMarkCmd("italic"), pressed: (s) => isMarkActive(s, "italic") },
  heading: { run: setLineKind("heading"), pressed: (s) => isLineKindActive(s, "heading") },
  subheading: { run: setLineKind("subheading"), pressed: (s) => isLineKindActive(s, "subheading") },
  insertUnorderedList: { run: setLineKind("bullet"), pressed: (s) => isLineKindActive(s, "bullet") },
  insertOrderedList: { run: setLineKind("number"), pressed: (s) => isLineKindActive(s, "number") },
};

// ownedByDefault: an element is part of the editor when it sits inside
// something marked data-rte-owned — the popovers and menus rte opens, and any
// an app marks the same way.
const ownedByDefault = (el) => !!(el && el.closest && el.closest("[data-rte-owned]"));

// mountEditor mounts one editor over one field and returns {view, destroy,
// settle, sync}.
//
// Options:
//   schema, codec        the document shape and how it is stored (codec:
//                        {toDoc(schema, stored), toStored(doc),
//                        partsToSlice(schema, parts), and unkept(doc) for
//                        a format that cannot store every mark: keptMarks})
//   single               a one-line field: Enter does nothing, no marks
//   toolbar              an element holding [data-cmd] buttons, or null
//   words                the app's strings, for the parts of rte that speak
//   plugins              the app's plugins; they run BEFORE rte's keys, so an
//                        open menu can take Enter and Escape first
//   nodeViews            the app's node views for its atoms
//   historyDelay         ms of pause that starts a new undo step
//   owns(el)             whether focus moving to el stays inside the editor,
//                        so leaving for one of its popovers is not a change
//   links                {popover, words, validate, pages, display} to offer
//                        links (rte-links.js): Mod-k, the toolbar's link
//                        button, and a pasted address over words
//   paste                {parts(data, event) → parts or null}: the app reads a
//                        clipboard, or what a drag carries (both arrive as a
//                        DataTransfer), into runs (rte-paste.js), and the codec
//                        turns them into what is inserted. An empty list is
//                        an answer too: the paste is handled and nothing is
//                        inserted, so a clipboard holding only what the app
//                        refuses never deletes the selection it lands on.
//                        null leaves the paste to ProseMirror
//   drop                 {files(list, {view, gap, event})}: the app takes
//                        every drag carrying files (rte-drop.js). gap is the
//                        gap between lines at the pointer, null in a
//                        single-line editor. Without it a dropped file is
//                        swallowed, so it never opens in place of the page
//   atomText(node)       what an atom reads as in a copy out of the editor,
//                        plain text and HTML both, or null for its schema
//                        text (leafText) and its toDOM
export function mountEditor(field, {
  schema,
  codec,
  single = false,
  toolbar = null,
  words = {},
  plugins = [],
  nodeViews = {},
  historyDelay = 700,
  owns = ownedByDefault,
  links = null,
  paste = null,
  drop = null,
  atomText = null,
} = {}) {
  const doc = field.ownerDocument;
  const id = (field.id || "rte") + "-editor";
  const was = {
    hidden: field.hidden,
    required: field.required,
    toolbarHidden: toolbar ? toolbar.hidden : false,
  };
  const labels = [...doc.querySelectorAll(`label[for="${cssEscape(field.id)}"]`)];

  const root = doc.createElement("div");
  root.id = id;
  root.className = "rte-editor";
  root.setAttribute("role", "textbox");
  if (single) root.setAttribute("data-single", "");
  else root.setAttribute("aria-multiline", "true");
  if (field.dataset.placeholder) root.setAttribute("data-placeholder", field.dataset.placeholder);
  // What the page says ABOUT the field — its help line, its error, whether it
  // is in error — belongs to whatever people type in. The label already
  // follows the editor below; these two follow it here, or a screen reader on
  // the editor hears the field's name and never its help or its refusal.
  for (const attr of ["aria-describedby", "aria-invalid"]) {
    if (field.hasAttribute(attr)) root.setAttribute(attr, field.getAttribute(attr));
  }
  field.insertAdjacentElement("afterend", root);
  field.hidden = true;
  field.required = false;
  for (const l of labels) l.htmlFor = id;

  // From here the page is mid-swap: the field is hidden and its label points
  // at an editor that does not exist yet. Anything throwing between here and
  // the end leaves a page with nowhere to type, and mountAll below is what
  // puts it back — see the transaction there.

  const keys = [];
  if (single) {
    // A subject is one line: Return has nothing to make.
    keys.push(keymap({ Enter: () => true, "Shift-Enter": () => true }));
  } else {
    // Our lines have no soft break, so Shift-Enter is Enter.
    const enter = chainCommands(exitEmptyListItem, exitHeadingAtEnd, baseKeymap.Enter);
    keys.push(keymap({ Enter: enter, "Shift-Enter": enter, Backspace: backspaceOutOfList }));
    const marks = { "Mod-b": toggleMarkCmd("bold"), "Mod-i": toggleMarkCmd("italic") };
    if (links) marks["Mod-k"] = openLinkPopover;
    keys.push(keymap(marks));
  }
  keys.push(keymap({ "Mod-z": undo, "Shift-Mod-z": redo, "Mod-y": redo }));
  keys.push(keymap(baseKeymap));

  const toolbarPlugin = new Plugin({
    view: () => ({ update: (view) => pressButtons(toolbar, view.state) }),
  });

  let state = EditorState.create({
    schema,
    doc: codec.toDoc(schema, field.value),
    plugins: [
      ...plugins,
      ...(links && !single ? [linkPlugin(links)] : []),
      dropPlugin({
        files: drop && drop.files ? drop.files : null,
        text: paste && paste.parts ? (data, event) => paste.parts(data, event) : null,
        insertParts,
      }),
      ...keys,
      history({ newGroupDelay: historyDelay }),
      gapCursor(),
      // No colour of its own: the class carries it, so an app maps its token
      // onto --rte-drop-color. rte-drop.js draws the line for a drag that
      // owns a line, in the same class.
      dropCursor({ color: false, width: 2, class: "rte-dropcursor" }),
      ...(codec.unkept ? [keptMarks(codec)] : []),
      toolbarPlugin,
    ],
  });
  // A stored value can hold marks its own format cannot write back (a
  // hand-edited one, say); they come off before anyone sees them, outside
  // history, so the first save is not a surprise either.
  if (codec.unkept) {
    const fix = unkeptTr(state, codec);
    if (fix) state = state.apply(fix.setMeta("addToHistory", false));
  }

  // A copy's HTML is shaped for the apps it is pasted into (rte-clipboard.js),
  // and unfolded back into ProseMirror's own shape before a paste is parsed.
  // ProseMirror reads a drop through this parser too. Content that is never
  // words (removeDropped) goes first, so neither the schema's rules nor an
  // atom's parseDOM can read it into the document.
  const parser = SchemaParser.fromSchema(schema);
  const clipboardParser = {
    parseSlice: (dom, options) => {
      removeDropped(dom);
      unfoldClipboard(dom);
      return parser.parseSlice(dom, options);
    },
  };

  const view = new EditorView({ mount: root }, {
    state,
    nodeViews,
    attributes: (s) => (isEmpty(s.doc) ? { "data-empty": "" } : {}),
    // A plain-text copy reads as the text does: one line per line, a blank
    // line kept as one, an atom as its words. ProseMirror's own puts a blank
    // line between every pair of blocks and drops an atom's words.
    clipboardTextSerializer: (slice) => plainTextOf(slice.content, atomText),
    clipboardSerializer: clipboardSerializer(schema, atomText),
    clipboardParser,
    dispatchTransaction(tr) {
      view.updateState(view.state.apply(tr));
      if (tr.docChanged) sync();
    },
    // The one paste handler, as a direct prop so it runs before any plugin's.
    // An address pasted over words links them; otherwise the app's reader
    // decides what the clipboard means and the codec what it becomes, inserted
    // as one transaction so a paste is one undo step. With neither, the paste
    // is ProseMirror's own.
    //
    // A copy out of a ProseMirror editor is ProseMirror's own too, whatever the
    // app reads: its HTML carries data-pm-slice, and ProseMirror's parser reads
    // it back through the schema's parseDOM rules, atoms and marks included.
    // An app's mapper is for foreign markup and would flatten the atoms.
    handlePaste(v, event) {
      const data = event.clipboardData;
      if (links && data && linkOverSelection(v, readClipboard(data, "text/plain"))) return true;
      if (data && readClipboard(data, "text/html").includes("data-pm-slice")) return false;
      const parts = paste && paste.parts ? paste.parts(data, event) : null;
      if (!parts) return false;
      if (!parts.length) return true;
      insertParts(v, parts);
      return true;
    },
  });
  codecs.set(view, codec);
  // Reachable from its element the moment it exists, not only once the handle
  // below is finished: anything throwing between here and there would leave a
  // live view listening to a page that has moved on, and mountAll's undo finds
  // it here to destroy it. The full handle replaces this at the end.
  root.rteEditor = { view };
  pressButtons(toolbar, view.state);

  // sync writes the document to the field and says so. Every change announces
  // itself, even one that stores the same bytes, because a listener counting
  // on input to mean "the person did something" should hear about all of it.
  function sync() {
    field.value = codec.toStored(view.state.doc);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  }

  // ---- change ----------------------------------------------------------
  // A form field fires change when it loses focus holding something different
  // from what it gained focus with. Focus moving into one of the editor's own
  // popovers has not left the editor, so that blur waits; the popover closing
  // is what settles it (settle below).
  //
  // Focus moving to something focusable INSIDE the editor (an atom an app
  // draws with tabindex) has not left it either. focusin and focusout rather
  // than focus and blur, because those bubble: when focus later leaves from
  // that inner element, the root still hears about it.
  let atFocus = field.value;
  let deferred = false;
  const inside = (el) => !!el && root.contains(el);
  const onFocus = (e) => {
    if (inside(e.relatedTarget)) return;
    if (!deferred) atFocus = field.value;
  };
  const onBlur = (e) => {
    if (inside(e.relatedTarget)) return;
    if (owns(e.relatedTarget)) {
      deferred = true;
      return;
    }
    changeIfDifferent();
  };
  root.addEventListener("focusin", onFocus);
  root.addEventListener("focusout", onBlur);

  function changeIfDifferent() {
    deferred = false;
    if (field.value === atFocus) return;
    atFocus = field.value;
    field.dispatchEvent(new Event("change", { bubbles: true }));
  }

  // settle is called when an owned popover closes. It announces rte:settled on
  // the field and fires the change a blur into the popover held back.
  function settle() {
    field.dispatchEvent(new CustomEvent("rte:settled", { bubbles: true }));
    if (deferred) changeIfDifferent();
  }

  // ---- reset -------------------------------------------------------------
  // A form's reset puts each control back to its default and tells nothing
  // else. The field's default is what the page drew, which for an app that
  // draws the value's words for a page without script (rte-field's HTML
  // fields) is plain text, while the editor goes on showing the edits: a
  // submit straight after would save neither what the editor shows nor the
  // value it opened with. So a reset puts the editor back to the document it
  // was mounted with, history and all, as a reload would, and writes that
  // document's stored form over the default.
  //
  // The reset event fires BEFORE the controls are reset, and is cancelable,
  // so the work waits a task: by then the native reset has run, or an app
  // has cancelled it and there is nothing to do. No input event, as a native
  // reset fires none; an app that tracks changes hears the form's reset.
  //
  // A submit can come before that task does: a script calling form.reset()
  // and then requestSubmit() or submit() in one go. The form would post the
  // native default, an HTML field's plain words under the editor's HTML
  // mark. So a pending restore is also run the moment the form is
  // submitted, on submit (requestSubmit and a submit button) and on
  // formdata (form.submit(), which fires no submit event), where the entry
  // already read from the textarea is put right too, and only that entry
  // (replaceEntry).
  const initial = state.doc;
  const form = field.form;
  let resetTimer = 0;
  let pendingReset = null;
  const restore = () => {
    const e = pendingReset;
    pendingReset = null;
    clearTimeout(resetTimer);
    if (!e || e.defaultPrevented || view.isDestroyed) return false;
    view.updateState(EditorState.create({ schema, doc: initial, plugins: view.state.plugins }));
    field.value = codec.toStored(initial);
    atFocus = field.value;
    deferred = false;
    pressButtons(toolbar, view.state);
    return true;
  };
  const onReset = (e) => {
    clearTimeout(resetTimer);
    pendingReset = e;
    resetTimer = setTimeout(restore, 0);
  };
  const onSubmit = () => {
    restore();
  };
  const onFormData = (e) => {
    if (restore() && field.name && e.formData) replaceEntry(e.formData, form, field);
  };
  if (form) {
    form.addEventListener("reset", onReset);
    // Capture, so the value is right before any app's own submit handler
    // reads it.
    form.addEventListener("submit", onSubmit, true);
    form.addEventListener("formdata", onFormData);
  }

  // ---- toolbar -----------------------------------------------------------
  const onMouseDown = (e) => {
    // Keep the selection in the editor: a button that takes focus takes the
    // selection the command was meant for with it.
    if (e.target.closest("[data-cmd]")) e.preventDefault();
  };
  const onClick = (e) => {
    const button = e.target.closest("[data-cmd]");
    if (!button || !toolbar.contains(button)) return;
    const name = button.dataset.cmd;
    const cmd = name === "link" ? (links ? openLinkPopover : null) : TOOLBAR[name] && TOOLBAR[name].run;
    if (!cmd) return;
    e.preventDefault();
    view.focus();
    cmd(view.state, view.dispatch, view);
  };
  if (toolbar) {
    toolbar.hidden = false;
    // A host may draw the strip before this editor exists, so that the page
    // does not move when it arrives, and mark it `inert` so that nothing on it
    // can be focused, clicked or announced while it would act on nothing
    // An app may do both. This is the moment it becomes real.
    toolbar.removeAttribute("inert");
    toolbar.addEventListener("mousedown", onMouseDown);
    toolbar.addEventListener("click", onClick);
  }

  const handle = {
    view,
    field,
    words,
    owns,
    sync,
    settle,
    destroy() {
      root.removeEventListener("focusin", onFocus);
      root.removeEventListener("focusout", onBlur);
      if (form) {
        form.removeEventListener("reset", onReset);
        form.removeEventListener("submit", onSubmit, true);
        form.removeEventListener("formdata", onFormData);
      }
      clearTimeout(resetTimer);
      pendingReset = null;
      if (toolbar) {
        toolbar.removeEventListener("mousedown", onMouseDown);
        toolbar.removeEventListener("click", onClick);
        toolbar.hidden = was.toolbarHidden;
      }
      view.destroy();
      root.remove();
      field.hidden = was.hidden;
      field.required = was.required;
      for (const l of labels) l.htmlFor = field.id;
      delete field.dataset.rteWired;
    },
  };
  // Views are reachable from their DOM so an app's plugin code can find the
  // editor a node view or a menu belongs to.
  root.rteEditor = handle;
  return handle;
}

// keptMarks keeps the screen to what is stored, for a codec that cannot
// store every arrangement of marks (codec.unkept: Markdown cannot spell bold
// and italic every way they can sit inside one word). After any change that
// leaves a mark on screen that the stored value will not have, it takes that
// mark off the same characters. It is appended to the change, so one undo
// takes back both, and taking a mark off moves nothing, so the selection
// stays where it was.
//
// The alternative, leaving the screen alone, is what this replaced: the
// person saw italic, the field stored none, and the italic was gone the next
// time the page opened.
export function keptMarks(codec) {
  return new Plugin({
    appendTransaction(trs, _old, state) {
      return trs.some((tr) => tr.docChanged) ? unkeptTr(state, codec) : null;
    },
  });
}

// unkeptTr is the transaction taking codec.unkept's marks off state's
// document, or null when there are none.
function unkeptTr(state, codec) {
  const ranges = codec.unkept(state.doc);
  if (!ranges.length) return null;
  const tr = state.tr;
  for (const { from, to, mark } of ranges) tr.removeMark(from, to, state.schema.marks[mark]);
  return tr;
}

// replaceEntry puts field's value in place of the entry it contributed to
// formData, leaving every other entry where it was. formData.set would do
// it in one call and delete every other entry of the name with it: a hidden
// input sharing the name, or a second editor's value.
//
// The entry is found by counting what the controls before field in the form
// contributed under its name, as the browser built the list: in tree order,
// none from a disabled control or a button (formdata fires for
// form.submit(), which has no submitter; requestSubmit's is handled before
// the list is built), a checkbox or radio only when checked, a select one
// per selected option, a file input one per file or one for none. Then the
// whole list is written back in its own order, so names stay interleaved as
// they were.
function replaceEntry(formData, form, field) {
  const name = field.name;
  let index = 0;
  for (const el of form.elements) {
    if (el === field) break;
    if (el.name === name) index += entriesOf(el);
  }
  const entries = [...formData.entries()];
  let seen = 0;
  const at = entries.findIndex(([k]) => k === name && seen++ === index);
  if (at < 0) return;
  entries[at] = [name, field.value];
  for (const k of new Set(entries.map(([k]) => k))) formData.delete(k);
  for (const [k, v] of entries) formData.append(k, v);
}

// entriesOf is how many entries a control puts in a form's data set under
// its own name, for replaceEntry.
function entriesOf(el) {
  if (el.disabled || (el.matches && el.matches(":disabled"))) return 0;
  const tag = el.localName;
  if (tag === "button" || tag === "fieldset" || tag === "output" || tag === "object") return 0;
  if (tag === "select") return el.selectedOptions ? el.selectedOptions.length : 0;
  if (tag === "input") {
    const type = el.type;
    if (type === "submit" || type === "reset" || type === "button" || type === "image") return 0;
    if (type === "checkbox" || type === "radio") return el.checked ? 1 : 0;
    if (type === "file") return Math.max(1, el.files ? el.files.length : 0);
  }
  return 1;
}

// The codec each mounted view stores through, for insertParts.
const codecs = new WeakMap();

// insertParts puts a paste's parts in as one transaction, so it is one undo
// step: over the selection, or at pos (a drop), where the caret moves in the
// same transaction so an undo puts it back too.
export function insertParts(view, parts, pos = null) {
  const codec = codecs.get(view);
  if (!codec) return;
  const tr = view.state.tr;
  if (typeof pos === "number") tr.setSelection(TextSelection.near(tr.doc.resolve(pos)));
  tr.replaceSelection(codec.partsToSlice(view.state.schema, parts));
  // A paste ending in a block atom with nothing after it leaves that atom
  // SELECTED, and the next key typed would replace it. The caret goes
  // after it instead, as it does when an atom is inserted (insertAtom).
  const sel = tr.selection;
  if (sel instanceof NodeSelection && !sel.node.isInline) {
    const $after = tr.doc.resolve(sel.to);
    if (GapCursor.valid($after)) tr.setSelection(new GapCursor($after));
  }
  view.dispatch(tr.scrollIntoView());
}

// mountAll mounts every not-yet-mounted field matching selector under root,
// and, given a remountEvent, does the same inside every fragment that event
// announces as its detail — which is how a field that arrives after load (a
// sheet opened, a row added) gets its editor. optionsFor(field) is asked once
// per field, so one page can hold differently configured editors.
//
// Returns the handles mounted at load; later ones reach the app through
// optionsFor, which sees every field before it is mounted.
//
// EVERY FIELD IS MOUNTED AS A TRANSACTION, and that is the whole of this
// function's care. mountEditor hides the field and repoints its label before
// it builds anything, so a throw part of the way through — a codec that cannot
// read what is stored, a schema an app got wrong, a node view that blew up on
// one document — used to leave that field hidden with no editor in its place:
// a page with nowhere to type, and no way back. A host's own "did the module
// arrive" failsafe cannot see this one, because the module DID arrive.
//
// So a field that fails is put back exactly as the server rendered it — shown,
// its `required` restored, its label pointing at it again, the half-built
// editor removed and the toolbar that was drawn for it hidden — and is marked
// `data-rte-failed`, which is a fact a host's stylesheet can use: an app that
// holds a field's box for the editor that is coming has to stop holding it for
// this one. The other fields on the page still mount: one bad document must
// not cost a sheet its other editors.
//
// THE WHOLE MOUNT IS INSIDE THE TRANSACTION, not the middle of it: building
// the options can throw (an app reads the page to make them), and so can the
// app's own afterMount, which is where an app finishes the editor off. Either
// one leaves the same half-swapped page as a throw in mountEditor, so all
// three are one attempt that either stands or is taken back.
//
// The cleanup works from WHATEVER STATE the attempt reached, because it cannot
// know which line threw: a view that exists is destroyed rather than orphaned
// (its listeners and its ProseMirror state go with it), a half-built editor
// element is removed whether or not it holds a view, and the field's own
// attributes go back to what was read before any of it started.
//
// Retrying is refused rather than allowed to be harmless: a second attempt
// would run the app's optionsFor and afterMount again, and a mount that threw
// half way may have left the app holding something this file cannot see. So
// `data-rte-failed` is the mark AND the guard — one attempt per field, and the
// field stays the plain box the server rendered.
//
// The error reaches the app through onFieldError rather than the console
// alone, because what the app does about it — take away the menus and the
// toolbar it drew for that editor — is the app's to do, and is the only route
// to the controls when optionsFor is what threw.
// undoMount takes one failed attempt back, from whichever state it reached.
// Every step is written to be safe on a state that never got that far, because
// what threw is not knowable from here.
function undoMount(field, doc, was, handle, toolbar, toolbarWas) {
  // A finished handle knows how to take itself down — listeners, view, root
  // element, and the field's own attributes.
  if (handle) {
    try {
      handle.destroy();
    } catch (err) {
      console.error("rte: taking down a failed editor", field.id || "", err);
    }
  }
  // No handle: the throw was inside the mount. A view may still exist, and a
  // view that is only unlinked from the page goes on listening to the document
  // and the field it was built over, so it is destroyed rather than dropped.
  const half = field.id ? doc.getElementById(field.id + "-editor") : null;
  if (half) {
    const partial = half.rteEditor;
    if (partial && partial.view) {
      try {
        partial.view.destroy();
      } catch (err) {
        console.error("rte: destroying a half-built view for", field.id || "", err);
      }
    }
    half.remove();
  }
  field.hidden = was.hidden;
  field.required = was.required;
  for (const l of was.labels) l.htmlFor = field.id;
  delete field.dataset.rteWired;
  field.dataset.rteFailed = "1";
  // Hidden, not merely inert: every button on that strip acts on an editor
  // that is not there. Inert goes back too, for an app that shows it again.
  if (toolbar) {
    toolbar.hidden = true;
    if (toolbarWas && toolbarWas.inert) toolbar.setAttribute("inert", "");
  }
}

export function mountAll(selector, optionsFor, { root = document, remountEvent = "", afterMount = null, onFieldError = null } = {}) {
  const wire = (scope) => {
    const found = [];
    if (scope.matches && scope.matches(selector)) found.push(scope);
    if (scope.querySelectorAll) found.push(...scope.querySelectorAll(selector));
    const handles = [];
    for (const field of found) {
      if (field.dataset.rteWired || field.dataset.rteFailed) continue;
      const doc = field.ownerDocument;
      // Read BEFORE the attempt: afterwards the labels point at the editor and
      // the field's own attributes are the mount's.
      const was = {
        hidden: field.hidden,
        required: field.required,
        labels: [...doc.querySelectorAll(`label[for="${cssEscape(field.id)}"]`)],
      };
      let handle = null;
      let toolbar = null;
      let toolbarWas = null;
      try {
        const options = optionsFor(field) || {};
        toolbar = options.toolbar || null;
        if (toolbar) toolbarWas = { hidden: toolbar.hidden, inert: toolbar.hasAttribute("inert") };
        handle = mountEditor(field, options);
        if (afterMount) afterMount(handle);
        // Wired only once there is an editor, finished, to be wired to.
        field.dataset.rteWired = "1";
        handles.push(handle);
      } catch (err) {
        undoMount(field, doc, was, handle, toolbar, toolbarWas);
        // Said out loud. A restored field works, so nothing here is visible to
        // the person using it, and a failure nobody can find is one nobody
        // fixes.
        console.error("rte: mounting", field.id || selector, "failed", err);
        // After the DOM is back, so an app looking at its own controls sees a
        // page that has already been put right.
        if (onFieldError) {
          try {
            onFieldError(field, err);
          } catch (e2) {
            console.error("rte: onFieldError for", field.id || selector, "failed", e2);
          }
        }
      }
    }
    return handles;
  };
  const handles = wire(root);
  // The listener is never removed: it lives as long as the page, which is
  // exactly as long as a later field can still arrive.
  if (remountEvent) {
    const doc = root.ownerDocument || root;
    doc.addEventListener(remountEvent, (e) => {
      if (e.detail) wire(e.detail);
    });
  }
  return handles;
}

function pressButtons(toolbar, state) {
  if (!toolbar) return;
  for (const b of toolbar.querySelectorAll("[data-cmd]")) {
    const name = b.dataset.cmd;
    const pressed = name === "link" ? isMarkActive(state, "link") : TOOLBAR[name] ? TOOLBAR[name].pressed(state) : null;
    if (pressed !== null) b.setAttribute("aria-pressed", pressed ? "true" : "false");
  }
}

// plainTextOf is a fragment of a document as plain text: every line its own
// line, joined by a newline. A list item is a line, an empty line is an empty
// line, a block atom is a line, and every atom reads as atomText(node) says,
// or as its schema text when that answers null. Words from inside one line (a
// copy that starts and ends in it) are one line.
export function plainTextOf(fragment, atomText = null) {
  const leaf = (node) => {
    if (node.isText) return node.text;
    const said = atomText ? atomText(node) : null;
    if (said !== null && said !== undefined) return String(said);
    return node.type.spec.leafText ? node.type.spec.leafText(node) : "";
  };
  const lines = [];
  let words = null; // inline content met outside any line
  const collect = (node) => {
    if (node.isInline) {
      words = (words === null ? "" : words) + leaf(node);
      return;
    }
    if (words !== null) {
      lines.push(words);
      words = null;
    }
    if (node.inlineContent) {
      let line = "";
      node.forEach((child) => { line += leaf(child); });
      lines.push(line);
    } else if (node.isLeaf) {
      lines.push(leaf(node));
    } else {
      node.forEach(collect);
    }
  };
  fragment.forEach(collect);
  if (words !== null) lines.push(words);
  return lines.join("\n");
}

// isEmpty: nothing typed, which for a multi-line editor is one empty ordinary
// line — what a fresh editor and a select-all-and-delete both leave.
export function isEmpty(doc) {
  if (doc.type.inlineContent) return doc.content.size === 0;
  const first = doc.firstChild;
  return doc.childCount === 1 && first.type.name === "paragraph" && first.content.size === 0;
}

// readClipboard reads one type off a clipboard, "" when it holds none. Safari
// throws from getData for a type it will not hand over, and a paste must not
// die on that.
function readClipboard(data, type) {
  try {
    return data.getData(type) || "";
  } catch {
    return "";
  }
}

function cssEscape(s) {
  return typeof CSS !== "undefined" && CSS.escape ? CSS.escape(s) : String(s).replace(/["\\]/g, "\\$&");
}
