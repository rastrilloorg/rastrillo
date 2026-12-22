// What a pasted document is allowed to become.
//
// A message holds a small set of marks and nothing else — bold, italic, links,
// bullets, numbers, and two levels of heading. Everything a
// person pastes is richer than that, so something has to decide what each shape
// turns into. Until 2026-08-12 nothing
// did: there was no paste handler at all, the browser dropped whatever markup
// it liked into the contenteditable, and the editor's own reader
// flattened it on the NEXT keystroke. Two things were
// wrong with that, and the second is the one that lost people's work:
//
//   - the mapping was whatever a browser happened to insert. A Google Docs
//     list came through as a bullet on one line and its words unbulleted on
//     the next, because Docs wraps each <li>'s content in a <p> and a <p>
//     meant "break the line". A Word list came through as literal · glyphs. A
//     table's cells ran together into one unreadable string with no separator
//     and no break from the paragraph above it. Every one of those was
//     verified in a browser before this file existed.
//   - the SCREEN kept the formatting and the stored body did not. read() ran
//     on input and wrote the flattened form back to the textarea, but nothing
//     repainted the editor — so a pasted heading still looked like a heading
//     while the message that would send had no heading in it. The organizer
//     found out at preview, or after a reload.
//
// So this module maps a pasted fragment onto those marks BEFORE anything is
// inserted, and the editor paints the result through the same painter it
// uses for everything else. What you see after a paste is what will send,
// because both are drawn from the same runs.
//
// It is deliberately NOT a sanitiser, and there is nothing here to trust: what
// comes out is DATA — a flat list of runs — never markup, and no HTML from
// this file ever reaches storage. The app's server should re-normalise every
// write regardless, so this makes the screen honest; it is
// not a fence, and must never become the only one.
//
// Which link addresses may be kept is the APP's rule, not this file's: every
// call takes `opts.link(href)`, which returns the address to store or "" to
// drop the link and keep its words. With no `link` every link is dropped.
//
// Everything below uses only nodeType / nodeName / childNodes / nodeValue /
// getAttribute, so the same code runs over a real DOM in a browser and over a
// plain-object tree under plain Node (nodetest).

import { HEADING, SUBHEADING, boldness, headingLevel, italicness } from "./rte-dom.js";

const ELEMENT = 1;
const TEXT = 3;

// Elements whose contents are not words on the page. A pasted clipboard
// carries a whole document — Word's <style> block alone runs to thousands of
// characters of CSS — and walking into one would put stylesheet source in the
// organizer's email.
const SKIP = new Set([
  "SCRIPT", "STYLE", "HEAD", "META", "LINK", "TITLE", "NOSCRIPT",
  "COLGROUP", "COL", "TEMPLATE", "IFRAME", "OBJECT", "SVG", "CANVAS",
]);

// Elements a browser draws on their own line. Anything not listed is walked
// through inline, which is also the right answer for the wrappers Docs and
// Word bury everything in.
const BLOCK = new Set([
  "P", "DIV", "BLOCKQUOTE", "PRE", "ADDRESS", "SECTION", "ARTICLE", "MAIN",
  "HEADER", "FOOTER", "ASIDE", "NAV", "FIGURE", "FIGCAPTION", "DL", "DT", "DD",
  "FORM", "FIELDSET", "HR", "CAPTION", "OUTPUT",
]);

// What separates a table's cells once the table is gone. A row becomes one
// line, so the cells need something between them that reads as a boundary in a
// plain-text email rather than as punctuation the organizer typed.
const CELL = " — ";

// The placeholder a Word list paragraph carries until its own bullet glyph has
// been read. Word does not use <ul>: it writes an ordinary <p> with an
// mso-list style and puts a literal "·" or "1." in the text, so which KIND
// of list it is can only be known from characters that have not been collapsed
// away yet. Resolved in resolveWordItem().
const WORD_ITEM = "word-item";

// The placeholder a heading line carries until the whole paste has been read.
// Which of the two levels an <h3> becomes depends on what else came with it —
// see headingKinds() — so the level is stashed on the line and resolved at the
// end, exactly the way a Word list item's kind is.
const HEAD = "head";

// Characters that are never something a person wrote, and only those, since
// whatever is removed here is removed from their words:
//
//   - the C0 and C1 controls (tab, newline and return are layout, and stay);
//   - U+FEFF, a byte-order mark at the front of a copied file, or the
//     zero-width filler TinyMCE, Slate and Quill park a caret on. Unicode
//     retired it as a no-break space in favour of U+2060, so text does not
//     use it;
//   - U+E000, a private-use character, which means nothing outside the
//     program that assigned it; the copy this file was taken from removed
//     it as the one an editor parks its caret on while it repaints.
//
// The other zero-width and format characters are kept, because they are
// parts of words. U+200C and U+200D join and separate letters in Persian,
// Arabic and the Indic scripts and hold emoji sequences together (\uD83D\uDC69\u200D\uD83D\uDCBB is
// three characters); this list once took them, and turned \u0645\u06CC\u200C\u0631\u0648\u0645 into
// \u0645\u06CC\u0631\u0648\u0645 and \uD83D\uDC69\u200D\uD83D\uDCBB into \uD83D\uDC69\uD83D\uDCBB. U+200B marks word breaks in Thai, Khmer and Lao,
// U+2060 keeps two words on one line, and the direction marks order
// mixed-direction text. A body made of nothing but these still stores as
// empty: that is the server's emptiness rule, not this file's.
const JUNK = /[\u0000-\u0008\u000B-\u000C\u000E-\u001F\u007F-\u009F\uFEFF\uE000]/g;

// Whitespace, including the hard space Word pads its list glyphs with.
const SPACES = /[\s\u00A0]+/g;
const LEADING = /^[\s\u00A0]+/;
const TRAILING = /[\s\u00A0]+$/;

// A Word list glyph and whatever padding follows it. Group 1 is set only for
// the numbered forms, which is how the KIND is decided.
const GLYPH = /^[\s\u00A0]*(?:([0-9]+|[a-z]|[ivxlcdm]+)[.)]|[\u00B7\u2022\u25AA\u25E6\u00A7*+\u2013\u2014-]|o(?=[\s\u00A0]))[\s\u00A0]*/i;

// pasteParts maps a pasted fragment onto the marks a message can hold.
//
// Returns the runs to insert — the same flat shape the editor's own reader
// produces, so the caller can splice them straight into the editor's own parts
// — and a count of what could not come with them, which the caller says out
// loud. Nothing a person would notice is dropped silently.
//
// opts: `single` flattens to one unmarked line; `link` is the app's link rule
// (see the top of this file).
export function pasteParts(root, opts) {
  const single = !!(opts && opts.single);
  const link = opts && opts.link;
  const dropped = { remote: 0, tables: 0 };

  // Lines, built as we go. A break is OWED rather than taken, so the several
  // shapes a browser gives one line ending — a <br>, a wrapping <div>, the end
  // of a list — collapse into one instead of stacking blank lines up.
  //
  // A BLANK line is a different thing from a line ending, and is kept apart
  // from it (spec §4, 2026-09-13). A blank line is where an email splits into
  // paragraphs, so collapsing every one away turned a pasted document into one
  // run of stacked lines. gap() records one as a line of its own; finish()
  // collapses runs of them and drops any at either end.
  const lines = [];
  let line = null;
  let owed = false;
  // said counts the things written that are not whitespace, so a block can
  // tell afterwards whether it held anything at all.
  let said = 0;
  const open = () => {
    if (line && owed) { lines.push(line); line = null; }
    owed = false;
    if (!line) line = { kind: "", runs: [] };
    return line;
  };
  const brk = () => { if (line) owed = true; };
  const gap = () => {
    if (line) lines.push(line);
    line = null;
    owed = false;
    lines.push({ blank: true, kind: "", runs: [] });
  };
  // lineOpen: a line has started, holds more than whitespace, and has not
  // already been ended. A <br> there ends it; a <br> anywhere else is a blank
  // line.
  const lineOpen = () => !!line && !owed && line.runs.some((r) => r.text === undefined || !isBlank(r.text));
  const item = (kind) => { brk(); open().kind = kind; };
  const head = (level) => { brk(); const l = open(); l.kind = HEAD; l.level = level; };
  const push = (text, marks) => {
    if (!text) return;
    if (!isBlank(text)) said++;
    open().runs.push({ text, bold: !!marks.bold, italic: !!marks.italic, link: marks.link || "" });
  };

  // walk carries the marks down and the line state along.
  //
  // `flat` says what the walk is INSIDE, and there are two answers because
  // they differ on one thing. "item" and "cell" both mean a block element must
  // not break the line — Google Docs writes <li><p>words</p></li>, and a <p>
  // that broke there is exactly what put a bullet on one line and its words,
  // unbulleted, on the next. Only "cell" also flattens a nested LIST, because
  // a row is one line and a marker in the middle of it would mark nothing; a
  // list nested inside an ITEM becomes more items, which is the whole of what
  // one level of list can offer it.
  const walk = (node, marks, flat, pre) => {
    for (const child of node.childNodes || []) {
      if (child.nodeType === TEXT) {
        const raw = String(child.nodeValue || "").replace(JUNK, "");
        if (!raw) continue;
        if (pre) {
          raw.split("\n").forEach((seg, i) => {
            if (i) { if (flat) push(" ", marks); else brk(); }
            push(seg, marks);
          });
        } else {
          push(collapse(raw), marks);
        }
        continue;
      }
      // Comments and the rest — including Word's <![if !supportLists]>, which
      // an HTML parser reads as a bogus comment.
      if (child.nodeType !== ELEMENT) continue;
      const name = String(child.nodeName || "").toUpperCase();
      if (SKIP.has(name)) continue;
      if (name === "IMG") { picture(child, flat); continue; }
      if (name === "BR") {
        // WebKit marks where a copied selection starts or stops with a <br>
        // of this class. It is a copy boundary, never a line, and it is told
        // apart by its class rather than by where it sits.
        if (interchange(child)) continue;
        if (flat) push(" ", marks);
        else if (lineOpen()) brk();
        else gap(); // Google Docs' bare <br> between its <p>s, Notes' <div><br></div>
        continue;
      }
      if (name === "TABLE") {
        dropped.tables++;
        if (!flat) brk();
        table(child, marks, flat);
        if (!flat) brk();
        continue;
      }
      if (name === "UL" || name === "OL") { list(child, marks, name === "OL" ? "number" : "bullet", flat); continue; }
      if (name === "LI") { entry(child, marks, "bullet", flat); continue; } // an <li> loose in a fragment
      if (wordItem(child)) { entry(child, marks, WORD_ITEM, flat); continue; }
      const level = headingLevel(name);
      if (level) {
        // A message has two heading levels now (Vicky, 2026-08-12), so a
        // pasted heading arrives as one instead of being approximated. Until
        // then this line demoted every H1-H6 to a bold line of its own, and
        // that had to survive a Docs heading being <h2><span
        // font-weight:400> — a heading Docs draws larger and coloured rather
        // than bold. None of that machinery is needed any more: the heading
        // carries its own weight, so the span saying "not bold" is simply
        // true and is read as written.
        //
        // Inside a table cell there is nowhere for a heading to be, exactly as
        // there is nowhere for a bullet — so it joins the cell's words.
        if (flat === "cell") { push(" ", marks); walk(child, marks, "cell", false); continue; }
        head(level);
        // "item", not "": a heading is one line, so a <p> or a <br> the
        // document buried inside it must not break it in two.
        walk(child, marks, "item", false);
        brk();
        continue;
      }
      if (name === "A") {
        const href = pasteLink(child.getAttribute && child.getAttribute("href"), link);
        walk(child, href ? { ...marks, link: href } : marks, flat, pre);
        continue;
      }
      // An element with an opinion about weight sets it for its whole subtree
      // — including the explicit NORMAL that is the whole point of Google
      // Docs' opening <b style="font-weight:normal"> wrapper. No opinion
      // leaves whatever is inherited alone.
      // Weight and slant are asked separately and BOTH carried down, because an
      // element commonly declares one and inherits the other — a <b> inside a
      // Docs span that set font-style, say. Reading them as one answer would
      // drop whichever the element did not mention.
      const weight = boldness(child);
      const slant = italicness(child);
      if (weight !== null || slant !== null) {
        const next = { ...marks };
        if (weight !== null) next.bold = weight;
        if (slant !== null) next.italic = slant;
        walk(child, next, flat, pre);
        continue;
      }
      if (BLOCK.has(name)) {
        if (flat) { walk(child, marks, flat, pre || name === "PRE"); continue; }
        brk();
        const before = said;
        walk(child, marks, flat, pre || name === "PRE");
        // An empty paragraph is a blank line the author left: Word writes one
        // as <p><o:p>&nbsp;</o:p></p>. Only <p> and <div>, because an empty
        // <hr> or <figure> was never somebody pressing return.
        if (said === before && (name === "P" || name === "DIV")) gap();
        else brk();
        continue;
      }
      walk(child, marks, flat, pre);
    }
  };

  // A picture can come in only when the paste actually CARRIES it.
  //
  // Since pictures in a message shipped, a picture is a
  // block holding a rendition token — an image THIS account uploaded — so
  // bringing one in means having its bytes to upload. A `data:` URI is bytes,
  // and the caller uploads it. Every other src is an address on somebody
  // else's server: a googleusercontent URL out of a Doc, a file:/// path out
  // of Word, a cid: out of a mail. Nothing here fetches one — deliberately,
  // and it is the same rule that makes a message only able to show pictures
  // from its own account's library — so those are counted and said out loud.
  //
  // The caller also has the clipboard's FILES, which is how a copied image
  // really arrives; when it has those it ignores what is counted here, because
  // they are the same picture seen twice.
  const picture = (node, flat) => {
    const src = String((node.getAttribute && node.getAttribute("src")) || "").trim();
    // Counted as something said even when it cannot come, so the paragraph
    // that held it is not then mistaken for a blank line.
    said++;
    if (!/^data:image\//i.test(src)) { dropped.remote++; return; }
    // A block is a full-width piece of the email, so it takes a line of its
    // own — the same shape insert() gives one placed from the menu.
    if (!flat) brk();
    open().runs.push({ picture: { data: src, alt: String((node.getAttribute && node.getAttribute("alt")) || "").trim() } });
    if (!flat) brk();
  };

  // A list, flattened: there is one level of list in a message, so a nested
  // one becomes more items at the same level rather than being thrown away.
  const list = (node, marks, kind, flat) => {
    for (const child of node.childNodes || []) {
      if (child.nodeType !== ELEMENT) continue;
      const name = String(child.nodeName || "").toUpperCase();
      if (name === "LI") { entry(child, marks, kind, flat); continue; }
      if (name === "UL" || name === "OL") { list(child, marks, name === "OL" ? "number" : "bullet", flat); continue; }
    }
  };

  // One item. Inside a table cell there is nowhere to put a marker, so it
  // joins the cell's words rather than silently starting a line the reader
  // cannot see.
  const entry = (node, marks, kind, flat) => {
    if (flat === "cell") { push(" ", marks); walk(node, marks, "cell", false); return; }
    item(kind);
    walk(node, marks, "item", false);
    brk();
  };

  // A table becomes one line per row, cells separated by CELL.
  //
  // Tables are not a format a message can hold — they come apart across email
  // clients and are unreadable on a phone — but a pasted one still has to
  // arrive as something a person can read, which is the whole of this.
  const table = (node, marks, flat) => {
    for (const child of node.childNodes || []) {
      if (child.nodeType !== ELEMENT) continue;
      const name = String(child.nodeName || "").toUpperCase();
      if (name === "TR") { row(child, marks, flat); continue; }
      if (name === "THEAD" || name === "TBODY" || name === "TFOOT" || name === "TABLE") { table(child, marks, flat); continue; }
      if (name === "CAPTION") {
        if (!flat) brk();
        walk(child, marks, flat, false);
        if (!flat) brk();
        continue;
      }
    }
  };

  const row = (node, marks, flat) => {
    if (!flat) brk();
    let written = false;
    for (const child of node.childNodes || []) {
      if (child.nodeType !== ELEMENT) continue;
      const name = String(child.nodeName || "").toUpperCase();
      if (name !== "TD" && name !== "TH") continue;
      // The separator can only be written once the cell is known to have said
      // something, so it goes in AFTER the fact, at the position the cell
      // started. An empty cell then costs nothing rather than an orphan dash.
      const at = open().runs.length;
      walk(child, name === "TH" ? { ...marks, bold: true } : marks, "cell", false);
      const spoke = open().runs.length > at;
      if (spoke && written) open().runs.splice(at, 0, { text: CELL, bold: false, link: "" });
      written = written || spoke;
    }
    if (!flat) brk();
  };

  walk(root, { bold: false, italic: false, link: "" }, "", false);
  if (line) lines.push(line);
  return { parts: withEdges(finish(lines, single), edges(root), single), dropped };
}

// Elements that wrap a whole copied document rather than any of its words:
// whitespace directly inside them is the clipboard's own formatting.
const WRAPPER = new Set(["HTML", "BODY"]);

// edges says whether a pasted fragment starts and ends with a space that is
// part of what was copied, which finish()'s trims would otherwise take.
//
// Those trims are for markup indentation: the newlines and spaces between
// and inside block elements, which a browser does not draw. But a fragment
// copied out of the middle of a line has no blocks, and its edge spaces are
// the words' own: " world" copied out of "Hello world" and pasted after
// "Hello" made "Helloworld". So an edge space counts where a browser would
// draw it: before the first words (or after the last) with no line-making
// element between it and them, whether in the words' own text, in an inline
// element round them, or in a text node of its own beside one (" <b>world</b>"
// is a space and a bold word). The one whitespace that is not the words' is
// formatting: a run holding a line break, directly in the fragment or in its
// <html>/<body>, is the clipboard's wrapping or pretty-printing (Windows pads
// a fragment with CRLFs, an indented document puts a newline before each
// element), never something a selection started with. Inside an inline
// element, or as a no-break space, it counts all the same. A fragment of
// nothing but such a space is one space.
//
// Answers {lead, trail, lone}; each edge becomes one space, as a browser
// draws any run of them.
function edges(root) {
  const seq = [];
  const visit = (node, inline) => {
    for (const c of node.childNodes || []) {
      if (c.nodeType === TEXT) {
        const t = String(c.nodeValue || "").replace(JUNK, "");
        if (t) seq.push({ text: t, inline });
        continue;
      }
      if (c.nodeType !== ELEMENT) continue;
      const name = String(c.nodeName || "").toUpperCase();
      if (SKIP.has(name)) continue;
      if (makesLines(c, name)) {
        seq.push({ stop: true });
        continue;
      }
      visit(c, inline || !WRAPPER.has(name));
    }
  };
  visit(root, false);
  const side = (items, edge) => {
    let space = false;
    for (const it of items) {
      if (it.stop) return { at: false, words: true };
      if (isBlank(it.text)) {
        if (it.inline || it.text.includes("\u00A0") || !/[\n\r]/.test(it.text)) space = true;
        continue;
      }
      return { at: space || edge.test(it.text), words: true };
    }
    return { at: space, words: false };
  };
  const lead = side(seq, LEADING);
  const trail = side([...seq].reverse(), TRAILING);
  return { lead: lead.at && lead.words, trail: trail.at && trail.words, lone: !lead.words && lead.at };
}

// makesLines: an element a browser starts a line for, or that puts its own
// line in, so whitespace beside it is not drawn at the fragment's edge.
function makesLines(el, name) {
  return BLOCK.has(name) || name === "BR" || name === "IMG" || name === "UL" || name === "OL" || name === "LI" ||
    name === "TABLE" || name === "TR" || name === "TD" || name === "TH" || name === "THEAD" || name === "TBODY" ||
    name === "TFOOT" || headingLevel(name) > 0 || wordItem(el);
}

// withEdges puts edges()'s spaces back on the finished parts, unmarked.
function withEdges(parts, { lead, trail, lone }, single) {
  const space = () => ({ text: " ", bold: false, italic: false, link: "" });
  if (lone) return parts.length ? parts : [space()];
  if (!parts.length) return parts;
  if (single) {
    const text = (lead ? " " : "") + parts[0].text + (trail ? " " : "");
    return [{ ...parts[0], text }];
  }
  const out = [...parts];
  if (lead) out.splice(out[0].kind ? 1 : 0, 0, space());
  if (trail) out.push(space());
  return out;
}

// plainParts is the same job for a paste carrying no markup at all. The text
// still has to arrive as LINES: a newline inside one text node is not a line
// break in a contenteditable.
//
// It does not share finish()'s trims. Those clean up after markup, whose
// indentation leaves spaces at both ends of every line; plain text has no
// markup, so its spaces are the words' own. Trimmed, " world" pasted after
// "Hello" made "Helloworld", and a pasted space inserted nothing. Only the
// blank lines are tidied as finish() tidies them: a run of them is one, and
// none at either end.
export function plainParts(text, opts) {
  const single = !!(opts && opts.single);
  const rows = String(text || "")
    .replace(/\r\n?/g, "\n")
    .replace(JUNK, "")
    .replace(/[\t\u00A0]/g, " ")
    .split("\n");
  const dropped = { remote: 0, tables: 0 };
  const run = (s) => ({ text: s, bold: false, italic: false, link: "" });
  // One line, even one of nothing but spaces, goes in as it came: a paste
  // into the middle of a line is joined to the words either side.
  if (rows.length === 1) return { parts: rows[0] ? [run(rows[0])] : [], dropped };
  // Several: a line holding only whitespace is a blank line, null here.
  const kept = [];
  for (const s of rows) {
    if (!isBlank(s)) kept.push(s);
    else if (kept.length && kept[kept.length - 1] !== null) kept.push(null);
  }
  while (kept.length && kept[kept.length - 1] === null) kept.pop();
  if (single) {
    const words = kept.filter((s) => s !== null).join(" ");
    return { parts: words ? [run(words)] : [], dropped };
  }
  const parts = [];
  kept.forEach((s, i) => {
    if (i) parts.push({ text: "\n" });
    if (s !== null) parts.push(run(s));
  });
  return { parts, dropped };
}

// finish tidies the lines and flattens them back into runs.
//
// The trims are not cosmetic: a block boundary in real-world markup leaves
// stray spaces at both ends of nearly every line, and a Word list item still
// carries the bullet character its own markup drew.
function finish(lines, single) {
  const kept = [];
  for (const l of lines) {
    // A run of blank lines is one, and a blank line with nothing above it
    // separates nothing. A line that trims away to nothing is not a blank
    // line either: it never got this far, so it cannot break a run.
    if (l.blank) {
      if (kept.length && !kept[kept.length - 1].blank) kept.push(l);
      continue;
    }
    // A subject is a mail header — a string — so a picture has nowhere to be
    // in one. Dropped here rather than at the <img>, so the count of what
    // could not come stays about the picture and not about the field.
    if (single) l.runs = l.runs.filter((r) => !r.picture);
    if (l.kind === WORD_ITEM) resolveWordItem(l);
    trim(l);
    if (l.runs.length) kept.push(l);
  }
  // Nor does one with nothing below it.
  while (kept.length && kept[kept.length - 1].blank) kept.pop();
  // After the trim, so a heading whose words all fell away cannot decide the
  // level everything else is measured against.
  headingKinds(kept);
  if (single) {
    // Everything arrives as one line with no marks on it, because there is
    // nothing bold or a bullet could mean in one.
    // A blank line holds no runs, so it adds only a space the collapse takes.
    const text = kept.map((l) => l.runs.map((r) => r.text).join("")).join(" ").replace(SPACES, " ").trim();
    return text ? [{ text, bold: false, link: "" }] : [];
  }
  const parts = [];
  kept.forEach((l, i) => {
    if (i) parts.push({ text: "\n" });
    if (l.kind) parts.push({ kind: l.kind });
    for (const r of l.runs) parts.push(r);
  });
  return parts;
}

// headingKinds decides which of the two levels each pasted heading becomes.
//
// The rule: the SHALLOWEST heading in this paste is a heading, and anything
// under it is a subheading. It is relative rather than absolute because the
// same <h2> means two different things depending on where it came from — a
// document written from scratch heads its sections with H1, and a section
// lifted out of a long one heads them with H2 or H3 because the levels above
// belong to the document it left behind. Both are somebody's top level, and
// both should arrive as one.
//
// The absolute rule — H1 is a heading, everything else a subheading — was the
// obvious call and is wrong exactly half the time it matters: it turns a whole
// pasted section into subheadings with no heading anywhere above them. The
// cost of the relative rule is that two SEPARATE pastes into one message are
// each measured against themselves, so a section pasted after a full document
// can start at the same level as that document's H1. That is visible and one
// tap from fixed; the alternative is invisible and affects every paste of a
// section, which is most of them.
function headingKinds(lines) {
  let top = 0;
  for (const l of lines) if (l.kind === HEAD && (!top || l.level < top)) top = l.level;
  for (const l of lines) if (l.kind === HEAD) l.kind = l.level === top ? HEADING : SUBHEADING;
}

// resolveWordItem reads a Word list paragraph's own glyph off the front of its
// words: which kind of list it is, and then away with it.
function resolveWordItem(l) {
  const first = l.runs.find((r) => r.text !== undefined && r.text.trim() !== "");
  l.kind = "bullet";
  if (!first) return;
  const m = GLYPH.exec(first.text);
  if (!m) return;
  if (m[1]) l.kind = "number";
  first.text = first.text.slice(m[0].length);
}

// trim takes the whitespace off both ends of a line and drops whatever runs
// are left holding nothing. A picture is not text and ends the trim from that
// side — there is nothing to take off it, and it is not nothing.
function trim(l) {
  while (l.runs.length && l.runs[0].text !== undefined) {
    l.runs[0].text = l.runs[0].text.replace(LEADING, "");
    if (l.runs[0].text) break;
    l.runs.shift();
  }
  while (l.runs.length) {
    const last = l.runs[l.runs.length - 1];
    if (last.text === undefined) break;
    last.text = last.text.replace(TRAILING, "");
    if (last.text) break;
    l.runs.pop();
  }
}

// collapse is what a browser does to whitespace when it lays text out, plus
// the hard space: Word pads its list glyphs with runs of &nbsp;, and a hard
// space that survived into a message would set the line differently in an
// email from how it looked in the editor.
const collapse = (s) => s.replace(SPACES, " ");

// isBlank: nothing but whitespace, the hard space included.
const isBlank = (s) => String(s).replace(SPACES, "") === "";

// interchange spots WebKit's <br class="Apple-interchange-newline">, the break
// it writes where a copied selection starts or ends. Read by its class, never
// by where it sits (Oficina's paste.mjs learned that one).
const interchange = (el) =>
  /(?:^|\s)Apple-interchange-newline(?:\s|$)/.test(String((el.getAttribute && el.getAttribute("class")) || ""));

// pasteLink decides where a pasted anchor points, or that it points nowhere.
//
// Nowhere is a real answer and the existing one: an address we would not put
// in an email loses its anchor and keeps its words, which is right — a
// javascript: link, or a relative one whose document we never saw, cannot be
// made to work by guessing. What is new is the two cases where the address IS
// knowable and was being thrown away anyway.
//
// `link` is the app's rule for what may be stored (the top of this file); with
// none, nothing is.
export function pasteLink(href, link) {
  const raw = String(href || "").trim();
  if (!raw || !link) return "";
  const plain = unwrap(raw);
  return link(plain) || link(secure(plain));
}

// unwrap follows the redirectors a copy out of a real document arrives wrapped
// in — Google's when you copy from Docs, Microsoft's Safe Links when you copy
// from a mail somebody sent you. Storing the wrapper points every attendee at
// somebody else's tracker, and it is not where the organizer thinks their link
// goes. (Verified in a browser: a link copied from Google Docs stored as
// google.com/url?q=… and that is what would have gone out.)
function unwrap(s) {
  let url;
  try { url = new URL(s); } catch { return s; }
  const host = url.hostname.toLowerCase();
  let inner = "";
  if (url.pathname === "/url" && (host === "google.com" || host.endsWith(".google.com"))) {
    inner = url.searchParams.get("q") || url.searchParams.get("url") || "";
  } else if (host.endsWith("safelinks.protection.outlook.com")) {
    inner = url.searchParams.get("url") || "";
  }
  if (!inner) return s;
  // One hop only. A wrapper wrapping a wrapper is not a thing to follow
  // around, and the loop it could make is not worth the address it saves.
  try { new URL(inner); } catch { return s; }
  return inner;
}

// secure is the http:// case, and the one address we can keep without
// guessing: same host, same path, and every browser's address bar now calls
// the http one not secure. The alternative is what happens today — the anchor
// is dropped and the words stay — which loses an address the organizer meant
// to send. It is only ever reached when the address was refused as it stood.
function secure(s) {
  try {
    const u = new URL(s);
    if (u.protocol !== "http:") return s;
    u.protocol = "https:";
    return u.href;
  } catch {
    return s;
  }
}

// wordItem spots the paragraph Word writes instead of a list item.
//
// `mso-list:Ignore` is the marker Word puts on the span holding the glyph
// ITSELF — it sits inside the item and means the opposite of what it looks
// like. Reading it as another item started a fresh line between "1." and the
// words it numbers.
function wordItem(el) {
  const st = el.getAttribute && el.getAttribute("style");
  return !!st && /mso-list\s*:/i.test(st) && !/mso-list\s*:\s*(?:none|ignore)/i.test(st);
}
