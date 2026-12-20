// What an element SAYS about the marks and headings a paste can carry: weight,
// slant and heading level, read off the element's own tag and inline style.
//
// Everything here is PURE — it reads only the element it is handed, never the
// document or a computed style — so a node from DOMParser, a live element and a
// plain object in a Node test all answer the same way.

// boldness is what an element says about weight: true, false, or null for an
// element with no opinion. The ORDER of the two questions is the whole of it.
//
// An inline font-weight WINS over the tag, because Google Docs opens every
// copied document with `<b style="font-weight:normal">` — a bold tag that means
// the opposite. Asking the tag first (which this did until 2026-08-12) made an
// entire pasted document bold, verified in a browser before it was fixed. Read
// the other way round it is simply what the markup says: the author's own
// declaration beats the default the tag carries.
//
// The threshold is 600 rather than 700 because Docs and Word both emit 700 for
// bold and 400 for normal, and a semibold at 600 is bold to a reader.
//
// The three-valued answer matters to the paste mapper: "says nothing" has to
// leave an inherited bold alone, while an explicit normal has to turn it off.
export function boldness(el) {
  const weight = fontWeight(el);
  if (weight !== "") {
    if (weight === "bold" || weight === "bolder") return true;
    if (weight === "normal" || weight === "lighter") return false;
    const n = parseInt(weight, 10);
    return Number.isNaN(n) ? null : n >= 600;
  }
  if (el.nodeName === "B" || el.nodeName === "STRONG") return true;
  return null;
}

// isBold is boldness with "says nothing" read as no.
export const isBold = (el) => boldness(el) === true;

// italicness is boldness for the other inline mark, and it is the same
// three-valued answer for the same reason: a paste has to leave an inherited
// italic alone where an element says nothing, and turn it off where one says
// normal. Google Docs writes font-style on a span exactly as it writes
// font-weight, so the inline declaration wins over the tag here too.
export function italicness(el) {
  const style = fontStyle(el);
  if (style !== "") {
    // "oblique" is a slanted face rather than a true italic one, and to a
    // reader it is the same claim.
    return style === "italic" || style.startsWith("oblique");
  }
  if (el.nodeName === "I" || el.nodeName === "EM") return true;
  return null;
}

// isItalic is italicness with "says nothing" read as no.
export const isItalic = (el) => italicness(el) === true;

// fontStyle reads the element's OWN inline font-style, "" when it declares
// none — fontWeight's twin, and separate for the same reason: Word writes
// mso-ansi-font-style beside a real one, and a substring match would read it.
function fontStyle(el) {
  if (el.style && el.style.fontStyle) return String(el.style.fontStyle).trim().toLowerCase();
  const attr = el.getAttribute && el.getAttribute("style");
  if (!attr) return "";
  const m = /(?:^|;)\s*font-style\s*:\s*([^;]+)/i.exec(attr);
  return m ? m[1].trim().toLowerCase() : "";
}

// fontWeight reads the element's OWN inline weight, "" when it declares none.
// It falls back to the style attribute so that a node from DOMParser — and a
// plain object in a Node test — answers the same way a live element does.
//
// Only `font-weight` counts. Word writes `mso-bidi-font-weight:normal` beside
// a real bold, and a substring match on it would read that as normal.
function fontWeight(el) {
  if (el.style && el.style.fontWeight) return String(el.style.fontWeight).trim().toLowerCase();
  const attr = el.getAttribute && el.getAttribute("style");
  if (!attr) return "";
  const m = /(?:^|;)\s*font-weight\s*:\s*([^;]+)/i.exec(attr);
  return m ? m[1].trim().toLowerCase() : "";
}

// The two heading levels the editor holds. The strings are the line kinds a
// paste reports, so an app's codec can use them as its own words for the two.
export const HEADING = "heading";
export const SUBHEADING = "subheading";

// headingLevel is an element's heading level, 1-6, or 0 for anything that is
// not a heading.
//
// Both Word and Google Docs write real <hN> tags for their own heading styles,
// with N matching the level the writer chose — verified against the clipboard
// payloads in testdata/paste/fixtures.json. So the level is readable, and the
// only question is what to do with six of them when the editor has two.
export function headingLevel(name) {
  const m = /^H([1-6])$/.exec(String(name || "").toUpperCase());
  return m ? Number(m[1]) : 0;
}

// headingKindAt is the ABSOLUTE collapse: level 1 or 2 is a heading, anything
// deeper is a subheading. It is what reads our OWN editor back, where the only
// headings that exist are the <h2>/<h3> the painter wrote — so it is exact
// there, and a total function on the stray <h4> a browser or a drag could
// otherwise leave behind.
//
// A PASTE does not use it: a pasted document is measured against itself
// instead, because the heading somebody uses for their sections is <h1> in one
// document and <h2> in another. See headingKinds in rte-paste.js.
export function headingKindAt(level) {
  return level <= 2 ? HEADING : SUBHEADING;
}

// DROPPED are the elements whose whole subtree is never words, in any
// namespace (SVG has its own script and style): html.go's `dropped`, which
// has why each is here and why object is not. The HTML codec's reader skips
// them; removeDropped and wordsOf hold every other reader of markup to the
// same list.
export const DROPPED = new Set(["script", "style", "template", "iframe", "noscript", "head"]);

const ELEMENT_NODE = 1;
const TEXT_NODE = 3;

// removeDropped takes every DROPPED element out of a parsed tree, in place,
// before ProseMirror's schema parser reads it. That parser is the way in for
// a clipboard or a drag in ProseMirror's own shape (data-pm-slice), which
// skips the paste mapper, and it ignores only script, style and a few more:
// an iframe's raw text came through as words, and so did whatever an atom's
// parse rule read off its element's textContent. Words that reach the
// document are stored, because the server keeps text, so the only safe place
// to drop them is before the parse.
export function removeDropped(root) {
  for (let c = root.firstChild; c;) {
    const next = c.nextSibling;
    if (c.nodeType === ELEMENT_NODE) {
      if (DROPPED.has(c.localName)) root.removeChild(c);
      else removeDropped(c);
    }
    c = next;
  }
}

// wordsOf is an element's text at any depth, less DROPPED subtrees: an atom's
// words as the codecs read them (Go's atomWords). textContent would take a
// script's source along.
export function wordsOf(el) {
  let out = "";
  const walk = (node) => {
    for (let c = node.firstChild; c; c = c.nextSibling) {
      if (c.nodeType === TEXT_NODE) out += c.data;
      else if (c.nodeType === ELEMENT_NODE && !DROPPED.has(c.localName)) walk(c);
    }
  };
  walk(el);
  return out;
}


// withoutDropped is pasted HTML with every DROPPED subtree taken out, as
// markup again. It is for ProseMirror's transformPastedHTML, which runs
// before ProseMirror parses the clipboard into a document of its own: there
// a <style> is a live style sheet, which ProseMirror then copies onto the
// elements as inline style, and under a CSP without 'unsafe-inline' every
// rule of it is a violation in the console (removeDropped, later, is too
// late for that). The markup is read into a <template>, whose content is
// never connected, so nothing in it is applied or run while it is read.
// Give it HTML whose style attributes are already renamed (rte-field's
// quietStyles): reading those is a violation of its own.
export function withoutDropped(html) {
  const s = String(html ?? "");
  if (!s.includes("<")) return s;
  const holder = document.createElement("template");
  holder.innerHTML = s;
  removeDropped(holder.content);
  // Strip resource addresses while the markup is still inert. A paste
  // with data-pm-slice also passes through ProseMirror's HTML parser.
  for (const el of holder.content.querySelectorAll("*")) {
    for (const name of ["src", "srcset", "poster", "background", "data", "xlink:href"]) {
      el.removeAttribute(name);
    }
    if (el.localName !== "a") el.removeAttribute("href");
  }
  return holder.innerHTML;
}
