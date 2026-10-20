// What a copy out of the editor carries as HTML, and how that HTML is read
// back when it is pasted into an editor again.
//
// ProseMirror's own clipboard HTML is one <p> per line and an empty <p> for a
// blank line. That is exact for ProseMirror, and wrong everywhere else: Google
// Docs, Word and Gmail give every <p> paragraph spacing and drop an empty one,
// so a message pasted there loses its blank lines and every line break becomes
// a paragraph break. And an atom is written by its schema toDOM, which says
// whatever the app put there for its own parser rather than what the chip
// shows.
//
// So a copy is written the way those apps read a document: the lines between
// two blank lines are ONE paragraph, joined by <br>; the blank line between two
// paragraphs is the boundary itself; any other blank line is <p><br></p>,
// which survives a paste; a block atom is a <div> of its own; and an atom says
// atomText(node). Each place that differs from ProseMirror's shape carries a
// data-rte-* marker, and
// unfoldClipboard puts ProseMirror's shape back before its parser reads a
// paste, so a copy pasted back into an editor is exactly what was copied —
// atoms included, because their parseDOM rules read attributes, never words.

import { DOMSerializer } from "./prosemirror/prosemirror.js";

const LINES = "data-rte-lines"; // a paragraph holding several lines, split at <br>
const AFTER_BLANK = "data-rte-after-blank"; // one blank line stood before this
const BLANK = "data-rte-blank"; // a blank line written as <p><br></p>
const BLOCK = "data-rte-block"; // a block atom in a <div> of its own

// clipboardSerializer is a DOMSerializer for the clipboardSerializer prop.
// atomText(node) is what an atom says, or null to keep what its toDOM writes.
export function clipboardSerializer(schema, atomText = null) {
  const base = DOMSerializer.fromSchema(schema);
  const serializer = new DOMSerializer(base.nodes, base.marks);
  const inner = serializer.serializeNodeInner.bind(serializer);

  // Every node, at any depth, comes through here: an atom's words are
  // replaced by its label, its attributes kept.
  serializer.serializeNodeInner = (node, options) => {
    const dom = inner(node, options);
    if (node.isAtom && !node.isText && atomText) {
      const said = atomText(node);
      if (said !== null && said !== undefined && dom.nodeType === 1) {
        while (dom.firstChild) dom.removeChild(dom.firstChild);
        dom.appendChild(docOf(options).createTextNode(String(said)));
      }
    }
    return dom;
  };

  // Only the top of a copy is grouped: a fragment rendered INTO something (a
  // line's words, a list's items) is ProseMirror's own.
  const fragment = serializer.serializeFragment.bind(serializer);
  serializer.serializeFragment = (content, options = {}, target) => {
    if (target) return fragment(content, options, target);
    const doc = docOf(options);
    const out = doc.createDocumentFragment();
    const nodes = [];
    content.forEach((n) => nodes.push(n));
    const isParagraph = (n) => n && n.type === schema.nodes.paragraph;
    const hasWords = (n) => isParagraph(n) && n.content.size > 0;

    let group = null; // the paragraph lines are being joined into
    let afterBlank = false;
    nodes.forEach((node, i) => {
      if (hasWords(node)) {
        if (group) {
          group.appendChild(doc.createElement("br"));
        } else {
          group = doc.createElement("p");
          group.setAttribute(LINES, "");
          if (afterBlank) group.setAttribute(AFTER_BLANK, "");
          out.appendChild(group);
        }
        fragment(node.content, options, group);
        afterBlank = false;
        return;
      }
      const closed = group;
      group = null;
      afterBlank = false;
      if (isParagraph(node)) {
        // A blank line between two paragraphs is the break between them.
        // Anywhere else it is a line of its own that a paste can see.
        if (closed && hasWords(nodes[i + 1])) {
          afterBlank = true;
        } else {
          const blank = doc.createElement("p");
          blank.setAttribute(BLANK, "");
          blank.appendChild(doc.createElement("br"));
          out.appendChild(blank);
        }
        return;
      }
      let dom = serializer.serializeNode(node, options);
      // A block atom owns a line, but its toDOM may be an inline element (a
      // chip is a <span>), and a foreign app runs inline elements into their
      // neighbours. A <div> of its own makes it a line anywhere, and holds
      // whatever the toDOM is, where a <p> could not hold a <div>.
      if (node.isBlock && node.isAtom) {
        const wrap = doc.createElement("div");
        wrap.setAttribute(BLOCK, "");
        wrap.appendChild(dom);
        dom = wrap;
      }
      out.appendChild(dom);
    });
    return out;
  };
  return serializer;
}

// unfoldClipboard turns a copy written by clipboardSerializer back into
// ProseMirror's own shape, in place: one <p> per line, an empty <p> per blank
// line. Markup without the markers is left exactly as it is.
export function unfoldClipboard(dom) {
  for (const el of [...dom.childNodes]) {
    if (el.nodeType !== 1) continue;
    const doc = el.ownerDocument;
    if (el.getAttribute(AFTER_BLANK) !== null) {
      el.removeAttribute(AFTER_BLANK);
      dom.insertBefore(doc.createElement("p"), el);
    }
    if (el.getAttribute(BLOCK) !== null) {
      // The wrapper goes and the atom stays where it stood.
      while (el.firstChild) dom.insertBefore(el.firstChild, el);
      dom.removeChild(el);
      continue;
    }
    if (el.getAttribute(BLANK) !== null) {
      el.removeAttribute(BLANK);
      while (el.firstChild) el.removeChild(el.firstChild);
      continue;
    }
    if (el.getAttribute(LINES) === null) continue;
    el.removeAttribute(LINES);
    // The group itself stays as its first line. ProseMirror has read
    // data-pm-slice off the copy before this runs; what an OPEN slice (a copy
    // starting or ending inside a line) needs from here is that the first and
    // last elements are still the first and last lines, which it joins to the
    // words either side of the caret.
    let line = el;
    for (const child of [...el.childNodes]) {
      if (child.nodeType === 1 && child.nodeName === "BR") {
        el.removeChild(child);
        const next = doc.createElement("p");
        dom.insertBefore(next, line.nextSibling);
        line = next;
      } else if (line !== el) {
        line.appendChild(child);
      }
    }
  }
}

function docOf(options) {
  return options.document || window.document;
}
