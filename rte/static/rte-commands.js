// The editing commands the toolbar, the keys and an app's own code run.
//
// Every one is a ProseMirror command, (state, dispatch) → boolean, and every
// one honours a MISSING dispatch: it answers whether it could run and changes
// nothing. The toolbar asks that question of every button on every update, so
// a command that ignored it would apply its edit just by being looked at.
// schema_node.mjs calls each one that way and checks.

import { Fragment, TextSelection, NodeSelection, GapCursor, toggleMark } from "./prosemirror/prosemirror.js";
import { LINE_KINDS, KIND_NODE, kindOf, isListKind } from "./rte-schema.js";

// setLineKind sets the kind of every line the selection touches. When they are
// all that kind already it sets them back to ordinary lines instead, which is
// what makes one toolbar button both put a heading on and take it off.
//
// A list kind puts each touched line in a list; neighbours of the same kind
// share one, so three bulleted lines are one list of three. A line leaving the
// middle of a list splits the list around it rather than lifting it out, since
// a list here holds lines and nothing else.
export function setLineKind(kind) {
  return (state, dispatch) => {
    if (!LINE_KINDS.includes(kind) || !state.schema.nodes[KIND_NODE[kind]]) return false;
    const { from, to } = state.selection;
    const r = linesIn(state.doc, from, to);
    const touched = r ? r.entries.filter((e) => e.touched && !e.atom) : [];
    if (!touched.length) return false;
    if (!dispatch) return true;
    const target = touched.every((e) => e.kind === kind) ? "paragraph" : kind;
    for (const e of touched) e.kind = target;
    dispatch(rebuild(state, r).scrollIntoView());
    return true;
  };
}

// toggleMarkCmd is ProseMirror's toggleMark, looked up by name on whichever
// schema the state has, so one toolbar binding serves an editor with marks and
// quietly refuses in one without.
export function toggleMarkCmd(markName) {
  return (state, dispatch) => {
    const type = state.schema.marks[markName];
    if (!type) return false;
    return toggleMark(type)(state, dispatch);
  };
}

// Adding a block must keep the writer's pictures, even when the
// selection spans several. Insert after the last one in the selection.
export function insertionGap(state) {
  const { empty, node, from, to } = state.selection;
  if (empty) return null;
  if (node) return node.type.spec.keepOnInsert ? to : null;
  let gap = null;
  state.doc.nodesBetween(from, to, (block, pos) => {
    if (block.type.spec.keepOnInsert) gap = pos + block.nodeSize;
    return false; // Only top-level blocks can own a line.
  });
  return gap;
}

// insertAtom replaces a selection unless a block must survive the edit.
// An inline insertion returns false if it would replace a picture.
//
// An inline atom goes in among the words and wears the marks around it. A
// block atom owns its line: the line it lands in is split around it, and a
// side left with nothing on it is not kept, so inserting at the start of a
// line puts the atom above the words rather than leaving an empty line behind.
// Either way the caret ends up after it, and the transaction says where the
// atom went (insertedAtomPos), for a caller that has more to do with it.
export function insertAtom(name, attrs, { ownLine } = {}) {
  return (state, dispatch) => {
    const type = state.schema.nodes[name];
    if (!type) return false;
    const { $from, $to } = state.selection;
    const gap = insertionGap(state);
    if (type.isInline && !ownLine) {
      // An inline atom cannot stand in a gap between blocks.
      if (gap !== null) return false;
      if (!$from.parent.inlineContent || !$from.parent.canReplaceWith($from.index(), $to.index(), type)) return false;
      if (!dispatch) return true;
      const node = type.create(attrs);
      const tr = state.tr.replaceSelectionWith(node);
      // replaceSelectionWith leaves the caret just after what it inserted.
      tr.setMeta(insertedKey, tr.selection.from - node.nodeSize);
      dispatch(tr.scrollIntoView());
      return true;
    }
    if (!state.schema.nodes.paragraph) return false;
    if (!dispatch) return true;
    const node = type.create(attrs);
    const tr = state.tr;
    if (gap === null && !state.selection.empty) tr.deleteSelection();
    const $pos = gap === null ? tr.selection.$from : tr.doc.resolve(gap);
    let start, end, pieces;
    if ($pos.depth === 0) {
      // Between lines already (a gap, or where a selected atom was).
      start = end = $pos.pos;
      pieces = [node];
    } else if ($pos.parent.type.name === "list_item") {
      const list = $pos.node(1);
      const index = $pos.index(1);
      const item = $pos.parent;
      const before = [], after = [];
      list.forEach((child, _, i) => { if (i < index) before.push(child); if (i > index) after.push(child); });
      const head = item.content.cut(0, $pos.parentOffset);
      const tail = item.content.cut($pos.parentOffset);
      if (head.size) before.push(item.type.create(item.attrs, head));
      if (tail.size) after.unshift(item.type.create(item.attrs, tail));
      start = $pos.before(1);
      end = $pos.after(1);
      pieces = [];
      if (before.length) pieces.push(list.type.create(list.attrs, before));
      pieces.push(node);
      if (after.length) pieces.push(list.type.create(list.attrs, after));
    } else {
      const line = $pos.node(1);
      const head = line.content.cut(0, $pos.parentOffset);
      const tail = line.content.cut($pos.parentOffset);
      start = $pos.before(1);
      end = $pos.after(1);
      pieces = [];
      if (head.size) pieces.push(line.type.create(line.attrs, head));
      pieces.push(node);
      if (tail.size) pieces.push(line.type.create(line.attrs, tail));
    }
    tr.replaceWith(start, end, Fragment.from(pieces));
    let atomPos = start;
    for (const p of pieces) { if (p === node) break; atomPos += p.nodeSize; }
    tr.setSelection(caretAfter(tr.doc, atomPos));
    tr.setMeta(insertedKey, atomPos);
    dispatch(tr.scrollIntoView());
    return true;
  };
}

const insertedKey = "rteInsertedAtom";

// insertedAtomPos is where insertAtom put its atom in the document tr leaves,
// or null for a transaction insertAtom did not make. A caller that adds steps
// of its own after the insert (a space after an inline atom) adds them after
// the atom, so the position still holds.
export function insertedAtomPos(tr) {
  const at = tr.getMeta(insertedKey);
  return typeof at === "number" ? at : null;
}

// ProseMirror may select a block atom at either end of a draft on mount.
// Start where inserting it would leave the caret so typing keeps it.
export function initialCaret(selection) {
  const { node, $from } = selection;
  return node?.isBlock && node.isAtom ? caretAfter($from.doc, $from.pos) : selection;
}

// caretAfter is where the caret goes once an atom is on its own line: into the
// words that follow it, or into the gap after it when nothing follows.
export function caretAfter(doc, atomPos) {
  const after = atomPos + doc.nodeAt(atomPos).nodeSize;
  const next = doc.nodeAt(after);
  if (next && next.isTextblock) return TextSelection.create(doc, after + 1);
  if (next && next.type.name.endsWith("_list")) return TextSelection.create(doc, after + 2);
  const $after = doc.resolve(after);
  if (GapCursor.valid($after)) return new GapCursor($after);
  return NodeSelection.create(doc, atomPos);
}

// setLineOnly puts a condition on every line the selection touches, or
// between from and to when they are given ("" takes it off). A list is one
// unit here: touching any item sets the whole list, because a condition is
// on whole paragraphs and a list is one (rebuild keeps lists that way).
export function setLineOnly(value, from, to) {
  return (state, dispatch) => {
    if (!state.schema.nodes.paragraph) return false;
    const a = from ?? state.selection.from;
    const b = to ?? state.selection.to;
    const hit = [];
    state.doc.forEach((node, offset) => {
      if (kindOf(node) && a <= offset + node.nodeSize - 1 && b >= offset + 1) hit.push({ node, offset });
    });
    if (!hit.length) return false;
    if (!dispatch) return true;
    const tr = state.tr;
    for (const { node, offset } of hit) {
      if (isListKind(kindOf(node))) {
        node.forEach((item, off) => tr.setNodeMarkup(offset + 1 + off, null, { ...item.attrs, only: value }));
      } else {
        tr.setNodeMarkup(offset, null, { ...node.attrs, only: value });
      }
    }
    dispatch(tr);
    return true;
  };
}

// lineOnly is the condition of a top-level line: its own, or a list's (the
// first item's, which rebuild keeps the same as every other's).
export function lineOnly(node) {
  if (isListKind(kindOf(node))) return node.firstChild ? node.firstChild.attrs.only || "" : "";
  return (node.attrs && node.attrs.only) || "";
}

// isLineKindActive: every line the selection touches is this kind.
export function isLineKindActive(state, kind) {
  const { from, to } = state.selection;
  const r = linesIn(state.doc, from, to);
  const touched = r ? r.entries.filter((e) => e.touched && !e.atom) : [];
  return touched.length > 0 && touched.every((e) => e.kind === kind);
}

// isMarkActive: the caret would type in this mark, or the selection holds it.
export function isMarkActive(state, markName) {
  const type = state.schema.marks[markName];
  if (!type) return false;
  const { from, to, $from, empty } = state.selection;
  if (empty) return !!type.isInSet(state.storedMarks || $from.marks());
  return state.doc.rangeHasMark(from, to, type);
}

// leaveList turns the list item holding an empty caret into an ordinary line,
// splitting the list around it. It is Backspace at the start of an item and
// Enter in an empty one: both are how people say "no more list" in every
// editor they have used.
function leaveList(when) {
  return (state, dispatch) => {
    const { $cursor } = state.selection;
    if (!$cursor || $cursor.parent.type.name !== "list_item" || !when($cursor)) return false;
    if (!dispatch) return true;
    const r = linesIn(state.doc, $cursor.pos, $cursor.pos);
    for (const e of r.entries) if (e.touched) e.kind = "paragraph";
    dispatch(rebuild(state, r).scrollIntoView());
    return true;
  };
}

// At a line boundary ProseMirror can delete a picture in one keystroke.
// Leave an empty line to ProseMirror so it removes the line first.
export function selectPictureBackward(state, dispatch) {
  if (!state.selection.empty) return false;
  let $pos = state.selection.$from;
  if ($pos.parent.isTextblock && $pos.parent.content.size === 0) return false;
  while ($pos.depth) {
    if ($pos.parentOffset !== 0) return false;
    $pos = state.doc.resolve($pos.before());
  }
  const picture = $pos.nodeBefore;
  if (!picture?.type.spec.keepOnInsert) return false;
  if (dispatch) {
    const selection = NodeSelection.create(state.doc, $pos.pos - picture.nodeSize);
    dispatch(state.tr.setSelection(selection).scrollIntoView());
  }
  return true;
}

// backspaceOutOfList: Backspace with the caret at the very start of an item.
export const backspaceOutOfList = leaveList(($c) => $c.parentOffset === 0);

// exitEmptyListItem: Enter on an item with nothing in it.
export const exitEmptyListItem = leaveList(($c) => $c.parent.content.size === 0);

// exitHeadingAtEnd: Enter at the end of a heading starts an ordinary line
// rather than a second heading, since a heading is almost always one line.
export function exitHeadingAtEnd(state, dispatch) {
  const { $cursor } = state.selection;
  if (!$cursor || $cursor.depth !== 1) return false;
  const name = $cursor.parent.type.name;
  if ((name !== "heading" && name !== "subheading") || $cursor.parentOffset !== $cursor.parent.content.size) return false;
  if (!dispatch) return true;
  const at = $cursor.after(1);
  const tr = state.tr.insert(at, state.schema.nodes.paragraph.create());
  tr.setSelection(TextSelection.create(tr.doc, at + 1));
  dispatch(tr.scrollIntoView());
  return true;
}

// ---- lines --------------------------------------------------------------
//
// The commands above work on LINES, and a line is not always a top-level node:
// inside a list it is one item. linesIn flattens the top-level nodes the range
// touches into one entry per line, rebuild writes them back, and between the
// two a command changes nothing but kinds.

function linesIn(doc, from, to) {
  // A single-line editor has no lines to speak of.
  if (!doc.type.schema.nodes.paragraph) return null;
  const tops = [];
  doc.forEach((node, offset) => tops.push({ node, offset }));
  const hit = (inner0, inner1) => from <= inner1 && to >= inner0;
  let first = -1, last = -1;
  tops.forEach((t, i) => {
    if (hit(t.offset + 1, t.offset + t.node.nodeSize - 1)) { if (first < 0) first = i; last = i; }
  });
  if (first < 0) return null;
  const entries = [];
  for (const t of tops.slice(first, last + 1)) {
    const kind = kindOf(t.node);
    if (!kind) {
      entries.push({ atom: t.node, touched: false });
    } else if (isListKind(kind)) {
      t.node.forEach((item, off) => {
        const inner = t.offset + 1 + off + 1;
        entries.push({ kind, only: item.attrs.only || "", content: item.content, inner, touched: hit(inner, inner + item.content.size) });
      });
    } else {
      const inner = t.offset + 1;
      entries.push({ kind, only: t.node.attrs.only || "", content: t.node.content, inner, touched: hit(inner, inner + t.node.content.size) });
    }
  }
  const lastTop = tops[last];
  return { start: tops[first].offset, end: lastTop.offset + lastTop.node.nodeSize, entries };
}

// rebuild replaces the range linesIn read with its entries as they now are,
// grouping neighbouring list lines of one kind into one list, and puts the
// selection back on the same words. A line keeps its condition (`only`,
// rte-schema.js) whatever its kind becomes, and lines under different
// conditions never share a list, so a list is always one condition.
function rebuild(state, r) {
  const { schema } = state;
  const nodes = [];
  // Where each entry's words start in the rebuilt range, for the selection.
  let cursor = r.start;
  let open = null; // { kind, items }
  const places = [];
  const closeList = () => {
    if (!open) return;
    const list = schema.nodes[KIND_NODE[open.kind]].create(null, open.items);
    nodes.push(list);
    cursor += list.nodeSize;
    open = null;
  };
  for (const e of r.entries) {
    if (e.atom) {
      closeList();
      nodes.push(e.atom);
      cursor += e.atom.nodeSize;
      continue;
    }
    if (isListKind(e.kind)) {
      if (open && (open.kind !== e.kind || open.only !== e.only)) closeList();
      if (!open) open = { kind: e.kind, only: e.only, items: [], at: cursor };
      const itemStart = open.at + 1 + open.items.reduce((n, it) => n + it.nodeSize, 0);
      places.push({ e, inner: itemStart + 1 });
      open.items.push(schema.nodes.list_item.create({ only: e.only }, e.content));
      continue;
    }
    closeList();
    const line = schema.nodes[KIND_NODE[e.kind]].create({ only: e.only }, e.content);
    places.push({ e, inner: cursor + 1 });
    nodes.push(line);
    cursor += line.nodeSize;
  }
  closeList();

  const tr = state.tr.replaceWith(r.start, r.end, Fragment.from(nodes));
  const moved = (pos) => {
    for (const p of places) {
      if (pos >= p.e.inner && pos <= p.e.inner + p.e.content.size) return p.inner + (pos - p.e.inner);
    }
    return null;
  };
  const { anchor, head } = state.selection;
  const a = moved(anchor), h = moved(head);
  if (a !== null && h !== null) tr.setSelection(TextSelection.create(tr.doc, a, h));
  return tr;
}
