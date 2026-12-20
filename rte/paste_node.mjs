// paste_node: paste fixtures on stdin, one reading of each on stdout.
//
// This runs the REAL mapper (static/rte-paste.js) over the REAL clipboard
// payloads Google Docs, Word, Apple Notes and a plain editor produce, under
// plain Node — so the mapping is covered in the fast loop rather than only
// inside a headless Chrome. The module was written to touch nothing but
// nodeType / nodeName / childNodes / nodeValue / getAttribute, which is what
// makes the tree below enough to run it.
//
// The parser here is TEST-ONLY and deliberately small: it is not a second
// implementation of anything that ships, and nothing trusts it. It is also not
// taken on faith — the first app's browser test runs the SAME fixture file
// through a real browser's DOMParser and asserts the same readings, so a place
// where this parser disagrees with a browser shows up as a red test rather
// than as a quietly wrong expectation.
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import { pasteParts, plainParts } from "./static/rte-paste.js";

// link is a STAND-IN for the link rule an app hands the mapper, so the corpus
// has one to run against: an https: or mailto: address is kept, a bare email
// address becomes a mailto:, and anything else is dropped with its words kept.
// It gives the same answers as the first app's own rule does today; that rule
// is pinned by the app's own tests, not by this corpus. The browser test that
// reads these fixtures carries the same stand-in.
function link(href) {
  const s = String(href || "").trim();
  if (!s) return "";
  const stored = !s.includes(":") && validEmail(s) ? "mailto:" + s : s;
  if (/[\s"'<>]/.test(stored)) return "";
  try {
    const u = new URL(stored);
    if (u.protocol === "https:") return u.host !== "" ? stored : "";
    if (u.protocol === "mailto:") return validEmail(u.pathname) ? stored : "";
  } catch {
    // not an address at all
  }
  return "";
}

// validEmail: one @, something each side, a dot inside the domain.
function validEmail(s) {
  const at = s.indexOf("@");
  if (at <= 0 || at !== s.lastIndexOf("@")) return false;
  const domain = s.slice(at + 1);
  const dot = domain.indexOf(".");
  return dot > 0 && dot < domain.length - 1 && !domain.startsWith("-");
}

const NBSP = String.fromCharCode(0xa0);

// Elements that never hold anything.
const VOID = new Set(["AREA", "BASE", "BR", "COL", "EMBED", "HR", "IMG", "INPUT",
  "LINK", "META", "PARAM", "SOURCE", "TRACK", "WBR", "O:P"]);

// What an unclosed tag gives up when the next one opens. Real clipboard HTML
// is mostly well formed; Word's is the exception that makes this necessary.
const CLOSES = {
  P: new Set(["P", "DIV", "UL", "OL", "LI", "TABLE", "TR", "TD", "TH", "H1", "H2", "H3", "H4", "H5", "H6", "BLOCKQUOTE", "PRE"]),
  LI: new Set(["LI"]),
  TD: new Set(["TD", "TH", "TR"]),
  TH: new Set(["TD", "TH", "TR"]),
  TR: new Set(["TR"]),
};

const NAMED = {
  amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: NBSP,
  middot: String.fromCharCode(0xb7), bull: String.fromCharCode(0x2022),
  mdash: String.fromCharCode(0x2014), ndash: String.fromCharCode(0x2013),
  hellip: String.fromCharCode(0x2026), rsquo: String.fromCharCode(0x2019),
  lsquo: String.fromCharCode(0x2018), ldquo: String.fromCharCode(0x201c),
  rdquo: String.fromCharCode(0x201d), sect: String.fromCharCode(0xa7),
};

function decode(s) {
  return s.replace(/&(#x?[0-9a-f]+|[a-z]+);/gi, (whole, body) => {
    if (body[0] === "#") {
      const n = body[1] === "x" || body[1] === "X"
        ? parseInt(body.slice(2), 16)
        : parseInt(body.slice(1), 10);
      return Number.isFinite(n) ? String.fromCodePoint(n) : whole;
    }
    const hit = NAMED[body.toLowerCase()];
    return hit === undefined ? whole : hit;
  });
}

const element = (name) => ({
  nodeType: 1,
  nodeName: name,
  childNodes: [],
  attrs: {},
  getAttribute(k) {
    const v = this.attrs[k.toLowerCase()];
    return v === undefined ? null : v;
  },
});

const text = (value) => ({ nodeType: 3, nodeName: "#text", nodeValue: value, childNodes: [] });

function attrs(src) {
  const out = {};
  const re = /([:\w-]+)\s*(?:=\s*("[^"]*"|'[^']*'|[^\s"'>]+))?/g;
  let m;
  while ((m = re.exec(src))) {
    let v = m[2] === undefined ? "" : m[2];
    if (v && (v[0] === '"' || v[0] === "'")) v = v.slice(1, -1);
    out[m[1].toLowerCase()] = decode(v);
  }
  return out;
}

// parse builds a tree from a clipboard payload. Anything it does not
// understand becomes text, which is the same answer a browser gives.
export function parse(html) {
  const root = element("BODY");
  const stack = [root];
  const top = () => stack[stack.length - 1];
  let i = 0;
  while (i < html.length) {
    const lt = html.indexOf("<", i);
    if (lt < 0) {
      const rest = decode(html.slice(i));
      if (rest) top().childNodes.push(text(rest));
      break;
    }
    if (lt > i) {
      const chunk = decode(html.slice(i, lt));
      if (chunk) top().childNodes.push(text(chunk));
    }
    // A comment, a doctype, or one of Word's <![if]> / <![endif]> bogus
    // comments — all of which a browser drops on the floor.
    if (html.startsWith("<!--", lt)) {
      const end = html.indexOf("-->", lt);
      i = end < 0 ? html.length : end + 3;
      continue;
    }
    if (html.startsWith("<!", lt) || html.startsWith("<?", lt)) {
      const end = html.indexOf(">", lt);
      i = end < 0 ? html.length : end + 1;
      continue;
    }
    const gt = html.indexOf(">", lt);
    if (gt < 0) {
      const rest = decode(html.slice(lt));
      if (rest) top().childNodes.push(text(rest));
      break;
    }
    const raw = html.slice(lt + 1, gt).trim();
    i = gt + 1;
    if (raw.startsWith("/")) {
      const name = raw.slice(1).trim().toUpperCase();
      for (let d = stack.length - 1; d > 0; d--) {
        if (stack[d].nodeName === name) { stack.length = d; break; }
      }
      continue;
    }
    const cut = raw.search(/[\s/]/);
    const name = (cut < 0 ? raw : raw.slice(0, cut)).toUpperCase();
    if (!name) continue;
    const selfClosing = raw.endsWith("/");
    const el = element(name);
    el.attrs = attrs(cut < 0 ? "" : raw.slice(cut));
    while (stack.length > 1) {
      const shut = CLOSES[top().nodeName];
      if (!shut || !shut.has(name)) break;
      stack.pop();
    }
    top().childNodes.push(el);
    if (!selfClosing && !VOID.has(name)) stack.push(el);
    // <script> and <style> hold text, not markup — a browser reads to the
    // matching close tag without parsing what is in between, and Word's
    // stylesheet is full of things that would otherwise look like tags.
    if (name === "SCRIPT" || name === "STYLE") {
      const close = html.toUpperCase().indexOf("</" + name, i);
      const body = html.slice(i, close < 0 ? html.length : close);
      if (body) el.childNodes.push(text(body));
      i = close < 0 ? html.length : close;
    }
  }
  return root;
}

// What each kind of line wears in the reading below. Deliberately not the
// stored form and deliberately not markdown either — "#" heads a NUMBERED item
// here, which is why the headings take "H" and "HH" rather than the "#"/"##" a
// reader would expect from somewhere else.
const HEADS = { bullet: "- ", number: "# ", heading: "H ", subheading: "HH " };

// render reduces the mapped runs to something a Go test table can hold: the
// marks written out, one line per line. It is a READING of the parts, not
// another storage format — how the runs are stored is the app's, and pinned
// in the app's own tests.
export function render(parts) {
  const lines = [];
  let line = { kind: "", runs: [] };
  for (const p of parts) {
    if (p.kind) { line.kind = p.kind; continue; }
    if (p.picture) { line.runs.push(p); continue; }
    if (p.text === undefined) continue;
    const segs = p.text.split("\n");
    segs.forEach((seg, n) => {
      if (n) { lines.push(line); line = { kind: "", runs: [] }; }
      if (seg) line.runs.push({ ...p, text: seg });
    });
  }
  lines.push(line);
  return lines
    .map((l) => {
      const head = HEADS[l.kind] || "";
      const body = l.runs
        .map((r) => {
          // A picture is not text: what the reading shows is that one is here
          // and how it was described, which is all the mapper decides. The
          // bytes and the token it turns into are the caller's business.
          if (r.picture) return "[picture: " + (r.picture.alt || "") + "]";
          let s = r.text;
          if (r.italic) s = "*" + s + "*";
          if (r.bold) s = "**" + s + "**";
          if (r.link) s = "[" + s + "](" + r.link + ")";
          return s;
        })
        .join("");
      return head + body;
    })
    .join("\n");
}

const chunks = [];
for await (const chunk of process.stdin) chunks.push(chunk);
const fixtures = JSON.parse(Buffer.concat(chunks).toString("utf8"));
const out = fixtures.map((f) => {
  const opts = { single: !!f.single, link };
  const got = f.html ? pasteParts(parse(f.html), opts) : plainParts(f.text || "", opts);
  return { name: f.name, read: render(got.parts), remote: got.dropped.remote, tables: got.dropped.tables };
});
process.stdout.write(JSON.stringify(out));
