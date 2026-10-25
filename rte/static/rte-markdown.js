// The Markdown codec: how the editor reads a stored Markdown value into a
// document and writes a document back. It is the twin of the Go codec
// (rte/markdown.go) and is held to the same fixtures, byte for byte
// (testdata/codec/markdown.json, markdown_node_test.go). The server
// normalises every write, so it stays the fence; this file is what keeps the
// screen honest, because the editor writes toStored's bytes into the field on
// every change and a difference from the server would mean the person saw one
// document and the server stored another.
//
// The rules are Go's, line for line, and a change to either side must be made
// to both. Where a rule looks odd, markdown.go's comment on the same rule has
// the reason. Everything that is not Markdown (lowering, building the
// document, paste) is rte-html.js's, shared through defineCodec.
//
// Characters are walked as code points, as Go walks runes, so a character
// outside the BMP is one character on both sides.

import { SPACE, atomTag, blank, defineCodec, linkOK, mergeRuns } from "./rte-html.js";

const PARAGRAPH = "paragraph";
const HEADING = "heading";
const SUBHEADING = "subheading";
const BULLET = "bullet";
const NUMBER = "number";
const ATOM = "atom";

// allSpace: nothing but HTML whitespace, Go's strings.Trim(s, htmlSpace) == "".
const allSpace = (s) => {
  for (let i = 0; i < s.length; i++) if (!SPACE.includes(s[i])) return false;
  return true;
};

function trimLeftSpace(s) {
  let i = 0;
  while (i < s.length && SPACE.includes(s[i])) i++;
  return s.slice(i);
}

function trimRightSpace(s) {
  let n = s.length;
  while (n > 0 && SPACE.includes(s[n - 1])) n--;
  return s.slice(0, n);
}

// mdSpace: what emphasis must not sit against. c is one character.
const mdSpace = (c) => c.length === 1 && SPACE.includes(c);

// mdWord: what `_` may not touch on its outer side. Every non-ASCII
// character counts, so the two sides need no Unicode tables to agree.
const mdWord = (c) => c.codePointAt(0) >= 0x80 || /^[A-Za-z0-9]$/.test(c);

const PUNCT = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~";
const asciiPunct = (c) => c.length === 1 && PUNCT.includes(c);

// parseMarkdown reads a stored value into lines: one line per line that is
// not blank, a marker read only at its very start, none for a single-line
// field, and a block atom a line holding its tag and nothing else.
// markdown.go's parseMarkdown has why. atoms is the field's (atomDefs).
function parseMarkdown(stored, single, atoms) {
  let s = String(stored ?? "");
  // Go turns invalid UTF-8 into U+FFFD; a lone surrogate is a JS string's
  // equivalent, and the form would send it as U+FFFD. NUL goes, as in Go.
  if (typeof s.toWellFormed === "function") s = s.toWellFormed();
  s = s.replaceAll("\0", "").replaceAll("\r\n", "\n").replaceAll("\r", "\n");
  const doc = [];
  let items = 0;
  for (const raw of s.split("\n")) {
    if (allSpace(raw)) continue;
    if (!single && atoms.size) {
      const rs = Array.from(trimRightSpace(trimLeftSpace(raw)));
      const found = atomAt(rs, 0, atoms);
      if (found && found.end === rs.length && found.tag === "div" && atoms.get(found.atom.name).block) {
        doc.push({ kind: ATOM, runs: [], atom: found.atom });
        items = 0;
        continue;
      }
    }
    let kind = PARAGRAPH;
    let content = raw;
    if (!single) [kind, content] = lineKind(raw, items);
    items = kind === NUMBER ? items + 1 : 0;
    doc.push({ kind, runs: parseInline(content, atoms) });
  }
  return doc;
}

const isDigit = (c) => c >= "0" && c <= "9";

// lineKind is Go's mdLineKind: a number is an item only as 1, or as the next
// number (or 1 again) in a list, because the model cannot show any other.
function lineKind(raw, items) {
  let n = 0;
  while (n < raw.length && raw[n] === "#") n++;
  if (n >= 1 && n <= 6 && n < raw.length && raw[n] === " ") {
    return [n <= 2 ? HEADING : SUBHEADING, raw.slice(n + 1)];
  }
  if (raw.length >= 2 && "-*+".includes(raw[0]) && raw[1] === " ") return [BULLET, raw.slice(2)];
  let d = 0;
  while (d < raw.length && d < 10 && isDigit(raw[d])) d++;
  if (d >= 1 && d <= 9 && d + 1 < raw.length && (raw[d] === "." || raw[d] === ")") && raw[d + 1] === " ") {
    const digits = raw.slice(0, d);
    if (digits === "1" || (items > 0 && digits === String(items + 1))) return [NUMBER, raw.slice(d + 2)];
  }
  return [PARAGRAPH, raw];
}

const TEXT = 0;
const DELIM = 1;
const BRACKET = 2;
const LINK_START = 3;
const LINK_END = 4;
const RAW = 5; // rs[from:to] as typed: an image
const ATOM_ITEM = 6; // an inline atom

// parseInline is Go's: CommonMark's delimiter algorithm cut down to `*`/`_`
// emphasis, `[words](address)` and backslash escapes. What does not match
// stays as the characters typed, and a code span, an image, and an HTML
// tag, comment or autolink are read whole as the characters typed. A
// declared atom's tag, in the writer's exact shape, is the one piece of HTML
// read as markup (atomAt).
function parseInline(s, atoms) {
  const rs = Array.from(s);
  const p = { items: [], top: -1 };
  const sc = new Scan(rs);
  const brackets = [];
  // brackets[0:dead] can no longer open a link; a count, not a flag on
  // each, so closing a link does not walk every [ still open.
  let dead = 0;
  let text = "";
  let found = null;
  const flush = () => {
    if (text !== "") {
      p.items.push({ kind: TEXT, text });
      text = "";
    }
  };
  for (let i = 0; i < rs.length;) {
    const c = rs[i];
    if (c === "\\" && i + 1 < rs.length && asciiPunct(rs[i + 1])) {
      text += rs[i + 1];
      i += 2;
    } else if (c === "*" || c === "_") {
      let j = i;
      while (j < rs.length && rs[j] === c) j++;
      const before = i > 0 ? rs[i - 1] : " ";
      const after = j < rs.length ? rs[j] : " ";
      let canOpen = !mdSpace(after);
      let canClose = !mdSpace(before);
      if (c === "_") {
        canOpen = canOpen && !mdWord(before);
        canClose = canClose && !mdWord(after);
      }
      if (!canOpen && !canClose) {
        text += c.repeat(j - i);
        i = j;
        continue;
      }
      flush();
      p.items.push({
        kind: DELIM, ch: c, n: j - i, orig: j - i, canOpen, canClose,
        prev: p.top, next: -1, openB: 0, openI: 0, closeB: 0, closeI: 0,
      });
      const d = p.items.length - 1;
      if (p.top >= 0) p.items[p.top].next = d;
      p.top = d;
      i = j;
    } else if (c === "`") {
      let j = i;
      while (j < rs.length && rs[j] === "`") j++;
      let end = sc.codeEnd(j, j - i);
      if (end < 0) end = j;
      text += rs.slice(i, end).join("");
      i = end;
    } else if (c === "<" && atoms.size && (found = atomAt(rs, i, atoms))) {
      if (found.tag === "span" && !atoms.get(found.atom.name).block) {
        flush();
        p.items.push({ kind: ATOM_ITEM, atom: found.atom });
      } else {
        // A block atom inside a line, or an atom spelt with the other tag:
        // its words, as in an HTML value.
        text += found.atom.text;
      }
      i = found.end;
    } else if (c === "<") {
      let end = sc.htmlEnd(i);
      if (end < 0) end = i + 1;
      text += rs.slice(i, end).join("");
      i = end;
    } else if (c === "[" || (c === "!" && i + 1 < rs.length && rs[i + 1] === "[")) {
      const image = c === "!";
      flush();
      p.items.push({ kind: BRACKET, text: image ? "![" : "[" });
      brackets.push({ item: p.items.length - 1, pos: i, bottom: p.top, image });
      i += image ? 2 : 1;
    } else if (c === "]" && brackets.length > 0) {
      const b = brackets[brackets.length - 1];
      const active = b.image || brackets.length > dead;
      brackets.pop();
      dead = Math.min(dead, brackets.length);
      if (!active) {
        text += "]";
        i++;
        continue;
      }
      const dest = linkDest(rs, i + 1);
      // A link needs words, or the address typed would vanish. An image,
      // or anything else shaped like a link that is not one, is read whole
      // as the characters typed, recognised by its shape (markdown.go has
      // why).
      if (b.image || !dest || rs.slice(b.pos + 1, i).every(mdSpace)) {
        const end = dest ? dest.end : sc.tailEnd(i + 1);
        if (end < 0) {
          text += "]";
          i++;
          continue;
        }
        text = "";
        p.items.length = b.item;
        p.items.push({ kind: RAW, from: b.pos, to: end });
        p.top = b.bottom;
        if (p.top >= 0) p.items[p.top].next = -1;
        i = end;
        continue;
      }
      flush();
      processEmphasis(p, b.bottom);
      const it = p.items[b.item];
      it.kind = LINK_START;
      it.href = linkOK(dest.href) ? dest.href : "";
      p.items.push({ kind: LINK_END });
      dead = brackets.length;
      i = dest.end;
    } else {
      text += c;
      i++;
    }
  }
  flush();
  processEmphasis(p, -1);
  return runsOfItems(p.items, rs);
}

const isAlpha = (c) => /^[A-Za-z]$/.test(c);
const isAlnum = (c) => /^[A-Za-z0-9]$/.test(c);

// Scan is Go's mdScan: where a code span or HTML token ends, remembering
// what it has searched so a line of unmatched openers costs one pass.
class Scan {
  constructor(rs) {
    this.rs = rs;
    this.ticks = null;
    this.tickNext = null;
    this.noComment = rs.length;
    this.noQuote = { '"': rs.length, "'": rs.length };
    this.closeAt = null;
  }

  // tailEnd is Go's: `(` to its matching `)`, escapes and quoted titles
  // skipped, found for every ( in one pass from the right.
  tailEnd(open) {
    const rs = this.rs;
    const n = rs.length;
    if (open >= n || rs[open] !== "(") return -1;
    if (!this.closeAt) {
      const next = { '"': -1, "'": -1 };
      const quoteAfter = new Array(n);
      for (let j = n - 1; j >= 0; j--) {
        const c = rs[j];
        if (c === '"' || c === "'") {
          quoteAfter[j] = next[c];
          next[c] = j;
        }
      }
      const closeAt = new Array(n + 1);
      closeAt[n] = -1;
      for (let j = n - 1; j >= 0; j--) {
        const c = rs[j];
        if (c === "\\" && j + 1 < n && asciiPunct(rs[j + 1])) {
          closeAt[j] = closeAt[j + 2];
        } else if ((c === '"' || c === "'") && j > 0 && (rs[j - 1] === " " || rs[j - 1] === "\t") && quoteAfter[j] >= 0) {
          closeAt[j] = closeAt[quoteAfter[j] + 1];
        } else if (c === ")") {
          closeAt[j] = j;
        } else if (c === "(") {
          const m = closeAt[j + 1];
          closeAt[j] = m >= 0 ? closeAt[m + 1] : -1;
        } else {
          closeAt[j] = closeAt[j + 1];
        }
      }
      this.closeAt = closeAt;
    }
    const m = this.closeAt[open + 1];
    return m >= 0 ? m + 1 : -1;
  }

  codeEnd(from, n) {
    const rs = this.rs;
    if (!this.ticks) {
      this.ticks = new Map();
      this.tickNext = new Map();
      for (let i = 0; i < rs.length;) {
        if (rs[i] !== "`") {
          i++;
          continue;
        }
        let j = i;
        while (j < rs.length && rs[j] === "`") j++;
        if (!this.ticks.has(j - i)) this.ticks.set(j - i, []);
        this.ticks.get(j - i).push(i);
        i = j;
      }
    }
    const runs = this.ticks.get(n) || [];
    let k = this.tickNext.get(n) || 0;
    while (k < runs.length && runs[k] < from) k++;
    this.tickNext.set(n, k);
    return k === runs.length ? -1 : runs[k] + n;
  }

  htmlEnd(i) {
    let e = this.autolinkEnd(i);
    if (e > 0) return e;
    e = this.commentEnd(i);
    if (e > 0) return e;
    return this.tagEnd(i);
  }

  autolinkEnd(i) {
    const rs = this.rs;
    const n = rs.length;
    let p = i + 1;
    if (p < n && isAlpha(rs[p])) {
      for (p++; p < n && (isAlnum(rs[p]) || "+.-".includes(rs[p])); p++);
      const l = p - (i + 1);
      if (l >= 2 && l <= 32 && p < n && rs[p] === ":") {
        for (p++; p < n; p++) {
          const c = rs[p];
          if (c === ">") return p + 1;
          const cp = c.codePointAt(0);
          if (cp <= 0x20 || cp === 0x7f || c === "<") break;
        }
      }
    }
    p = i + 1;
    while (p < n && (isAlnum(rs[p]) || (rs[p].length === 1 && ".!#$%&'*+/=?^_`{|}~-".includes(rs[p])))) p++;
    if (p === i + 1 || p >= n || rs[p] !== "@") return -1;
    for (p++; ; p++) {
      const start = p;
      while (p < n && (isAlnum(rs[p]) || rs[p] === "-")) p++;
      const l = p - start;
      if (l < 1 || l > 63 || !isAlnum(rs[start]) || !isAlnum(rs[p - 1]) || p >= n) return -1;
      if (rs[p] === ">") return p + 1;
      if (rs[p] !== ".") return -1;
    }
  }

  commentEnd(i) {
    const rs = this.rs;
    const n = rs.length;
    if (i + 3 >= n || rs[i + 1] !== "!" || rs[i + 2] !== "-" || rs[i + 3] !== "-") return -1;
    const p = i + 4;
    if (p < n && rs[p] === ">") return p + 1;
    if (p + 1 < n && rs[p] === "-" && rs[p + 1] === ">") return p + 2;
    if (p >= this.noComment) return -1;
    for (let q = p; q + 2 < n; q++) {
      if (rs[q] === "-" && rs[q + 1] === "-" && rs[q + 2] === ">") return q + 3;
    }
    this.noComment = p;
    return -1;
  }

  quote(q, from) {
    if (from >= this.noQuote[q]) return -1;
    for (let p = from; p < this.rs.length; p++) if (this.rs[p] === q) return p;
    this.noQuote[q] = from;
    return -1;
  }

  tagEnd(i) {
    const rs = this.rs;
    const n = rs.length;
    const ws = (p) => {
      while (p < n && (rs[p] === " " || rs[p] === "\t")) p++;
      return p;
    };
    const name = (p) => {
      while (p < n && (isAlnum(rs[p]) || rs[p] === "-")) p++;
      return p;
    };
    let p = i + 1;
    const closing = p < n && rs[p] === "/";
    if (closing) p++;
    if (p >= n || !isAlpha(rs[p])) return -1;
    p = name(p + 1);
    if (closing) {
      p = ws(p);
      return p < n && rs[p] === ">" ? p + 1 : -1;
    }
    for (;;) {
      const q = ws(p);
      if (q < n && rs[q] === ">") return q + 1;
      if (q + 1 < n && rs[q] === "/" && rs[q + 1] === ">") return q + 2;
      if (q === p || q >= n || !(isAlpha(rs[q]) || rs[q] === "_" || rs[q] === ":")) return -1;
      for (p = q + 1; p < n && (isAlnum(rs[p]) || (rs[p].length === 1 && "_.:-".includes(rs[p]))); p++);
      let r = ws(p);
      if (r >= n || rs[r] !== "=") continue;
      r = ws(r + 1);
      if (r >= n) return -1;
      const c = rs[r];
      if (c === '"' || c === "'") {
        const e = this.quote(c, r + 1);
        if (e < 0) return -1;
        p = e + 1;
        continue;
      }
      const start = r;
      while (r < n && !(rs[r].length === 1 && " \t\"'=<>`".includes(rs[r]))) r++;
      if (r === start) return -1;
      p = r;
    }
  }
}

const isAtomWordChar = (c) => (c >= "a" && c <= "z") || (c >= "0" && c <= "9") || c === "-";

// atomAt is Go's mdAtomAt: the declared atom tag, in the writer's exact
// shape, that starts with the < at rs[i], as {atom, tag, end}, or null.
// Double-quoted name="value" attributes in any order, the first of a name
// counting; text up to the next <, which must start the closing tag; only
// the references atomUnescape knows.
function atomAt(rs, i, atoms) {
  const n = rs.length;
  const has = (p, s) => {
    for (const c of s) {
      if (p >= n || rs[p] !== c) return false;
      p++;
    }
    return true;
  };
  let tag;
  if (has(i, "<span")) tag = "span";
  else if (has(i, "<div")) tag = "div";
  else return null;
  let p = i + 1 + tag.length;
  const attrs = new Map();
  for (;;) {
    let q = p;
    while (q < n && (rs[q] === " " || rs[q] === "\t")) q++;
    if (q < n && rs[q] === ">") {
      p = q + 1;
      break;
    }
    if (q === p || q >= n || !(rs[q] >= "a" && rs[q] <= "z")) return null;
    const start = q;
    while (q < n && isAtomWordChar(rs[q])) q++;
    const name = rs.slice(start, q).join("");
    if (!has(q, '="')) return null;
    q += 2;
    const vstart = q;
    while (q < n && rs[q] !== '"') q++;
    if (q >= n) return null;
    if (!attrs.has(name)) attrs.set(name, atomUnescape(rs.slice(vstart, q).join("")));
    p = q + 1;
  }
  const tstart = p;
  while (p < n && rs[p] !== "<") p++;
  if (!has(p, `</${tag}>`)) return null;
  const a = attrs.has("data-rst-atom") ? atoms.get(attrs.get("data-rst-atom")) : null;
  if (!a) return null;
  const kept = {};
  for (const k of a.keys) kept[k] = attrs.get(`data-${k}`) ?? "";
  return { atom: { name: a.name, attrs: kept, text: atomUnescape(rs.slice(tstart, p).join("")) }, tag, end: p + tag.length + 3 };
}

// The references an atom tag's value and words may hold, as Go's
// mdAtomRefs; any other & is itself.
const ATOM_REFS = [["&amp;", "&"], ["&lt;", "<"], ["&gt;", ">"], ["&quot;", '"'], ["&#13;", "\r"], ["&#10;", "\n"]];

function atomUnescape(s) {
  if (!s.includes("&")) return s;
  let out = "";
  for (let i = 0; i < s.length;) {
    const ref = s[i] === "&" ? ATOM_REFS.find(([r]) => s.startsWith(r, i)) : null;
    if (ref) {
      out += ref[1];
      i += ref[0].length;
    } else {
      out += s[i];
      i++;
    }
  }
  return out;
}

// escAtom is Go's mdAtomEscaper: what would end a value or the words, and
// the line breaks a Markdown line cannot hold.
const ATOM_ESC = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "\r": "&#13;", "\n": "&#10;" };
const escAtom = (s) => s.replace(/[&<>"\r\n]/g, (c) => ATOM_ESC[c]);

// linkDest reads `(address)` or `(<address>)` at rs[p]: {href, end} or null.
// Balanced parentheses in a bare address, nesting capped at 32, as in Go.
function linkDest(rs, p) {
  if (p >= rs.length || rs[p] !== "(") return null;
  p++;
  let b = "";
  if (p < rs.length && rs[p] === "<") {
    for (p++; p < rs.length; p++) {
      const c = rs[p];
      if (c === ">") {
        if (p + 1 < rs.length && rs[p + 1] === ")" && b !== "") return { href: b, end: p + 2 };
        return null;
      }
      if (c === "<") return null;
      if (c === "\\" && p + 1 < rs.length && asciiPunct(rs[p + 1])) {
        p++;
        b += rs[p];
      } else {
        b += c;
      }
    }
    return null;
  }
  let depth = 0;
  for (; p < rs.length; p++) {
    const c = rs[p];
    if (c === "\\" && p + 1 < rs.length && asciiPunct(rs[p + 1])) {
      p++;
      b += rs[p];
      continue;
    }
    const cp = c.codePointAt(0);
    if (c === "(") {
      if (++depth > 32) return null;
    } else if (c === ")") {
      if (depth === 0) return b !== "" ? { href: b, end: p + 1 } : null;
      depth--;
    } else if (cp <= 0x20 || cp === 0x7f) {
      return null;
    }
    b += c;
  }
  return null;
}

function removeDelim(p, d) {
  const it = p.items[d];
  if (it.prev >= 0) p.items[it.prev].next = it.next;
  if (it.next >= 0) p.items[it.next].prev = it.prev;
  else p.top = it.prev;
}

// processEmphasis is Go's, which is commonmark.js's with its rule of 3 and
// its openers_bottom bound.
function processEmphasis(p, bottom) {
  if (p.top === bottom) return;
  const openersBottom = new Array(12).fill(bottom);
  let closer = p.top;
  while (closer >= 0 && p.items[closer].prev !== bottom) closer = p.items[closer].prev;
  while (closer >= 0) {
    const c = p.items[closer];
    if (!c.canClose) {
      closer = c.next;
      continue;
    }
    const key = (c.orig % 3) + (c.canOpen ? 3 : 0) + (c.ch === "*" ? 6 : 0);
    let opener = c.prev;
    let found = false;
    while (opener >= 0 && opener !== bottom && opener !== openersBottom[key]) {
      const o = p.items[opener];
      const odd = (c.canOpen || o.canClose) && c.orig % 3 !== 0 && (o.orig + c.orig) % 3 === 0;
      if (o.ch === c.ch && o.canOpen && !odd) {
        found = true;
        break;
      }
      opener = o.prev;
    }
    if (!found) {
      const old = closer;
      closer = c.next;
      openersBottom[key] = p.items[old].prev;
      if (!p.items[old].canOpen) removeDelim(p, old);
      continue;
    }
    const o = p.items[opener];
    const use = c.n >= 2 && o.n >= 2 ? 2 : 1;
    o.n -= use;
    c.n -= use;
    if (use === 2) {
      o.openB++;
      c.closeB++;
    } else {
      o.openI++;
      c.closeI++;
    }
    o.next = closer;
    c.prev = opener;
    if (o.n === 0) removeDelim(p, opener);
    if (c.n === 0) {
      const next = c.next;
      removeDelim(p, closer);
      closer = next;
    }
  }
  while (p.top >= 0 && p.top !== bottom) removeDelim(p, p.top);
}

// runsOfItems: a delimiter run closes, leaves its unmatched characters, then
// opens.
function runsOfItems(items, rs) {
  const out = [];
  let bold = 0;
  let italic = 0;
  let href = "";
  const emit = (text) => {
    if (text !== "") out.push({ text, bold: bold > 0, italic: italic > 0, href });
  };
  for (const it of items) {
    switch (it.kind) {
      case TEXT:
        emit(it.text);
        break;
      case RAW:
        emit(rs.slice(it.from, it.to).join(""));
        break;
      case ATOM_ITEM:
        out.push({ text: "", bold: bold > 0, italic: italic > 0, href, atom: it.atom });
        break;
      case DELIM:
        bold -= it.closeB;
        italic -= it.closeI;
        emit(it.ch.repeat(it.n));
        bold += it.openB;
        italic += it.openI;
        break;
      case BRACKET:
        emit(it.text);
        break;
      case LINK_START:
        href = it.href;
        break;
      case LINK_END:
        href = "";
        break;
    }
  }
  return mergeRuns(out);
}

const isList = (kind) => kind === BULLET || kind === NUMBER;

// writeMarkdown is Go's writeMarkdown: a blank line between blocks, none
// between the items of one list, numbers from 1 in each list.
function writeMarkdown(lines) {
  const ls = mdLines(lines);
  const out = [];
  let n = 0;
  ls.forEach((l, i) => {
    const listGoesOn = i > 0 && l.kind === ls[i - 1].kind && isList(l.kind);
    if (listGoesOn) out.push("\n");
    else if (i > 0) out.push("\n\n");
    switch (l.kind) {
      case HEADING:
        out.push("## ");
        break;
      case SUBHEADING:
        out.push("### ");
        break;
      case BULLET:
        out.push("- ");
        break;
      case NUMBER:
        if (!listGoesOn) n = 0;
        n++;
        out.push(`${n}. `);
        break;
      case ATOM:
        out.push(atomTag(l.atom, true, escAtom, escAtom));
        return;
    }
    out.push(spellInline(l.runs, true).out);
  });
  return out.join("");
}

// mdLines: a newline inside a line's words starts a paragraph, and lines
// with no words go. A block atom's line is kept, and an inline atom is never
// split.
function mdLines(lines) {
  const out = [];
  for (const l of lines) {
    if (l.kind === ATOM) {
      out.push(l);
      continue;
    }
    let cur = { kind: l.kind, runs: [] };
    for (const r of l.runs) {
      if (r.atom) {
        cur.runs.push(r);
        continue;
      }
      r.text.replaceAll("\r\n", "\n").replaceAll("\r", "\n").split("\n").forEach((piece, i) => {
        if (i > 0) {
          out.push(cur);
          cur = { kind: PARAGRAPH, runs: [] };
        }
        cur.runs.push({ ...r, text: piece });
      });
    }
    out.push(cur);
  }
  return out
    .map((l) => (l.kind === ATOM ? l : { kind: l.kind, runs: mergeRuns(l.runs) }))
    .filter((l) => l.kind === ATOM || !blank(l.runs));
}

// mdShape is Go's: marks move off the spaces at their ends, and a link on
// nothing but spaces loses its address.
function mdShape(runs) {
  const rs = mergeRuns(runs).map((r) => ({ ...r }));
  for (let i = 0; i < rs.length;) {
    let j = i + 1;
    while (j < rs.length && rs[j].href === rs[i].href) j++;
    if (rs[i].href !== "" && blank(rs.slice(i, j))) {
      for (let k = i; k < j; k++) rs[k].href = "";
    }
    i = j;
  }
  const bolded = unmarkEdges(mergeRuns(rs), "bold", (a, b) => a.href === b.href);
  const italics = unmarkEdges(bolded, "italic", (a, b) => a.href === b.href && a.bold === b.bold);
  return mergeRuns(italics);
}

// unmarkEdges clears `mark` from the spaces at each end of every stretch of
// alike runs that carry it.
function unmarkEdges(rs, mark, alike) {
  const out = [];
  for (let i = 0; i < rs.length;) {
    if (!rs[i][mark]) {
      out.push(rs[i]);
      i++;
      continue;
    }
    let j = i + 1;
    while (j < rs.length && rs[j][mark] && alike(rs[i], rs[j])) j++;
    const g = rs.slice(i, j).map((r) => ({ ...r }));
    const head = [];
    const tail = [];
    while (g.length > 0) {
      const t = g[0].text;
      const k = t.length - trimLeftSpace(t).length;
      if (k === 0) break;
      head.push({ ...g[0], text: t.slice(0, k), [mark]: false });
      if (k < t.length) {
        g[0].text = t.slice(k);
        break;
      }
      g.shift();
    }
    while (g.length > 0) {
      const t = g[g.length - 1].text;
      const k = trimRightSpace(t).length;
      if (k === t.length) break;
      tail.unshift({ ...g[g.length - 1], text: t.slice(k), [mark]: false });
      if (k > 0) {
        g[g.length - 1].text = t.slice(0, k);
        break;
      }
      g.pop();
    }
    // Appended one by one: spreading them into push() passes every run as
    // an argument, and a long enough stretch overflows the call stack.
    for (const part of [head, g, tail]) for (const r of part) out.push(r);
    i = j;
  }
  return out;
}

// spellInline is Go's: try each spelling in turn, read it back, keep the
// first that reads back exactly. Only marks are ever given up, never words.
// `runs` is what a reader gets back, which keptMarks holds the screen to.
function spellInline(runs, lineStart) {
  const want = mdShape(runs);
  const atoms = runAtoms(want);
  for (let step = 1; ; step++) {
    let r = want;
    if (step === 5) r = withoutMarks(want, false, true);
    if (step === 6) r = withoutMarks(want, true, true);
    const out = spellRuns(r, step === 2 || step === 4, step === 3 || step === 4, lineStart);
    if (step === 6 || runsEqual(parseInline(out, atoms), r)) return { out, runs: r };
  }
}

// runAtoms is Go's: the inline atoms runs hold, declared with the
// attributes each carries, so a spelling reads back as the field reads it.
function runAtoms(runs) {
  const atoms = new Map();
  for (const r of runs) {
    if (r.atom && !atoms.has(r.atom.name)) atoms.set(r.atom.name, { name: r.atom.name, block: false, keys: Object.keys(r.atom.attrs) });
  }
  return atoms;
}

const sameAtom = (a, b) => {
  if (!a || !b) return a === b;
  const ka = Object.keys(a.attrs);
  return a.name === b.name && a.text === b.text && ka.length === Object.keys(b.attrs).length &&
    ka.every((k) => Object.prototype.hasOwnProperty.call(b.attrs, k) && a.attrs[k] === b.attrs[k]);
};

function withoutMarks(runs, bold, italic) {
  return mergeRuns(runs.map((r) => ({ ...r, bold: r.bold && !bold, italic: r.italic && !italic })));
}

function runsEqual(a, b) {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i].text !== b[i].text || a[i].bold !== b[i].bold || a[i].italic !== b[i].italic || a[i].href !== b[i].href ||
      !sameAtom(a[i].atom, b[i].atom)) {
      return false;
    }
  }
  return true;
}

const escText = (s) => s.replace(/[\\*_[\]<>`]/g, (c) => "\\" + c);
const escDest = (s) => s.replace(/[\\<>]/g, (c) => "\\" + c);

// spellRuns writes shaped runs, link outside bold outside italic. underscore
// spells italic as `_` where no word character touches it from outside, and
// split gives every bold run its own `**` pair (markdown.go's spellInline has
// why).
function spellRuns(runs, underscore, split, lineStart) {
  const pieces = [];
  const italics = [];
  for (let i = 0; i < runs.length;) {
    let n = i + 1;
    while (n < runs.length && runs[n].href === runs[i].href) n++;
    const href = runs[i].href;
    const group = runs.slice(i, n);
    i = n;
    if (href) {
      // "!" then "[" would read back as an image, which is literal text.
      const k = pieces.length - 1;
      if (k >= 0 && pieces[k].endsWith("!")) pieces[k] = pieces[k].slice(0, -1) + "\\!";
      pieces.push("[");
    }
    for (let g = 0; g < group.length;) {
      let m = g + 1;
      while (!split && m < group.length && group[m].bold === group[g].bold) m++;
      const bold = group[g].bold;
      if (bold) pieces.push("**");
      for (const r of group.slice(g, m)) {
        let t = r.atom ? atomTag(r.atom, false, escAtom, escAtom) : escText(r.text);
        if (r.italic) {
          italics.push([pieces.length, pieces.length + 2]);
          pieces.push("*", t, "*");
          continue;
        }
        if (lineStart && pieces.length === 0 && !r.atom) t = escapeLineStart(t);
        pieces.push(t);
      }
      if (bold) pieces.push("**");
      g = m;
    }
    if (href) pieces.push(`](${mdDest(href)})`);
  }
  if (underscore) {
    for (const [a, b] of italics) {
      if (!mdWord(lastChar(pieces, a)) && !mdWord(firstChar(pieces, b + 1))) {
        pieces[a] = "_";
        pieces[b] = "_";
      }
    }
  }
  return pieces.join("");
}

// lastChar is the last character of pieces[0:end] joined, or a space at the
// line's edge. A lone low surrogate stands for its character here: mdWord
// only asks whether a character is ASCII.
function lastChar(pieces, end) {
  for (let i = end - 1; i >= 0; i--) if (pieces[i] !== "") return pieces[i][pieces[i].length - 1];
  return " ";
}

function firstChar(pieces, start) {
  for (let i = start; i < pieces.length; i++) if (pieces[i] !== "") return pieces[i][0];
  return " ";
}

// escapeLineStart is Go's: `#`, `-`, `+` and the `.` or `)` after digits.
function escapeLineStart(t) {
  if (t !== "" && "#-+".includes(t[0])) return "\\" + t;
  let d = 0;
  while (d < t.length && isDigit(t[d])) d++;
  if (d > 0 && d < t.length && (t[d] === "." || t[d] === ")")) return t.slice(0, d) + "\\" + t.slice(d);
  return t;
}

// mdDest: angle brackets when the address holds a space or a parenthesis.
const mdDest = (href) => (/[ ()]/.test(href) ? `<${escDest(href)}>` : escDest(href));

// keptRuns is what one line's runs read back as once stored, with the
// line's own text: split where mdLines splits it, each piece spelt as
// writeMarkdown spells it (or, for a single-line field, as writeLine does,
// newlines read as the spaces joinLines makes them). A separator is an
// unmarked run of itself, so the result lines up with the line character
// for character, which is how defineCodec's unkept lays it over the screen.
function keptRuns(runs, single) {
  if (single) return spellInline(runs.map((r) => (r.atom ? r : { ...r, text: r.text.replace(/[\r\n]/g, " ") })), false).runs;
  const out = [];
  let cur = [];
  const end = () => {
    // A piece with no words is not written at all; its characters are
    // whitespace, which unkept leaves alone, so they stand as they are.
    for (const r of blank(cur) ? cur : spellInline(cur, true).runs) out.push(r);
    cur = [];
  };
  for (const r of runs) {
    if (r.atom) {
      cur.push(r);
      continue;
    }
    r.text.split(/(\r\n|\r|\n)/).forEach((bit, i) => {
      if (i % 2) {
        end();
        out.push({ text: bit, bold: false, italic: false, href: "" });
      } else if (bit) {
        cur.push({ ...r, text: bit });
      }
    });
  }
  end();
  return out;
}

export const markdownCodec = defineCodec({
  read: parseMarkdown,
  write: writeMarkdown,
  writeLine: (runs) => spellInline(runs, false).out,
  kept: keptRuns,
});
