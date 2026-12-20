// atom_node: what atom_test.go's TestAtomReservedNamesNode reads, under plain
// Node. It prints {reserved, schemaUses, accepted}: the JS list of names an
// atom may not take, every name the schema itself uses for a node, a group or
// a mark (with an inline and a block atom in it, which are left out), and
// any reserved name that registerAtom or the codec let through (none).
//
// This file lives at the package root, outside the embedded static/, so it
// never ships in the binary.
import { makeSchema } from "./static/rte-schema.js";
import { RESERVED_ATOM_NAMES, atomDefs } from "./static/rte-html.js";
import { registerAtom } from "./static/rte-field.js";

const probe = { attrs: {}, toDOM: () => ["span", 0] };
const uses = new Set();
for (const single of [false, true]) {
  const schema = makeSchema({ single, marks: true, inlineAtoms: { zqinline: probe }, blockAtoms: { zqblock: probe } });
  for (const [name, type] of Object.entries(schema.nodes)) {
    if (!name.startsWith("zq")) uses.add(name);
    for (const g of (type.spec.group || "").split(" ").filter(Boolean)) uses.add(g);
  }
  for (const name of Object.keys(schema.marks)) uses.add(name);
}

const accepted = {};
const refuses = (what, fn) => {
  try {
    fn();
    accepted[what] = "no error";
  } catch {
    // refused, as it should be
  }
};
for (const name of RESERVED_ATOM_NAMES) {
  for (const block of [false, true]) {
    const kind = block ? "block" : "inline";
    refuses(`registerAtom(${name}) as ${kind}`, () => registerAtom(name, { block, spec: { attrs: {} } }));
    refuses(`atomDefs(${name}) as ${kind}`, () => atomDefs({ [name]: { block, attrs: [] } }));
  }
}

process.stdout.write(JSON.stringify({ reserved: [...RESERVED_ATOM_NAMES], schemaUses: [...uses], accepted }));
