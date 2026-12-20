// field.html's logic, kept out of the page so the page has no inline script.
//
// rte-field.js is imported first, so its DOMContentLoaded listener (the one
// that mounts) is registered before this module's and runs first: by the time
// data-ready is set, every field has been mounted or put back.

import { quietStyles, registerAtom } from "../static/rte-field.js";

// No editor yet: rte-field.js has run, and must still be waiting for
// DOMContentLoaded, so a module the page lists after it (an app's atoms) is
// heard before anything mounts.
window.__mountedEarly = document.querySelectorAll(".rte-editor").length;
window.__mod = /Mac|iP(hone|[oa]d)/.test(navigator.platform) ? "meta" : "ctrl";
window.__quietStyles = quietStyles;
window.__registerAtom = registerAtom;

// What mountAll said about the fields it put back.
window.__errors = [];
const logged = console.error;
console.error = (...args) => {
  window.__errors.push(args.map(String).join(" "));
  logged(...args);
};
// What it said about the fields left waiting for an atom.
window.__warnings = [];
const warned = console.warn;
console.warn = (...args) => {
  window.__warnings.push(args.map(String).join(" "));
  warned(...args);
};

document.addEventListener("DOMContentLoaded", () => {
  document.body.dataset.ready = "1";
});
