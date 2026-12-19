// wycheproof.mjs runs the vendored fallback against Project
// Wycheproof's ML-KEM-1024 and ML-DSA-65 files. The files cover edge
// cases a library could get wrong while still passing known answers. It
// tests noble-pq-0.7.1.mjs only, and is not served.
//
//   node wycheproof.mjs      (make wycheproof; hub CI, with the bundle)
//
// The three files are pinned where every other input of the vectors is
// pinned: crypto/testdata/golden-v2.json lists them under
// checked_against.pinned, by URL and SHA-256, at the revision Go's own
// tests use. They are fetched once into NOBLE_BUNDLE_CACHE, by default
// .build/noble-bundle in the checkout, and a file whose hash differs is
// refused. It needs the network for files not already cached.
import { createHash } from "node:crypto";
import {
  existsSync, mkdirSync, readFileSync, renameSync, writeFileSync,
} from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { ml_dsa65, ml_kem1024 } from "./noble-pq-0.7.1.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..", "..", "..");
const cache = process.env.NOBLE_BUNDLE_CACHE ||
  join(root, ".build", "noble-bundle");

function fail(message) {
  console.error("wycheproof.mjs: " + message);
  process.exit(1);
}

const unhex = (text) => Uint8Array.from(Buffer.from(text, "hex"));
const hex = (bytes) => Buffer.from(bytes).toString("hex");

// pinned returns a pinned file's JSON, fetching it first if it is not
// cached, and refuses bytes whose SHA-256 differs from the pin.
async function pinned(pins, name) {
  const pin = pins.find((one) => one.file === name);
  if (pin === undefined) fail(`golden-v2.json does not pin ${name}`);
  const path = join(cache, name);
  const right = (bytes) =>
    createHash("sha256").update(bytes).digest("hex") === pin.sha256;
  if (existsSync(path)) {
    const kept = readFileSync(path);
    if (right(kept)) return JSON.parse(kept.toString("utf8"));
  }
  console.log("wycheproof.mjs: fetching " + pin.url);
  let response;
  try {
    response = await fetch(pin.url);
  } catch (error) {
    fail(`could not fetch ${pin.url} (${error.cause?.code ?? error.message})`);
  }
  if (!response.ok) fail(`${pin.url} answered ${response.status}`);
  const bytes = Buffer.from(await response.arrayBuffer());
  if (!right(bytes)) {
    fail(`${pin.url} does not have the pinned SHA-256 ${pin.sha256}: ` +
      "it is not cached, and no test runs against it");
  }
  const partial = path + "." + process.pid + ".partial";
  writeFileSync(partial, bytes);
  renameSync(partial, path);
  return JSON.parse(bytes.toString("utf8"));
}

const failures = [];
let tested = 0;

function check(file, test, right, what) {
  if (!right) failures.push(`${file} tcId ${test.tcId}: ${what}`);
}

// attempt is what a call returns, or undefined where it throws.
function attempt(call) {
  try {
    return call();
  } catch {
    return undefined;
  }
}

// mlkem_1024_test.json: a seed, the encapsulation key it gives, a
// ciphertext and the secret it decapsulates to. A valid case must
// produce both. An invalid case, including a seed or ciphertext of the
// wrong length, must be refused. The valid ones include ciphertexts
// that only implicit rejection answers rightly.
function decapsulationFromSeed(file, group) {
  for (const test of group.tests) {
    tested++;
    const key = attempt(() => ml_kem1024.keygen(unhex(test.seed)));
    const secret = key === undefined ? undefined
      : attempt(() => ml_kem1024.decapsulate(unhex(test.c), key.secretKey));
    if (test.result !== "valid") {
      check(file, test, secret === undefined,
        `${test.comment}: it was not refused`);
      continue;
    }
    check(file, test, key !== undefined &&
      (test.ek === undefined || hex(key.publicKey) === test.ek),
    "the encapsulation key of the seed");
    check(file, test, secret !== undefined && hex(secret) === test.K,
      "the secret of the ciphertext");
    if (key === undefined) continue;
    const sent = ml_kem1024.encapsulate(key.publicKey);
    check(file, test, hex(ml_kem1024.decapsulate(sent.cipherText,
      key.secretKey)) === hex(sent.sharedSecret),
    "decapsulating what it encapsulated");
  }
}

// mlkem_1024_semi_expanded_decaps_test.json: decapsulation alone, with
// a whole decapsulation key supplied, which is what the fallback holds
// for a loaded key. A key of the wrong length, or a key whose hash of
// its own encapsulation key is wrong, must be refused.
function decapsulationFromKey(file, group) {
  for (const test of group.tests) {
    tested++;
    const secret = attempt(() =>
      ml_kem1024.decapsulate(unhex(test.c), unhex(test.dk)));
    if (test.result !== "valid") {
      check(file, test, secret === undefined,
        `${test.comment}: it was not refused`);
      continue;
    }
    check(file, test, secret !== undefined && hex(secret) === test.K,
      `${test.comment}: the secret of the ciphertext`);
  }
}

// mldsa_65_verify_test.json: signatures that must verify and signatures
// that must not: changed, with hints out of order, with a norm out of
// range, of the wrong length, or under a context too long. Throwing is
// refusal: `pq.mjs`'s adapter answers false to it.
function verification(file, group) {
  const publicKey = unhex(group.publicKey);
  for (const test of group.tests) {
    tested++;
    const options = test.ctx === undefined ? {}
      : { context: unhex(test.ctx) };
    const verified = attempt(() => ml_dsa65.verify(unhex(test.sig),
      unhex(test.msg), publicKey, options)) === true;
    check(file, test, verified === (test.result === "valid"),
      `${test.comment}: ` + (verified ? "the signature verified"
        : "the signature did not verify"));
  }
}

const golden = JSON.parse(readFileSync(
  join(root, "crypto", "testdata", "golden-v2.json"), "utf8"));
const pins = golden.checked_against.pinned;
mkdirSync(cache, { recursive: true });

const files = [
  ["wycheproof-mlkem-1024.json", "ML-KEM", decapsulationFromSeed],
  ["wycheproof-mlkem-1024-semi-expanded-decaps.json", "ML-KEM",
    decapsulationFromKey],
  ["wycheproof-mldsa-65-verify.json", "ML-DSA-65", verification],
];
if (pins.length !== files.length) {
  fail(`golden-v2.json pins ${pins.length} files for the fallback's ` +
    `tests, but this script runs ${files.length}`);
}
for (const [name, algorithm, run] of files) {
  const file = await pinned(pins, name);
  if (file.algorithm !== algorithm) {
    fail(`${name} is for ${file.algorithm}, not ${algorithm}`);
  }
  const before = tested;
  for (const group of file.testGroups) {
    if (group.parameterSet !== undefined &&
      group.parameterSet !== "ML-KEM-1024") {
      fail(`${name} has a group for ${group.parameterSet}`);
    }
    run(name, group);
  }
  if (tested - before !== file.numberOfTests) {
    fail(`${name} has ${file.numberOfTests} tests, and ` +
      `${tested - before} were run`);
  }
  console.log(`wycheproof.mjs: ${name}: ${tested - before} tests`);
}
if (failures.length > 0) {
  for (const failure of failures) console.error("  " + failure);
  fail(`${failures.length} of ${tested} tests failed`);
}
console.log(`wycheproof.mjs: the fallback passes all ${tested} tests`);
