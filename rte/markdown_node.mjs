// markdown_node: the Markdown codec under plain Node. Cases on stdin, in
// testdata/codec/markdown.json's shape; {"ran": n} on stdout when every case
// agrees, and a non-zero exit listing each mismatch when one does not.
//
// A case with `in` is a stored value: it is read into a document the way the
// editor reads it (toDoc, under the schema the field gets) and written back
// (toStored), and must give `out`; writing `out` back must give `out` again.
// A case with `doc` is a document built here, as the editor would hold it,
// and toStored of it must give `out`.
//
// A case with `atoms` is for a field declaring those of the test atoms
// (testdata/test-atom.js registers them), and runs through the schema and
// codec the editor builds for such a field (rte-field.js's fieldSetup).
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import { makeSchema } from "./static/rte-schema.js";
import { markdownCodec } from "./static/rte-markdown.js";
import { fieldSetup } from "./static/rte-field.js";
import "./testdata/test-atom.js";

// A single-line field keeps bold, italic and links unless they are off, so
// its schema must hold them: makeSchema's own default for single is no marks.
const schemas = { lines: makeSchema(), single: makeSchema({ single: true, marks: true }) };

const LIST = { bullet: "bullet_list", number: "ordered_list" };

// build makes the ProseMirror document a case's `doc` describes.
function build(schema, lines) {
  const { link, bold, italic } = schema.marks;
  const inline = (runs) => (runs || []).filter((r) => r.text).map((r) => {
    const marks = [];
    if (r.href) marks.push(link.create({ href: r.href }));
    if (r.bold) marks.push(bold.create());
    if (r.italic) marks.push(italic.create());
    return schema.text(r.text, marks);
  });
  const nodes = [];
  for (let i = 0; i < lines.length; i++) {
    const kind = lines[i].kind;
    if (LIST[kind]) {
      const items = [];
      for (; i < lines.length && lines[i].kind === kind; i++) {
        items.push(schema.nodes.list_item.create(null, inline(lines[i].runs)));
      }
      i--;
      nodes.push(schema.nodes[LIST[kind]].create(null, items));
    } else {
      nodes.push(schema.nodes[kind].create(null, inline(lines[i].runs)));
    }
  }
  if (!nodes.length) nodes.push(schema.nodes.paragraph.create());
  return schema.nodes.doc.create(null, nodes);
}

function check(fx) {
  let schema = fx.single ? schemas.single : schemas.lines;
  let codec = markdownCodec.withOff(fx.off || []);
  if (fx.atoms) ({ schema, codec } = fieldSetup({ format: "markdown", single: !!fx.single, off: fx.off || [], atoms: fx.atoms }));
  if (fx.doc) {
    const doc = build(schema, fx.doc);
    doc.check();
    const got = codec.toStored(doc);
    return got === fx.out ? null : { got };
  }
  const doc = codec.toDoc(schema, fx.in);
  // check() throws on a document the schema does not allow, which the
  // editor would refuse to draw even when its bytes came out right.
  doc.check();
  const got = codec.toStored(doc);
  const again = codec.toStored(codec.toDoc(schema, got));
  if (got !== fx.out) return { got };
  if (again !== got) return { got, again };
  return null;
}

const chunks = [];
for await (const chunk of process.stdin) chunks.push(chunk);
const cases = JSON.parse(Buffer.concat(chunks).toString("utf8"));

const bad = [];
for (const fx of cases) {
  let res;
  try {
    res = check(fx);
  } catch (e) {
    res = { error: String((e && e.stack) || e) };
  }
  if (res) bad.push({ name: fx.name, in: fx.in, doc: fx.doc, off: fx.off, single: fx.single, want: fx.out, ...res });
}

if (bad.length) {
  process.stderr.write(`${bad.length} of ${cases.length} cases disagree with Go:\n`);
  // Long values are clipped, so a large case's error is still on screen.
  const clip = (k, v) => (typeof v === "string" && v.length > 400 ? `${v.slice(0, 200)}…(${v.length})…${v.slice(-200)}` : v);
  for (const b of bad.slice(0, 30)) process.stderr.write(JSON.stringify(b, clip) + "\n");
  process.exit(1);
}
process.stdout.write(JSON.stringify({ ran: cases.length }));
