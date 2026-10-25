// The test atoms: what an app's atom module looks like, and the JS half of
// the atoms the Go tests declare (atom_test.go's testAtoms, ui's
// rte_atom_browser_test.go). Nothing here is in rte/static: adding an atom
// changes no file of the editor's.
//
//   tag    an inline atom, data-id kept, drawn as a chip
//   card   a block atom, data-id and data-size kept, drawn as stored
//
// A button carrying data-test-insert-tag="FIELD" inserts tag 7, "seven",
// into that field's editor at its selection, the way an app's own menu
// would.
//
// It imports rte-field.js by its plain name while a page links the hashed
// one: the case rte-field.js keeps its registry on the global object for.

import { registerAtom } from "../static/rte-field.js";
import { insertAtom } from "../static/rte-commands.js";

registerAtom("tag", {
  spec: {
    attrs: { id: {} },
    // The chip is app code: it draws the stored values, which are
    // untrusted, as an attribute and as text, never as markup. parseDOM is
    // left to the default, which reads the stored tag this draws.
    toDOM: (node) => ["span", { "data-rst-atom": "tag", "data-id": node.attrs.id, class: "test-atom-tag" }, node.attrs.text],
  },
});

registerAtom("card", { block: true, spec: { attrs: { size: {}, id: {} } } });

if (typeof document !== "undefined") {
  document.addEventListener("click", (event) => {
    const button = event.target instanceof Element ? event.target.closest("[data-test-insert-tag]") : null;
    if (!button) return;
    const editor = document.getElementById(`${button.dataset.testInsertTag}-editor`);
    const view = editor && editor.rteEditor && editor.rteEditor.view;
    if (!view) return;
    insertAtom("tag", { id: "7", text: "seven" })(view.state, view.dispatch);
    view.focus();
  });
}
