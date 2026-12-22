// Links: the popover that makes, changes and removes one, and the rule for a
// pasted address.
//
// Which addresses may be stored is the APP's rule, handed in as
// validate(typed) → the address to store, or "" to refuse. rte never decides
// what a link may point at, and it never keeps one the app refused: a refused
// address shows the app's own words for why and stores nothing.
//
// The popover is the app's element (empty, hidden); rte fills it with a label,
// an address box, the app's own pages if it has any, and add/cancel/remove
// buttons, every word from `words`. It is marked data-rte-owned, so focus
// moving into it is not the editor losing focus: the change event waits until
// it closes (rte-editor.js, settle).

import { Plugin, PluginKey, TextSelection } from "./prosemirror/prosemirror.js";
import { pasteLink } from "./rte-paste.js";

const key = new PluginKey("rte-links");

// linkPlugin carries one editor's link settings.
//
//   popover        the element the popover is drawn in
//   words          label, hint, add, cancel, remove, invalid, pages, or
//   validate(s)    the app's rule: the address to store, or ""
//   pages          [{value, title, path}]: places of the app's own a link can
//                  point at, offered above the address box. value is stored
//                  as the address as it is, never run through validate —
//                  only the picker can make one.
//   display(href)  how a stored address reads in the box (default: as is)
export function linkPlugin({ popover, words = {}, validate, pages = [], display = (h) => h }) {
  popover.setAttribute("data-rte-owned", "");
  popover.hidden = true;
  return new Plugin({
    key,
    state: {
      init: () => ({ popover, words, validate, pages, display }),
      apply: (_tr, value) => value,
    },
    view: () => ({ destroy: () => closePopover(popover) }),
    props: {
      // Escape closes an open popover from the EDITOR as well as from inside
      // it. Focus is usually in the address box, but it does not have to be:
      // an app can put it back in the words, and Escape there has to mean the
      // popover rather than whatever surrounds the editor. Answering it here
      // makes ProseMirror preventDefault the press, which is what tells the
      // page's own Escape handlers (a modal, a sheet, an open menu) that this
      // layer has taken it.
      handleKeyDown(_view, event) {
        if (event.key !== "Escape" || popover.hidden || !popover.rteCancel) return false;
        popover.rteCancel();
        return true;
      },
      // A click on a link opens the popover on it, which is how a link is
      // changed or taken off without knowing the shortcut. The caret goes
      // inside the link first — at least one character in, so a click on
      // its first letter is inside it too — and the popover opens on that.
      handleClick(view, pos, event) {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return false;
        const a = event.target && event.target.closest ? event.target.closest("a[data-rte-href]") : null;
        if (!a || !view.dom.contains(a)) return false;
        const start = view.posAtDOM(a, 0);
        const at = Math.min(Math.max(pos, start + 1), view.state.doc.content.size);
        view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, at)));
        return openLinkPopover(view.state, view.dispatch, view);
      },
    },
  });
}

// linkRange is the stretch a link command acts on: the whole link the caret
// is in, or the selection.
export function linkRange(state) {
  const type = state.schema.marks.link;
  const { from, to, empty, $from } = state.selection;
  if (!type || !empty) return { from, to, href: "" };
  const mark = type.isInSet($from.marks()) || ($from.nodeBefore && type.isInSet($from.nodeBefore.marks));
  if (!mark) return { from, to, href: "" };
  // Walk the line's children for the run of this one link around the caret.
  const runs = [];
  let run = null;
  let at = $from.start();
  $from.parent.forEach((child) => {
    const end = at + child.nodeSize;
    if (mark.isInSet(child.marks)) {
      if (run) run.to = end;
      else runs.push((run = { from: at, to: end }));
    } else {
      run = null;
    }
    at = end;
  });
  const hit = runs.find((r) => from >= r.from && from <= r.to);
  if (!hit) return { from, to, href: "" };
  return { from: hit.from, to: hit.to, href: mark.attrs.href };
}

// setLink puts href on range (replacing any link there), or takes the link
// off when href is "". A bare caret with an address gets the words to carry
// it: the title given, or the address itself.
export function setLink(state, dispatch, range, href, words) {
  const type = state.schema.marks.link;
  if (!type) return false;
  if (!dispatch) return true;
  let tr = state.tr;
  let { from, to } = range;
  if (href && from === to) {
    const text = words || href;
    tr = tr.insertText(text, from, to);
    to = from + text.length;
  }
  tr = tr.removeMark(from, to, type);
  if (href) tr = tr.addMark(from, to, type.create({ href }));
  tr.setSelection(TextSelection.create(tr.doc, to));
  dispatch(tr.scrollIntoView());
  return true;
}

// linkOverSelection is the paste rule: a clipboard holding only an address,
// pasted over words, links the words instead of replacing them. Redirector
// wrappers are unwrapped and http tried as https (rte-paste.js), then the
// app's rule decides.
export function linkOverSelection(view, text) {
  const conf = key.getState(view.state);
  if (!conf || view.state.selection.empty) return false;
  const typed = String(text || "").trim();
  if (!typed || /\s/.test(typed)) return false;
  const href = pasteLink(typed, conf.validate);
  if (!href) return false;
  const { from, to } = view.state.selection;
  return setLink(view.state, view.dispatch, { from, to }, href);
}

// openLinkPopover is the command behind Mod-k and the toolbar's link button.
export function openLinkPopover(state, dispatch, view) {
  const conf = key.getState(state);
  if (!conf || !state.schema.marks.link) return false;
  if (!dispatch || !view) return true;
  const range = linkRange(state);
  const { popover, words, validate, pages, display } = conf;
  // One popover at a time: an open one is closed first, or its outside-click
  // listener would be overwritten here and never removed.
  closePopover(popover);
  const editor = view.dom.rteEditor;
  const id = `${view.dom.id || "rte"}-link`;

  popover.replaceChildren();
  popover.setAttribute("role", "dialog");
  popover.setAttribute("aria-label", words.label || "Link");
  const label = el("label", { for: `${id}-to` }, words.label || "Link");
  const input = el("input", { id: `${id}-to`, type: "text", autocomplete: "off", spellcheck: "false" });
  input.placeholder = words.hint || "";
  const err = el("p", { class: "err", role: "alert" }, words.invalid || "That address can't be used.");
  err.hidden = true;
  const go = el("button", { type: "button", "data-rte-link-go": "" }, words.add || "Add link");
  const cancel = el("button", { type: "button", "data-rte-link-cancel": "" }, words.cancel || "Cancel");
  const remove = el("button", { type: "button", "data-rte-link-remove": "" }, words.remove || "Remove link");
  remove.hidden = !range.href;
  const isPage = pages.some((p) => p.value === range.href);
  input.value = range.href && !isPage ? display(range.href) : "";

  popover.append(label);
  if (pages.length) {
    // The pages go in a list of their own, each row its title and, when it
    // has one, its path: two pages can be called nearly the same thing, and
    // where each lives is what tells them apart.
    const box = el("div", { class: "rte-link-pages" });
    if (words.pages) box.append(el("p", { "data-rte-link-pages-head": "" }, words.pages));
    const list = el("div", { "data-rte-link-list": "" });
    for (const p of pages) {
      const b = el("button", { type: "button", "data-rte-link-page": p.value },
        el("span", p.untitled ? { "data-rte-link-title": "", "data-untitled": "" } : { "data-rte-link-title": "" }, p.title));
      if (p.path) b.append(el("span", { "data-rte-link-path": "" }, p.path));
      if (p.value === range.href) b.setAttribute("aria-current", "true");
      b.addEventListener("click", () => done(p.value, p.title));
      list.append(b);
    }
    box.append(list);
    if (words.or) box.append(el("p", { "data-rte-link-or": "" }, words.or));
    popover.append(box);
  }
  popover.append(input, err, el("div", { class: "rte-link-row" }, go, cancel, remove));

  // done applies an answer ("" removes) and closes. The range is read against
  // the state as it is now, which is the one the popover opened on: nothing
  // edits the document while focus is in the popover.
  function done(href, title) {
    if (href !== null) setLink(view.state, view.dispatch, range, href, title);
    close();
    view.focus();
  }
  function submit() {
    const stored = validate ? validate(input.value) : "";
    if (!stored) {
      err.hidden = false;
      input.focus();
      return;
    }
    done(stored);
  }
  function close() {
    closePopover(popover);
    if (editor) editor.settle();
  }

  go.addEventListener("click", submit);
  cancel.addEventListener("click", () => done(null));
  remove.addEventListener("click", () => done(""));
  input.addEventListener("input", () => { err.hidden = true; });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); submit(); }
  });
  // Escape is bound on the POPOVER, not on the address box: the box is only
  // where focus starts. Tab moves it to a page row, to Add, to Cancel or to
  // Remove, and Escape from any of those used to do nothing at all — the
  // press went to the page instead, where a sheet or modal around the editor
  // would take it as its own dismissal (reported live 2026-09-14).
  bindCancelKey(popover);
  popover.rteCancel = () => done(null);
  // A press anywhere outside closes it, keeping whatever was typed out of the
  // document. Capture, so a handler that stops the event cannot keep it open.
  const outside = (e) => {
    if (!popover.contains(e.target)) close();
  };
  popover.rteOutside = outside;
  popover.ownerDocument.addEventListener("mousedown", outside, true);

  // Beside the words, and kept on the screen: a link near the right edge or
  // the foot of the window would otherwise open a popover partly off it.
  const at = view.coordsAtPos(range.from);
  const win = popover.ownerDocument.defaultView;
  popover.style.position = "fixed";
  popover.hidden = false;
  const left = Math.min(win.innerWidth - popover.offsetWidth - 8, Math.max(8, at.left));
  const top = Math.min(win.innerHeight - popover.offsetHeight - 8, at.bottom + 4);
  popover.style.left = `${Math.round(Math.max(8, left))}px`;
  popover.style.top = `${Math.round(Math.max(8, top))}px`;
  input.focus();
  input.select();
  return true;
}

// bindCancelKey gives the popover its Escape, ONCE. rte fills the same
// element again on every open — an app reuses one popover per field, by id —
// so a listener added per open would stack up one deep per link ever made.
// What it closes is read off the element at press time (rteCancel), which is
// the open popover's own cancel and null when nothing is open.
function bindCancelKey(popover) {
  if (popover.rteKeys) return;
  popover.rteKeys = true;
  popover.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !popover.rteCancel) return;
    // Kept from the page: this closes the popover and nothing behind it.
    // stopPropagation is the half that keeps a sheet or modal open;
    // preventDefault is the half every other Escape handler reads.
    e.preventDefault();
    e.stopPropagation();
    popover.rteCancel();
  });
}

function closePopover(popover) {
  if (popover.rteOutside) {
    popover.ownerDocument.removeEventListener("mousedown", popover.rteOutside, true);
    popover.rteOutside = null;
  }
  // Nothing to cancel while it is shut: this is what stops a stray Escape
  // from a later, unrelated press reopening the question.
  popover.rteCancel = null;
  popover.hidden = true;
}

function el(name, attrs, ...kids) {
  const node = document.createElement(name);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  node.append(...kids);
  return node;
}
