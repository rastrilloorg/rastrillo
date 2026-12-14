// The JavaScript twin's half of crypto v2's contract: every section of
// ../testdata/golden-v2.json, which OpenSSL wrote, on every backend.
// v2-vectors.mjs has the checks; this runs them under node --test, once
// with whatever this Node has natively and once with the vendored
// fallback alone, which is what a browser with no native primitive
// runs. The Go tests run it when node is on PATH (js_v2_test.go).
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { selectBackends } from "./pq.mjs";
import { newRun, sections } from "./v2-vectors.mjs";

const golden = JSON.parse(await readFile(
  new URL("../testdata/golden-v2.json", import.meta.url), "utf8"));

// The fixtures come from OpenSSL's SHAKE256, through Node, and not
// from the code under test.
const shake256 = async (data, length) => new Uint8Array(
  createHash("shake256", { outputLength: length }).update(data).digest());

test("every section the file describes has its checks", () => {
  for (const name of Object.keys(golden.sections)) {
    assert.equal(typeof sections[name], "function",
      `golden-v2.json describes ${name}, and nothing here reads it`);
  }
  for (const name of Object.keys(sections)) {
    assert.ok(name in golden.sections && name in golden,
      `${name} is checked here, and the file has no such section`);
  }
});

const nativeParts = [
  ["mlkem", "decapsulateBits", "ML-KEM-1024"],
  ["mldsa", "sign", "ML-DSA-65"],
  ["sha3_256", "digest", "SHA3-256"],
  ["shake256", "digest", { name: "cSHAKE256", outputLength: 256 }],
];

const fallbackAlone = {
  kem: "composed", shake256: "noble", sha3_256: "noble", mlkem: "noble",
  p384Point: "noble", mldsa: "noble", ecdh: "native",
};

for (const [name, options] of [
  ["with this Node's own primitives where it has them", {}],
  ["with the fallback alone", { native: false }],
]) {
  test(name, async (t) => {
    const warnings = [];
    const run = await newRun({
      golden, shake256,
      pq: selectBackends({ ...options, warn: (said) => warnings.push(said) }),
    });
    t.diagnostic("backends: " + JSON.stringify(run.using));
    // A native primitive that fails its known answers is this Node on
    // another draft, which somebody has to hear of.
    assert.deepEqual(warnings, []);
    if (options.native === false) {
      assert.deepEqual(run.using, fallbackAlone);
    } else {
      // What this Node has, the twin must be using.
      for (const [part, operation, algorithm] of nativeParts) {
        if (SubtleCrypto.supports?.(operation, algorithm) === true) {
          assert.equal(run.using[part], "native", part);
        }
      }
    }
    for (const section of new Set(Object.values(sections))) {
      await t.test(section.name, async () => {
        const before = run.failures.length;
        await section(run);
        assert.deepEqual(run.failures.slice(before), []);
      });
    }
  });
}
