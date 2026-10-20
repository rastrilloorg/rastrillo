// An atom that goes in now and is finished later.
//
// Some atoms can only be completed by work that takes time, an upload most of
// all. Waiting to insert until the work is done would move the atom away from
// where the person put it, so the atom goes in at once carrying a PENDING id in
// one of its attrs, and when the work finishes the atom is found by that id,
// wherever edits have moved it since, and settled: given the attrs the work
// produced, or taken out again when the work failed.
//
// The history stays honest about it:
//
//   - Settling is not an edit anyone made, so it never becomes an undo step of
//     its own. Undo after an upload takes back the insert, not the upload.
//   - Every attr is changed with setNodeAttribute, one attr per step, so undoing
//     somebody's own edit to another attr of the same atom can never put a
//     stale value back over what the work produced.
//   - A redo, or a copy pasted back in, can bring a pending atom back after its
//     work has finished. The outcome of every id is remembered for as long as
//     the page lives, and an atom arriving with an id that is no longer being
//     worked on is given that outcome straight away: settled attrs, or removed.
//     An id nobody ever registered here is removed, since nothing will finish
//     it.
//
// An id is registered BEFORE the atom carrying it goes in. The sweep that
// finishes stale atoms runs on the very transaction that inserts, and an atom
// whose id is not yet known to be in progress would be swept straight back out.
//
// Nothing here knows what the work is or what the attrs mean.

import { Plugin, PluginKey } from "./prosemirror/prosemirror.js";

const key = new PluginKey("rtePending");

// pendingPlugin tracks the ids in progress for one editor, and finishes any
// pending atom that arrives after its work is over. attr is the name of the
// atom attr that carries the id; an empty value means the atom is not pending.
export function pendingPlugin({ attr = "pending" } = {}) {
  return new Plugin({
    key,
    state: {
      // One mutable record for the life of the editor: registration happens
      // outside any transaction (before the insert that needs it), so it
      // cannot be carried through apply.
      init: () => ({ attr, live: new Set(), outcomes: new Map() }),
      apply: (_tr, value) => value,
    },
    appendTransaction(trs, _old, state) {
      if (!trs.some((tr) => tr.docChanged)) return null;
      const st = key.getState(state);
      const stale = [];
      state.doc.descendants((node, pos) => {
        const id = node.attrs[st.attr];
        if (id && !st.live.has(id)) stale.push({ id, pos, node });
      });
      if (!stale.length) return null;
      const tr = state.tr;
      // Back to front, so a removal never moves a position still to be used.
      for (const { id, pos, node } of stale.reverse()) {
        applyOutcome(tr, pos, node, st.attr, st.outcomes.get(id));
      }
      tr.setMeta("addToHistory", false);
      return tr.docChanged ? tr : null;
    },
  });
}

let counter = 0;

// newPendingId is an id no other pending atom on this page has.
export function newPendingId() {
  counter++;
  return `p${counter}-${Math.random().toString(36).slice(2, 6)}`;
}

// settleTr is the transaction that gives every atom carrying id its outcome,
// or null when none does. Pure: it reads state and dispatches nothing.
//
//   {attrs}        each attr set on the atom, and its pending id cleared
//   {kept: true}   only the pending id cleared (the work failed, the atom stays)
//   {removed: true} the atom taken out
//
// The transaction is kept out of history.
export function settleTr(state, id, outcome) {
  const st = key.getState(state);
  const attr = st ? st.attr : "pending";
  const found = [];
  state.doc.descendants((node, pos) => {
    if (id && node.attrs[attr] === id) found.push({ pos, node });
  });
  if (!found.length) return null;
  const tr = state.tr;
  for (const { pos, node } of found.reverse()) applyOutcome(tr, pos, node, attr, outcome);
  tr.setMeta("addToHistory", false);
  return tr;
}

function applyOutcome(tr, pos, node, attr, outcome) {
  if (!outcome || outcome.removed) {
    tr.delete(pos, pos + node.nodeSize);
    return;
  }
  if (outcome.attrs) {
    for (const [name, value] of Object.entries(outcome.attrs)) {
      if (name !== attr && name in node.attrs) tr.setNodeAttribute(pos, name, value);
    }
  }
  tr.setNodeAttribute(pos, attr, "");
}

// registerPending marks id as in progress in view's editor, and hands back
// {settle(outcome)}. Settling records the outcome (so a later redo or copy of
// the atom gets it too), ends the id's progress, and applies the outcome to
// every atom still carrying it. It answers "settled", or "gone" when no atom
// carries the id any more (it was deleted, or undone) or the editor has been
// taken down.
export function registerPending(view, id) {
  const st = key.getState(view.state);
  if (!st) throw new Error("rte-pending: the editor has no pendingPlugin");
  st.live.add(id);
  return {
    settle(outcome) {
      st.outcomes.set(id, outcome);
      st.live.delete(id);
      if (view.isDestroyed) return "gone";
      const tr = settleTr(view.state, id, outcome);
      if (!tr) return "gone";
      view.dispatch(tr);
      return "settled";
    },
  };
}

// awaitAtom registers id, runs insert() (whatever puts the atom carrying id
// into the document, or marks an atom already there), then waits for work.
//
// work resolving to an object settles the atom with those attrs. Resolving to
// null, or rejecting, is a failure: onFail "remove" takes the atom out, "keep"
// leaves it as it was before it went pending. It resolves "settled",
// "failed" (the failure was applied) or "gone" (nothing carried the id by the
// time the work finished; its outcome is still remembered), and never
// rejects.
export async function awaitAtom(view, id, work, { insert = null, onFail = "remove" } = {}) {
  const handle = registerPending(view, id);
  if (insert) insert();
  let result = null;
  try {
    result = await work;
  } catch {
    result = null;
  }
  const ok = !!result && typeof result === "object";
  const outcome = ok ? { attrs: result } : onFail === "keep" ? { kept: true } : { removed: true };
  const applied = handle.settle(outcome);
  if (applied === "gone") return "gone";
  return ok ? "settled" : "failed";
}

// markPending puts id on the atom at pos, out of history: an atom already in
// the document whose work starts now (an image swapped for another).
export function markPending(view, pos, id) {
  const st = key.getState(view.state);
  const attr = st ? st.attr : "pending";
  const tr = view.state.tr.setNodeAttribute(pos, attr, id);
  tr.setMeta("addToHistory", false);
  view.dispatch(tr);
}

// pendingIn is how many atoms in state are still waiting on their work.
export function pendingIn(state) {
  const st = key.getState(state);
  if (!st) return 0;
  let n = 0;
  state.doc.descendants((node) => {
    if (node.attrs[st.attr] && st.live.has(node.attrs[st.attr])) n++;
  });
  return n;
}
