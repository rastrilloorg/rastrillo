// The parity page's logic (codec_page.html carries no script of its own, so
// it stays clean under a strict CSP). It runs the browser's HTML codec over
// the fixtures the Go codec is held to and leaves the results for
// codec_ui_test.go to compare: the same bytes in must give the same bytes out
// on both sides, or the editor shows one thing and the server stores another.
//
// The codec is imported dynamically so a module that fails to load is reported
// as the failure it is, instead of a page that never becomes ready.

import { makeSchema } from "../static/rte-schema.js";

// A single-line HTML field keeps bold, italic and links (Go's Field keeps
// marks on Single unless they are Off), so its schema must hold them:
// makeSchema's own default for single is no marks.
const schemas = {
  lines: makeSchema(),
  single: makeSchema({ single: true, marks: true }),
};

async function run() {
  const { htmlCodec, linkOK } = await import("../static/rte-html.js");
  const res = await fetch("/testdata/codec/html.json");
  const fixtures = await res.json();

  // A round trip through the codec as the editor makes it: the field's
  // value read into a document, and the document written back. `again` is
  // the written value read and written once more, which must not drift.
  const roundTrip = (fx) => {
    const schema = fx.single ? schemas.single : schemas.lines;
    const codec = htmlCodec.withOff(fx.off || []);
    const doc = codec.toDoc(schema, fx.in);
    // check() throws on a document the schema does not allow, which the
    // editor would refuse to draw even when its bytes came out right.
    doc.check();
    const got = codec.toStored(doc);
    const again = codec.toStored(codec.toDoc(schema, got));
    return { name: fx.name, got, again };
  };

  // atoms.json's HTML cases, in a field declaring the test atoms
  // (test-atom.js), through the schema and codec the editor itself builds
  // for such a field (rte-field.js's fieldSetup).
  await import("./test-atom.js");
  const { fieldSetup } = await import("../static/rte-field.js");
  const atomFixtures = (await (await fetch("/testdata/codec/atoms.json")).json()).filter((fx) => fx.format === "html");
  window.__atomResults = atomFixtures.map((fx) => {
    try {
      const { schema, codec } = fieldSetup({ format: "html", single: !!fx.single, off: fx.off || [], atoms: ["tag", "card"] });
      const doc = codec.toDoc(schema, fx.in);
      doc.check();
      const got = codec.toStored(doc);
      const again = codec.toStored(codec.toDoc(schema, got));
      return { name: fx.name, got, again };
    } catch (e) {
      return { name: fx.name, error: String((e && e.stack) || e) };
    }
  });

  window.__linkOK = linkOK;
  // __parts stores what a paste of `parts` becomes in an empty field.
  window.__parts = (single, off, parts) => {
    const schema = single ? schemas.single : schemas.lines;
    const codec = htmlCodec.withOff(off);
    const slice = codec.partsToSlice(schema, parts);
    const doc = schema.nodes.doc.create(null, slice.content);
    doc.check();
    return codec.toStored(doc);
  };

  return fixtures.map((fx) => {
    try {
      return roundTrip(fx);
    } catch (e) {
      return { name: fx.name, error: String((e && e.stack) || e) };
    }
  });
}

run().then(
  (results) => { window.__codecResults = results; },
  (e) => { window.__codecError = String((e && e.stack) || e); },
).finally(() => document.body.setAttribute("data-ready", ""));
