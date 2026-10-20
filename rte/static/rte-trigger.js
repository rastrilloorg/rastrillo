// A suggestion menu opened by typing a trigger character.
//
// Type the character, then a few letters, and a menu of the app's own buttons
// narrows to the ones that match; arrows move through it, Enter or a click
// chooses, Escape or a space closes it. The menu is the app's markup — rte
// owns no words and draws no items — so this file only shows, filters, moves
// and positions what is already on the page.
//
// It is a plugin rather than part of the editor because an open menu has to
// win Enter and Escape from everything else, and app plugins run before the
// editor's own keys (rte-editor.js). Escape is also kept from the page: a menu
// inside a modal must close the menu, not the modal.

import { Plugin, PluginKey, Selection } from "./prosemirror/prosemirror.js";

const key = new PluginKey("rte-trigger");

// OBJECT stands in for an atom in the text before the caret, so an atom ends a
// query the way a space does.
const OBJECT = "￼";

const defaultMatch = (button, query) =>
  (button.textContent || "").toLowerCase().includes(query.toLowerCase());

const defaultLineStartOnly = (button) => button.hasAttribute("data-line-start");

// defaultReveal shows the menu beside the caret and hides it again, with the
// hidden attribute and fixed positioning.
function defaultReveal(menu, open, at) {
  menu.hidden = !open;
  if (!open || !at) return;
  menu.style.position = "fixed";
  menu.style.left = `${Math.round(at.left)}px`;
  menu.style.top = `${Math.round(at.bottom + 4)}px`;
}

// Each view's open menu, so closeTrigger can reach it from outside the plugin.
const controllers = new WeakMap();

// triggerPlugin builds the plugin.
//
//   char            the trigger character
//   menu            the element holding [data-rte-item] buttons; hidden until
//                   open. It is marked data-rte-owned, so focus moving into it
//                   is not the editor losing focus.
//   match(b, q)     whether button b answers query q (default: its text
//                   contains q, ignoring case)
//   lineStartOnly(b) whether b is offered only when the trigger starts its
//                   line (default: b has data-line-start). The line start is
//                   the very start of the line: a trigger after spaces is
//                   mid-line.
//   choose(view, b, range)  the app's insertion. range is {from, to, run}:
//                   run(command) deletes the trigger and its query and runs
//                   the command in the SAME transaction, so choosing is one
//                   undo step and the typed query never flashes back.
//   reveal(menu, open, at)  shows and hides the menu, for an app whose menu
//                   already has a place of its own (a <details> that opens in
//                   place). Called once when the plugin starts (open false),
//                   after every change to what the menu offers (open true,
//                   at = the trigger's coordinates), and when an open menu
//                   closes (open false, items already reset). The default
//                   uses the hidden attribute and floats the menu at the
//                   caret.
//   pickWhenClosed  a click on an item while no trigger is open still
//                   chooses it, at the selection: for a menu the page can open
//                   by other means (its own button). range.run then runs the
//                   command against the state as it is.
//   roles           stamp role=listbox on the menu and role=option with
//                   aria-selected on its items. Off for a menu that holds
//                   more than options (headings, hints), which a listbox may
//                   not.
export function triggerPlugin({
  char = "{",
  menu,
  match = defaultMatch,
  lineStartOnly = defaultLineStartOnly,
  choose,
  reveal = defaultReveal,
  pickWhenClosed = false,
  roles = true,
}) {
  menu.setAttribute("data-rte-owned", "");
  if (roles && !menu.getAttribute("role")) menu.setAttribute("role", "listbox");
  const items = () => [...menu.querySelectorAll("[data-rte-item]")];
  items().forEach((b, i) => {
    if (!b.id) b.id = `${menu.id || "rte-menu"}-item-${i}`;
    if (roles && !b.getAttribute("role")) b.setAttribute("role", "option");
  });

  let view = null;
  let open = null; // { from, to, query, lineStart }
  let active = -1;

  const visible = () => items().filter((b) => !b.hidden);

  function highlight(index) {
    const shown = visible();
    active = shown.length ? (index + shown.length) % shown.length : -1;
    shown.forEach((b, i) => {
      const on = i === active;
      b.toggleAttribute("data-rte-active", on);
      if (roles) b.setAttribute("aria-selected", on ? "true" : "false");
    });
    // aria-activedescendant names an option of a listbox; without the roles
    // the items are plain buttons, and the textbox must not point at one.
    if (!roles) return;
    if (active >= 0) view.dom.setAttribute("aria-activedescendant", shown[active].id);
    else view.dom.removeAttribute("aria-activedescendant");
  }

  // close puts the menu away whole. Only an OPEN menu is put away: an app
  // whose menu can also be opened by its own button would otherwise have it
  // shut under the person every time the editor changed.
  function close(force = false) {
    const was = open;
    open = null;
    active = -1;
    if (!was && !force) return;
    for (const b of items()) {
      b.hidden = false;
      b.removeAttribute("data-rte-active");
    }
    if (view) view.dom.removeAttribute("aria-activedescendant");
    reveal(menu, false, null);
  }

  function show(found) {
    const same = open && open.from === found.from && open.query === found.query;
    open = found;
    for (const b of items()) {
      b.hidden = !match(b, found.query) || (lineStartOnly(b) && !found.lineStart);
    }
    if (!visible().length) {
      close();
      return;
    }
    reveal(menu, true, view.coordsAtPos(found.from));
    if (!same || active < 0 || active >= visible().length) highlight(0);
  }

  function pick(button) {
    if (!button) return;
    if (!open) {
      if (!pickWhenClosed) return;
      const { from, to } = view.state.selection;
      choose(view, button, { from, to, run: (command) => command(view.state, view.dispatch, view) });
      view.focus();
      return;
    }
    const { from, to } = open;
    const range = {
      from,
      to,
      run(command) {
        const state = view.state;
        const tr = state.tr.delete(from, to);
        const mid = state.apply(tr);
        return command(mid, (inner) => {
          for (const step of inner.steps) tr.step(step);
          tr.setSelection(Selection.fromJSON(tr.doc, inner.selection.toJSON()));
          if (inner.storedMarksSet) tr.setStoredMarks(inner.storedMarks);
          view.dispatch(tr.scrollIntoView());
        }, view);
      },
    };
    close();
    choose(view, button, range);
    view.focus();
  }

  // dismiss closes an open menu for good: it stays shut for as long as its
  // trigger character is there, whatever is typed after it.
  function dismiss() {
    if (!open) return false;
    const from = open.from;
    close();
    view.dispatch(view.state.tr.setMeta(key, { dismiss: from }));
    return true;
  }

  const onMouseDown = (e) => {
    // Keep focus and the selection in the editor while choosing.
    if (e.target.closest("[data-rte-item]")) e.preventDefault();
  };
  const onClick = (e) => {
    const b = e.target.closest("[data-rte-item]");
    if (b && menu.contains(b)) pick(b);
  };

  return new Plugin({
    key,
    state: {
      init: () => ({ dismissed: -1 }),
      apply(tr, value) {
        const meta = tr.getMeta(key);
        if (meta && meta.dismiss !== undefined) return { dismissed: meta.dismiss };
        // A dismissal lasts as long as its trigger character does.
        if (value.dismissed >= 0) {
          const mapped = tr.mapping.mapResult(value.dismissed);
          return { dismissed: mapped.deleted ? -1 : mapped.pos };
        }
        return value;
      },
    },
    view(v) {
      view = v;
      controllers.set(v, { dismiss });
      close(true);
      menu.addEventListener("mousedown", onMouseDown);
      menu.addEventListener("click", onClick);
      return {
        update(v2) {
          view = v2;
          const found = findTrigger(v2.state, char);
          if (!found || found.from === key.getState(v2.state).dismissed || !v2.hasFocus()) close();
          else show(found);
        },
        destroy() {
          close();
          controllers.delete(v);
          menu.removeEventListener("mousedown", onMouseDown);
          menu.removeEventListener("click", onClick);
        },
      };
    },
    props: {
      handleKeyDown(v, event) {
        if (!open) return false;
        switch (event.key) {
          case "ArrowDown":
            highlight(active + 1);
            return true;
          case "ArrowUp":
            highlight(active - 1);
            return true;
          case "Enter":
          case "Tab":
            pick(visible()[active]);
            return true;
          case "Escape":
            // Kept from the page as well as handled: a modal listening for
            // Escape must not close under an open menu.
            event.stopPropagation();
            dismiss();
            return true;
        }
        return false;
      },
      handleDOMEvents: {
        blur(v, event) {
          if (!(event.relatedTarget && menu.contains(event.relatedTarget))) close();
          return false;
        },
      },
    },
  });
}

// closeTrigger closes the trigger menu open in view, if there is one, the way
// Escape does: it stays shut while its trigger character is there. It is for
// an app whose menu can be shut by something else (a click past a <details>),
// so the editor stops treating Enter as a choice from a menu nobody can see.
// Reports whether there was a menu to close.
export function closeTrigger(view) {
  const c = controllers.get(view);
  return c ? c.dismiss() : false;
}

// findTrigger reads the text before an empty selection for the trigger
// character followed by a query with no space, brace or atom in it.
function findTrigger(state, char) {
  const { $from, empty } = state.selection;
  if (!empty || !$from.parent.isTextblock) return null;
  const before = $from.parent.textBetween(0, $from.parentOffset, null, OBJECT);
  const at = before.lastIndexOf(char);
  if (at < 0) return null;
  const query = before.slice(at + char.length);
  if (/[\s{}￼]/.test(query)) return null;
  // An index into that string is a position inside the block: a character of
  // text and an atom's one-unit placeholder each count one of both.
  return {
    from: $from.start() + at,
    to: $from.pos,
    query,
    lineStart: at === 0,
  };
}
