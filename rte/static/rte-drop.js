// Dropping things into an editor, and a drop that misses one.
//
// Three kinds of drag reach an editor, and each is decided differently:
//
//   - Files, from the desktop or another program. The app decides what they
//     mean (files hook): it may take them, refuse them with its own note, or
//     ignore them. rte only works out WHERE they would go.
//   - Words or markup from somewhere else (another page, another program).
//     They go through the app's paste reader, exactly as a paste of the same
//     thing would, and land where they are let go.
//   - Something already in the editor. Words move the way ProseMirror moves
//     them. An atom that owns a line moves to a gap between lines instead,
//     in one transaction, so one undo puts it back.
//
// Anything that owns a line lands in a GAP BETWEEN LINES, never inside one.
// A line is a top-level node (a line of words or an atom) or one list item,
// so a gap can be inside a list, and the list is split around what lands
// there. While such a drag is over the editor, a line is drawn in that gap.
// prosemirror-dropcursor still draws its own caret for words, where its
// answer is the right one; for a line-owning drag it would point at a place
// the drop does not use, so it is kept quiet for that drag.
//
// No words and no app fields: the app passes hooks.

import { Plugin, NodeSelection } from "./prosemirror/prosemirror.js";
import { caretAfter } from "./rte-commands.js";
import { registerPending } from "./rte-pending.js";

const LIST = /_list$/;

// lineAt is the line holding pos, or null when there is none to hold it (a
// single-line document, or the very end of the document).
//
//   {from, to, node}                a top-level line
//   {from, to, node, list, index}   a list item; list is {from, to, node}
//
// A position between two top-level lines, or between two items of one list,
// belongs to the line after it. The end of a list belongs to its last item.
function lineAt(doc, pos) {
  if (doc.type.inlineContent) return null;
  const $pos = doc.resolve(pos);
  if ($pos.depth === 0) {
    const node = $pos.nodeAfter;
    if (!node) return null;
    return { from: pos, to: pos + node.nodeSize, node };
  }
  const top = $pos.node(1);
  const list = { from: $pos.before(1), to: $pos.after(1), node: top };
  if (!LIST.test(top.type.name)) return { from: list.from, to: list.to, node: top };
  if ($pos.depth === 1) {
    // Between two items (or at either end inside the list): the hole before
    // an item is that item's line, and the end is the last item's.
    const index = $pos.nodeAfter ? $pos.index(1) : $pos.index(1) - 1;
    let from = list.from + 1;
    for (let i = 0; i < index; i++) from += top.child(i).nodeSize;
    const node = top.child(index);
    return { from, to: from + node.nodeSize, node, list, index };
  }
  return { from: $pos.before(2), to: $pos.after(2), node: $pos.node(2), list, index: $pos.index(1) };
}

// snapToLineGap is the gap between lines nearest pos, on side "before" or
// "after" of the line holding it. With no side it takes the edge of the half
// pos is in (an empty line, or an atom, answers before). A list item's inner
// edges are gaps inside the list; its first item's before and its last item's
// after are the list's own edges. null in a single-line document.
export function snapToLineGap(doc, pos, side) {
  if (doc.type.inlineContent) return null;
  const line = lineAt(doc, pos);
  if (!line) return pos;
  if (side !== "before" && side !== "after") {
    const size = line.node.content.size;
    const offset = pos - (line.from + 1);
    side = size === 0 || offset * 2 < size ? "before" : "after";
  }
  if (line.list) {
    if (side === "before" && line.index === 0) return line.list.from;
    if (side === "after" && line.index === line.list.node.childCount - 1) return line.list.to;
  }
  return side === "before" ? line.from : line.to;
}

// insertAtGap inserts nodes at gap and answers where the first of them went.
// Inside a list the list is split at the gap first, and the nodes go between
// the two lists that leaves.
export function insertAtGap(tr, gap, nodes) {
  const $gap = tr.doc.resolve(gap);
  if ($gap.depth === 0) {
    tr.insert(gap, nodes);
    return gap;
  }
  tr.split(gap);
  // split closes the list at gap and opens a new one after it, so gap is now
  // the end of the first list and gap + 1 the position between the two.
  tr.insert(gap + 1, nodes);
  return gap + 1;
}

// moveAtomTr is the transaction that moves the line-owning atom at from to
// gap, selecting it where it lands, or null when nothing would move (gap is
// either edge of the atom itself) or from holds no such atom. Every attr goes
// with it. Two lists of one kind left side by side by the move become one, as
// they would have been had the atom never stood between them.
export function moveAtomTr(state, from, gap) {
  const node = state.doc.nodeAt(from);
  if (!node || node.isInline || !node.isAtom) return null;
  if (gap === from || gap === from + node.nodeSize) return null;
  const tr = state.tr.delete(from, from + node.nodeSize);
  const $at = tr.doc.resolve(from);
  if ($at.depth === 0 && $at.nodeBefore && $at.nodeAfter && LIST.test($at.nodeBefore.type.name) &&
      $at.nodeBefore.type === $at.nodeAfter.type) {
    tr.join(from);
  }
  const at = insertAtGap(tr, tr.mapping.map(gap), [node]);
  tr.setSelection(NodeSelection.create(tr.doc, at));
  return tr;
}

// insertPendingAtGap puts atoms still waiting on their work at gap, in order,
// as one transaction and so one undo step, with the caret after the last.
// items are [{id, node}]. Every id is registered BEFORE the insert, whose own
// sweep would otherwise take the atoms straight back out (rte-pending.js).
export function insertPendingAtGap(view, gap, items) {
  if (!items.length) return;
  for (const item of items) registerPending(view, item.id);
  const tr = view.state.tr;
  const nodes = items.map((item) => item.node);
  let last = insertAtGap(tr, gap, nodes);
  for (const n of nodes.slice(0, -1)) last += n.nodeSize;
  tr.setSelection(caretAfter(tr.doc, last));
  view.dispatch(tr.scrollIntoView());
}

// dropPlugin owns every drop into an editor.
//
//   files(list, {view, gap, event})   takes every drag that carries files. gap
//                                     is where a line-owning thing would go
//                                     (null in a single-line editor). With no
//                                     hook the drop is swallowed: nothing is
//                                     inserted and the browser does not open
//                                     the file.
//   text(dataTransfer, event)         the app's paste reader: parts, or null
//                                     for ProseMirror's own drop.
//   insertParts(view, parts, pos)     puts parts in at pos.
export function dropPlugin({ files = null, text = null, insertParts } = {}) {
  let line = null; // the gap line's element, while one is drawn
  let removal = -1;

  const hide = () => {
    clearTimeout(removal);
    if (line) line.remove();
    line = null;
  };

  const show = (view, gap) => {
    const rect = gapRect(view, gap);
    const parent = view.dom.offsetParent;
    if (!rect || !parent) return hide();
    if (!line) {
      line = parent.appendChild(view.dom.ownerDocument.createElement("div"));
      line.className = "rte-dropcursor prosemirror-dropcursor-block";
      line.style.cssText = "position: absolute; z-index: 50; pointer-events: none;";
    }
    // The same arithmetic prosemirror-dropcursor uses, so both lines sit in
    // one coordinate system whatever the page's scrolling and scaling.
    const doc = view.dom.ownerDocument;
    let left, top;
    if (parent === doc.body && getComputedStyle(parent).position === "static") {
      left = -doc.defaultView.pageXOffset;
      top = -doc.defaultView.pageYOffset;
    } else {
      const p = parent.getBoundingClientRect();
      left = p.left - parent.scrollLeft * (p.width / parent.offsetWidth || 1);
      top = p.top - parent.scrollTop * (p.height / parent.offsetHeight || 1);
    }
    line.style.left = rect.left - left + "px";
    line.style.top = rect.top - top + "px";
    line.style.width = rect.right - rect.left + "px";
    line.style.height = rect.bottom - rect.top + "px";
    // A drag that leaves the window never says so to the page.
    clearTimeout(removal);
    removal = setTimeout(hide, 5000);
  };

  const over = (view, event) => {
    const kind = shapeOf(view, event);
    if (!kind) return false;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = kind === "files" ? "copy" : "move";
    // prosemirror-dropcursor listens on the same element, attached after
    // ProseMirror's own listener (the one running this), so stopping the
    // event here keeps it from drawing a second line for this drag.
    event.stopImmediatePropagation();
    const gap = gapAt(view, event);
    if (gap === null) hide();
    else show(view, gap);
    return false;
  };

  return new Plugin({
    view: () => ({ destroy: hide }),
    props: {
      handleDOMEvents: {
        dragenter: over,
        dragover: over,
        dragleave(view, event) {
          if (!event.relatedTarget || !view.dom.contains(event.relatedTarget)) hide();
          return false;
        },
        dragend() {
          hide();
          return false;
        },
        // Never preventDefault here and never answer true: ProseMirror reads
        // either as "handled" and skips its own drop, which is what calls
        // handleDrop below. The one exception is a file drop at a point
        // ProseMirror cannot place, where it would call nothing at all.
        drop(view, event) {
          hide();
          const dt = event.dataTransfer;
          if (dt && dt.files && dt.files.length && !view.posAtCoords(coords(event))) {
            event.preventDefault();
            return true;
          }
          return false;
        },
      },

      handleDrop(view, event, slice, moved) {
        hide();
        const dt = event.dataTransfer;
        const list = dt && dt.files ? [...dt.files] : [];
        if (list.length) {
          event.preventDefault();
          const before = view.state.doc;
          if (files) files(list, { view, gap: gapAt(view, event), event });
          // What went in has the caret after it, ready to type on from.
          if (view.state.doc !== before) view.focus();
          return true;
        }
        const one = slice && slice.openStart === 0 && slice.openEnd === 0 && slice.content.childCount === 1
          ? slice.content.firstChild : null;
        if (moved && one && !one.isInline && one.isAtom) {
          const from = draggedFrom(view, one);
          if (from === null) return false;
          const gap = gapAt(view, event);
          if (gap === null) return false;
          const tr = moveAtomTr(view.state, from, gap);
          if (tr) view.dispatch(tr.setMeta("uiEvent", "drop").scrollIntoView());
          view.focus();
          return true;
        }
        if (view.dragging || readData(dt, "text/html").includes("data-pm-slice")) return false;
        if (text && dt) {
          const parts = text(dt, event);
          if (parts !== null && parts !== undefined) {
            const at = view.posAtCoords(coords(event));
            if (parts.length && at) {
              insertParts(view, parts, at.pos);
              view.focus();
            }
            return true;
          }
        }
        return false;
      },
    },
  });
}

// shapeOf says whether a drag owns a line: "files" for files, "move" for one
// atom of this editor that owns a line, "" for anything else (words).
function shapeOf(view, event) {
  const dt = event.dataTransfer;
  if (dt && dt.types && [...dt.types].includes("Files")) return "files";
  const slice = view.dragging && view.dragging.slice;
  if (slice && slice.openStart === 0 && slice.openEnd === 0 && slice.content.childCount === 1) {
    const node = slice.content.firstChild;
    if (!node.isInline && node.isAtom) return "move";
  }
  return "";
}

// draggedFrom is where the atom being dragged starts. ProseMirror records the
// node selection it dragged on view.dragging.node; failing that, the editor's
// own node selection. Either is believed only when an atom of the dragged
// type is there. Not eq: an atom waiting on work can be finished mid-drag, and
// its attrs then differ from the slice's copy.
function draggedFrom(view, atom) {
  const doc = view.state.doc;
  const fits = (sel) => {
    if (!sel || typeof sel.from !== "number") return false;
    const node = doc.nodeAt(sel.from);
    return !!node && node.type === atom.type && !node.isInline;
  };
  const dragged = view.dragging && view.dragging.node;
  if (fits(dragged)) return dragged.from;
  const sel = view.state.selection;
  if (sel instanceof NodeSelection && fits(sel)) return sel.from;
  return null;
}

// gapAt is the gap between lines at the pointer: the line under it, and the
// edge of that line on the side of its middle the pointer is on.
function gapAt(view, event) {
  const doc = view.state.doc;
  if (doc.type.inlineContent) return null;
  const found = view.posAtCoords(coords(event));
  if (!found) return null;
  const pos = found.inside >= 0 ? found.inside : found.pos;
  const line = lineAt(doc, pos);
  if (!line) return snapToLineGap(doc, pos);
  const dom = view.nodeDOM(line.from);
  let side;
  if (dom && dom.getBoundingClientRect) {
    const r = dom.getBoundingClientRect();
    side = event.clientY < r.top + r.height / 2 ? "before" : "after";
  }
  return snapToLineGap(doc, pos, side);
}

// gapRect is where the line for a gap is drawn: across the line beside it,
// halfway between the line above and the line below, 2px tall.
function gapRect(view, gap) {
  const $gap = view.state.doc.resolve(gap);
  const before = $gap.nodeBefore;
  const after = $gap.nodeAfter;
  const prev = before ? view.nodeDOM(gap - before.nodeSize) : null;
  const next = after ? view.nodeDOM(gap) : null;
  const a = prev && prev.getBoundingClientRect ? prev.getBoundingClientRect() : null;
  const b = next && next.getBoundingClientRect ? next.getBoundingClientRect() : null;
  if (!a && !b) return null;
  const y = a && b ? (a.bottom + b.top) / 2 : a ? a.bottom : b.top;
  const box = a || b;
  return { left: box.left, right: box.right, top: y - 1, bottom: y + 1 };
}

// strayDropGuard keeps a drop that misses every editor inside scope (a form)
// from doing what a browser does with one: open the dropped file in place of
// the page. A drop onto an editor, a file input, a text control or anything
// editable is left alone. Installing it twice on one scope installs it once.
// Answers the function that takes it off.
const guarded = new WeakMap();
const TEXT_CONTROLS = ["textarea", "[contenteditable]:not([contenteditable=false])",
  ...["file", "text", "search", "url", "email", "tel", "password", "number"].map((t) => `input[type=${t}]`),
  "input:not([type])"].join(", ");
export function strayDropGuard(scope, { owns = (el) => !!el.closest(".rte-editor") } = {}) {
  if (!scope) return () => {};
  if (guarded.has(scope)) return guarded.get(scope);
  const refuse = (event) => {
    if (event.defaultPrevented) return;
    let el = event.target;
    if (el && el.nodeType !== 1) el = el.parentElement;
    if (!el || !el.closest) return;
    if (owns(el)) return;
    if (el.closest(TEXT_CONTROLS)) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "none";
  };
  scope.addEventListener("dragover", refuse);
  scope.addEventListener("drop", refuse);
  const remove = () => {
    scope.removeEventListener("dragover", refuse);
    scope.removeEventListener("drop", refuse);
    guarded.delete(scope);
  };
  guarded.set(scope, remove);
  return remove;
}

function coords(event) {
  return { left: event.clientX, top: event.clientY };
}

function readData(dt, type) {
  if (!dt) return "";
  try {
    return dt.getData(type) || "";
  } catch {
    return "";
  }
}
