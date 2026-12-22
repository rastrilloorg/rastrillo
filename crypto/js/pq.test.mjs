// pq.mjs's own tests: that a backend is admitted for what it does and
// for nothing else, that the module fails closed, and that the
// fallback file agrees with the vectors. The vectors themselves are
// golden-v2.test.mjs's. Run with node --test; the Go tests run it when
// node is on PATH (js_v2_test.go).
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import {
  copyFile, mkdir, mkdtemp, readFile, rm, writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { BackendUnavailable, withBackends } from "./crypto-v2.mjs";
import { kat } from "./pq-kat.mjs";
import {
  NOBLE_SHA256, admitDSA, admitKEM, concat, equal, isPoint, selectBackends,
  unhex,
} from "./pq.mjs";
import { brokenNoble, fakeSubtle, onDisk } from "./v2-fakes.mjs";
import { hex, newRun, sections } from "./v2-vectors.mjs";

const golden = JSON.parse(await readFile(
  new URL("../testdata/golden-v2.json", import.meta.url), "utf8"));
const noble = await import("./vendor/noble-pq-0.7.1.mjs");

const sha256 = (data) => createHash("sha256").update(data).digest("hex");
const shake256 = async (data, length) => new Uint8Array(
  createHash("shake256", { outputLength: length }).update(data).digest());

const context = "example/grant/v2";
const message = new TextEncoder().encode("held to its known answers");

// browser is backends for a browser with these native algorithms, and
// what it warned about and how often it ran the fallback. fallback is
// for a fallback that is wrong: it is what running the file then gives.
function browser(algorithms, faults, fallback) {
  const said = { warnings: [], loads: 0 };
  const { points, ...fake } = fakeSubtle(noble, { algorithms, faults });
  const pq = selectBackends({
    ...fake,
    warn: (warning) => said.warnings.push(warning),
    fetch: onDisk.fetch,
    run: async (content) => {
      said.loads++;
      return fallback ?? onDisk.run(content);
    },
  });
  return { pq, said, points, api: withBackends(pq) };
}

// unavailable requires an attempt to throw BackendUnavailable.
const unavailable = (attempt) => assert.rejects(attempt, BackendUnavailable);

test("the known answers are golden-v2.json's", () => {
  const kem = golden.kem.find((vector) => vector.name === "kem-a");
  const flipped = kem.decapsulate[0];
  const first = unhex(kem.enc);
  first[0] ^= 1;
  assert.equal(flipped.enc, hex(first));
  assert.deepEqual(kat.kem, {
    seed: kem.seed,
    expanded: kem.mlkem_seed + kem.p384_scalar,
    mlkemKeySha256: sha256(unhex(kem.public).subarray(0, 1568)),
    publicSha256: sha256(unhex(kem.public)),
    point: kem.public.slice(2 * 1568),
    enc: kem.enc,
    mlkemSecret: kem.mlkem_shared_secret,
    p384Secret: kem.p384_shared_secret,
    secret: kem.shared_secret,
    flippedSecret: flipped.shared_secret,
  });
  const signed = golden.sign.find((vector) => vector.name === "sign-short");
  const key = golden.keys.sign.find((vector) => vector.name === signed.key);
  assert.deepEqual(kat.dsa, {
    seed: key.seed,
    publicSha256: sha256(unhex(key.public).subarray(2)),
    context: signed.context,
    message: signed.message,
    signature: signed.signature.slice(4),
  });
});

test("a native KEM that is right is admitted and used", async (t) => {
  const { pq, said } = browser(["MLKEM1024-P384"]);
  const run = await newRun({ golden, pq, shake256 });
  assert.equal(run.using.kem, "native");
  assert.deepEqual(said.warnings, []);
  for (const section of [sections.kem, sections.seal, sections.open_refused,
    sections.public_keys_refused, sections.refusal_order]) {
    await t.test(section.name, async () => {
      const before = run.failures.length;
      await section(run);
      assert.deepEqual(run.failures.slice(before), []);
    });
  }
});

test("native parts that are right are admitted and used", async () => {
  const { pq, said, api } = browser(["ML-KEM-1024", "ML-DSA-65"]);
  const using = await pq.report();
  assert.equal(using.kem, "composed");
  assert.equal(using.mlkem, "native");
  assert.equal(using.mldsa, "native");
  assert.deepEqual(said.warnings, []);
  const keypair = await api.generateV2();
  const sealed = await api.sealV2(keypair.boxPub, context, null, message);
  assert.deepEqual(await api.openV2(keypair, context, null, sealed), message);
  const signature = await api.signV2(keypair, context, message);
  assert.equal(await api.verifyV2(keypair.signPub, context, message,
    signature), true);
});

// Section 6's backend negatives, and a few more. Each is a browser
// whose native primitive passes every positive check and is wrong.
const wrongSigners = [
  ["whose verifier always accepts", { verifierAlwaysAccepts: true }],
  ["that signs under an empty context", { signsUnderEmptyContext: true }],
  ["built to an older draft", { olderDraft: true }],
  ["that verifies every key's signatures under its first",
    { verifierKeepsItsFirstKey: true }],
  ["that fails the first time only", { failsItsFirstSeed: true }],
  ["that takes its key and gives no public key", { givesNoPublicKey: true }],
  // It took the key, so it has the algorithm: this is a fault, though
  // the errors are those that a browser without it may give a key.
  ["that takes its key and then fails to sign",
    { signsWithAnError: "SyntaxError" }],
  ["that takes its key and then does not support signing",
    { signsWithAnError: "NotSupportedError" }],
];
const wrongKEMs = [
  ["whose decapsulation ignores its input",
    { decapsulationIgnoresInput: true }],
  // These two are right in every honest use and have no implicit
  // rejection: only a negative known answer tells them from a KEM.
  ["that answers a changed ciphertext with the same secret",
    { changedGetsTheSameSecret: true }],
  ["that refuses a changed ciphertext where it should give another secret",
    { changedIsRefused: true }],
  ["that takes a malformed P-384 point", { takesAnyPoint: true }],
  ["that encapsulates the same thing twice", { encapsulatesTheSame: true }],
  ["built to an older draft", { olderDraft: true }],
];

for (const [what, faults] of wrongSigners) {
  test(`a native signer ${what} is refused, and the fallback signs`,
    async () => {
      const { pq, said, api } = browser(["ML-DSA-65"], faults);
      assert.equal((await pq.report()).mldsa, "noble");
      assert.equal(said.warnings.length, 1, said.warnings.join("\n"));
      assert.match(said.warnings[0], /ML-DSA-65 failed its known answers/);
      const key = await api.signKeyFromSeed(unhex(kat.dsa.seed));
      const signature = await api.signV2(key, context, message);
      assert.equal(await api.verifyV2(key.pub, context, message, signature),
        true);
      assert.equal(await api.verifyV2(key.pub, context + "x", message,
        signature), false);
    });
}

for (const [what, faults] of wrongKEMs) {
  test(`a native KEM ${what} is refused, and the fallback seals`,
    async () => {
      const { pq, said, api } = browser(["MLKEM1024-P384"], faults);
      const using = await pq.report();
      assert.equal(using.kem, "composed");
      assert.equal(using.mlkem, "noble");
      assert.equal(said.warnings.length, 1, said.warnings.join("\n"));
      assert.match(said.warnings[0],
        /MLKEM1024-P384 failed its known answers/);
      const key = await api.boxKeyFromSeed(unhex(kat.kem.seed));
      const sealed = await api.sealV2(key.pub, context, null, message);
      assert.deepEqual(await api.openV2(key, context, null, sealed),
        message);
    });
}

// A native ML-KEM gives its own known answers, which are positive, and
// then fails the whole KEM's negative ones. Every native part goes
// with it.
test("a native ML-KEM that fails the whole KEM's known answers takes " +
  "the browser's other parts with it", async () => {
  const { pq, said, api } = browser(["ML-KEM-1024"],
    { changedGetsTheSameSecret: true });
  const using = await pq.report();
  assert.equal(using.kem, "composed");
  assert.equal(using.mlkem, "noble");
  assert.equal(said.warnings.length, 1, said.warnings.join("\n"));
  assert.match(said.warnings[0], /implicit rejection/);
  const key = await api.boxKeyFromSeed(unhex(kat.kem.seed));
  const sealed = await api.sealV2(key.pub, context, null, message);
  assert.deepEqual(await api.openV2(key, context, null, sealed), message);
});

// A browser from before the draft has no getPublicKey and may still
// take a PKCS#8 key with no public half, as Chromium 151 does. The
// scalar's point then comes from that key's JWK, natively, and nobody
// is warned: it is one way of three, not a fault.
test("without getPublicKey the P-384 point comes from a PKCS#8 key",
  async (t) => {
    const warnings = [];
    const pq = selectBackends({
      subtle: fakeSubtle(noble, { faults: { noGetPublicKey: true } }).subtle,
      supports: null,
      warn: (warning) => warnings.push(warning),
    });
    const run = await newRun({ golden, pq, shake256 });
    assert.equal(run.using.p384Point, "pkcs8");
    assert.deepEqual(warnings, []);
    for (const section of [sections.keys, sections.kem, sections.seal]) {
      await t.test(section.name, async () => {
        const before = run.failures.length;
        await section(run);
        assert.deepEqual(run.failures.slice(before), []);
      });
    }
  });

// Firefox 155 has no SubtleCrypto.supports, and answers a key format or
// a usage it has never heard of with a SyntaxError. That says it lacks
// the algorithm, not that it gets the algorithm wrong.
test("a browser that calls an unknown key format a syntax error is not " +
  "warned about", async () => {
  const real = globalThis.crypto.subtle;
  let refused = 0;
  const subtle = new Proxy(real, {
    get(target, method) {
      if (method !== "importKey") {
        const value = target[method];
        return typeof value === "function" ? value.bind(target) : value;
      }
      return async (format, data, algorithm, ...rest) => {
        if (/^ML/.test(algorithm.name ?? algorithm)) {
          refused++;
          throw new DOMException(
            "An invalid or illegal string was specified", "SyntaxError");
        }
        return target.importKey(format, data, algorithm, ...rest);
      };
    },
  });
  const warnings = [];
  const pq = selectBackends({
    subtle, supports: null, ...onDisk,
    warn: (warning) => warnings.push(warning),
  });
  const { mlkem, mldsa } = await pq.report();
  assert.deepEqual({ mlkem, mldsa }, { mlkem: "noble", mldsa: "noble" });
  assert.ok(refused > 0, "the browser's own were asked for first");
  assert.deepEqual(warnings, []);
});

// The twin's own check comes before every backend. The first fake
// checks nothing itself, so a point the twin missed would show.
for (const [what, algorithms, faults, chosen] of [
  ["that leaves points to the twin", [], { importsAnyPoint: true }, "composed"],
  ["with the whole KEM", ["MLKEM1024-P384"], {}, "native"],
]) {
  test("a browser " + what + " seals, and is handed only points " +
    "that passed", async () => {
    const { pq, said, points, api } = browser(algorithms, faults);
    assert.equal((await pq.report()).kem, chosen);
    assert.deepEqual(said.warnings, []);
    const keypair = await api.generateV2();
    const sealed = await api.sealV2(keypair.boxPub, context, null, message);
    points.length = 0;
    assert.deepEqual(await api.openV2(keypair, context, null, sealed),
      message);
    assert.equal(points.length, 1, "an envelope's point is one it is handed");
    const kem = await pq.kem();
    const key = await kem.keygen(new Uint8Array(32));
    points.length = 0;
    // The point is the last 97 bytes of the key, and of the envelope's
    // encapsulated key, which is 1,665 bytes after two of tag.
    for (const [half, at] of [["x", 2 + 1568 + 1], ["y", 2 + 1664]]) {
      const envelope = sealed.slice();
      envelope[at] ^= 1;
      await assert.rejects(() => api.openV2(keypair, context, null, envelope),
        (error) => error.code === "refused", "an envelope's " + half);
      const pub = keypair.boxPub.slice();
      pub[at] ^= 1;
      await assert.rejects(() => api.sealV2(pub, context, null, message),
        (error) => error.code === "public_key", "a key's " + half);
      // The backend by itself, with nothing of crypto-v2.mjs before it.
      await assert.rejects(() => kem.encapsulate(pub.subarray(2)),
        "the backend, a key's " + half);
      await assert.rejects(
        () => kem.decapsulate(key, envelope.subarray(2, 2 + 1665)),
        "the backend, an enc's " + half);
    }
    assert.deepEqual(points, []);
  });
}

test("isPoint takes the points of P-384 and nothing else", () => {
  const good = unhex(golden.kem[0].public).subarray(1568);
  assert.equal(isPoint(good), true);
  const x = good.subarray(1, 49);
  const p = unhex("f".repeat(63) + "effffffff" + "0".repeat(16) + "f".repeat(8));
  const bad = {
    "another y": concat(good.subarray(0, 96), [good[96] ^ 1]),
    "another x": concat([4, good[1] ^ 1], good.subarray(2)),
    "y of nought, which no point of P-384 has":
      concat([4], x, new Uint8Array(48)),
    "the hybrid form": concat([6 | (good[96] & 1)], good.subarray(1)),
    "the compressed form": concat([2 | (good[96] & 1)], x),
    "both coordinates nought": concat([4], new Uint8Array(96)),
    "x of p": concat([4], p, good.subarray(49)),
    "a byte short": good.subarray(0, 96),
    "a byte long": concat(good, [0]),
    "nothing": new Uint8Array(0),
  };
  assert.equal(p.length, 48);
  for (const [what, point] of Object.entries(bad)) {
    assert.equal(isPoint(point), false, what);
  }
  // The other square root is a point too, and it is p - y.
  const minus = BigInt("0x" + hex(p)) - BigInt("0x" + hex(good.subarray(49)));
  const other = unhex(minus.toString(16).padStart(96, "0"));
  assert.equal(isPoint(concat([4], x, other)), true);
  // The curve has a point at x = 0, and 48 bytes can also spell that x
  // as p. One point has one spelling.
  const root = unhex("c306610fb0ae5a159cf45c06069f22a6c5eb3641c602d42d" +
    "ea2c4b4f75550793406d80d2b91ad54f9048bd487af1ade1");
  assert.equal(isPoint(concat([4], new Uint8Array(48), root)), true);
  assert.equal(isPoint(concat([4], p, root)), false);
  // And a point at y = 1, which 48 bytes can also spell as p + 1.
  const low = unhex("2261b2bf605c22f2f3aef6338719b2c486388ad5240719a5" +
    "257315969ef01ba27f0a104c89704773a81fdabee6ab5c78");
  const one = concat(new Uint8Array(47), [1]);
  const above = unhex("f".repeat(63) + "effffffff" + "0".repeat(15) + "1" +
    "0".repeat(8));
  assert.equal(isPoint(concat([4], low, one)), true);
  assert.equal(isPoint(concat([4], low, above)), false);
});

test("a browser with nothing native is not warned about", async () => {
  const { pq, said } = browser([]);
  assert.deepEqual(await pq.report(), {
    kem: "composed", shake256: "noble", sha3_256: "noble", mlkem: "noble",
    p384Point: "noble", mldsa: "noble", ecdh: "native",
  });
  assert.deepEqual(said.warnings, []);
});

test("what was chosen is kept: the fallback loads once, and admission " +
  "runs once", async () => {
  let keygens = 0;
  const counting = {
    ...noble,
    ml_dsa65: {
      ...noble.ml_dsa65,
      keygen: (seed) => {
        keygens++;
        return noble.ml_dsa65.keygen(seed);
      },
    },
  };
  const { said, api } = browser([], {}, counting);
  const key = await api.signKeyFromSeed(unhex(kat.dsa.seed));
  const admitted = keygens - 1;
  assert.equal(admitted, 1, "admission generates the known key once");
  for (let i = 0; i < 3; i++) {
    const signature = await api.signV2(key, context, message);
    await api.verifyV2(key.pub, context, message, signature);
  }
  await api.boxKeyFromSeed(unhex(kat.kem.seed));
  assert.equal(keygens, 2, "no known answer is asked for a second time");
  assert.equal(said.loads, 1);
});

// Failing closed. With no native primitive and a fallback that is
// wrong, or that cannot be loaded, every call that would need it
// throws, and nothing is signed, verified, sealed or opened.
const signerCalls = (api, key) => [
  () => api.generateV2(),
  () => api.signKeyFromSeed(unhex(kat.dsa.seed)),
  () => api.signV2({ seed: unhex(kat.dsa.seed) }, context, message),
  () => api.verifyV2(key.pub, context, message, key.signature),
  () => api.unmarshalKeypairV2(golden.keypair_json.valid[0].json),
];
const kemCalls = (api, key) => [
  () => api.generateV2(),
  () => api.boxKeyFromSeed(unhex(kat.kem.seed)),
  () => api.sealV2(key.boxPub, context, null, message),
  () => api.openV2({ seed: unhex(kat.kem.seed) }, context, null, key.sealed),
  () => api.unmarshalKeypairV2(golden.keypair_json.valid[0].json),
];

// good is a key, a signature and an envelope from backends that work,
// for the calls above to be made with.
async function good() {
  const api = withBackends(selectBackends({ native: false }));
  const signer = await api.signKeyFromSeed(unhex(kat.dsa.seed));
  const box = await api.boxKeyFromSeed(unhex(kat.kem.seed));
  return {
    pub: signer.pub,
    signature: await api.signV2(signer, context, message),
    boxPub: box.pub,
    sealed: await api.sealV2(box.pub, context, null, message),
  };
}

for (const fault of ["verifierAlwaysAccepts", "signsUnderEmptyContext"]) {
  test(`with a fallback signer that fails (${fault}), every call that ` +
    "signs or verifies throws", async () => {
    const key = await good();
    for (const native of [[], ["ML-DSA-65"]]) {
      const { pq, api } = browser(native, { [fault]: true },
        brokenNoble(noble, fault));
      for (const call of signerCalls(api, key)) await unavailable(call);
      assert.match((await pq.report()).mldsa, /^unavailable: /);
      // Sealing does not sign, and its backend passed.
      const sealed = await api.sealV2(key.boxPub, context, null, message);
      assert.equal(sealed.length, message.length + 1683);
    }
  });
}

test("with a fallback KEM that fails, every call that seals or opens " +
  "throws", async () => {
  const key = await good();
  const fault = "decapsulationIgnoresInput";
  for (const native of [[], ["MLKEM1024-P384"], ["ML-KEM-1024"]]) {
    const { pq, api } = browser(native, { [fault]: true },
      brokenNoble(noble, fault));
    for (const call of kemCalls(api, key)) await unavailable(call);
    assert.match((await pq.report()).kem, /^unavailable: /);
    // No reload of the page mends a KEM that is wrong.
    assert.equal((await pq.kem().catch((error) => error)).reload, false);
    // Verifying does not seal, and its backend passed.
    assert.equal(await api.verifyV2(key.pub, context, message,
      key.signature), true);
  }
});

// The fallback file. pq.mjs fetches it, holds its bytes to
// NOBLE_SHA256, and runs those bytes and nothing else. fetch here
// stands in for a server and run for a browser's import, so this shows
// what the module does with what it is sent. What a real browser does
// with a real server, a real policy and a real blob: address is
// crypto/fallback_browser_test.go's.
const fileAt = new URL("./vendor/noble-pq-0.7.1.mjs", import.meta.url);
const genuine = new Uint8Array(await readFile(fileAt));

// altered is the fallback with one statement more. It does all the file
// does, so nothing but its hash tells it from the file, and it leaves
// a mark if it is ever run.
const altered = concat(genuine, new TextEncoder().encode(
  "\nglobalThis.alteredFallbackRan = true;\n"));
const neverRan = (name) => assert.equal(globalThis.alteredFallbackRan,
  undefined, `${name}: code that is not the fallback's was run`);

const answer = (content, status = 200) => new Response(content, { status });

// served is backends with no native primitive, for a page whose server
// answers the nth request for the fallback with answers(n). seen is
// what was asked for, what each request let the browser's HTTP cache
// do, and the bytes that were run.
function served(answers, options = {}) {
  const seen = { asked: [], cache: [], ran: [] };
  const pq = selectBackends({
    ...fakeSubtle(noble),
    warn: () => assert.fail("nothing here is wrong with the browser"),
    fetch: async (url, init) => {
      seen.asked.push(url);
      seen.cache.push(init?.cache);
      return answers(seen.asked.length);
    },
    run: async (content) => {
      seen.ran.push(content);
      return onDisk.run(content);
    },
    ...options,
  });
  return { pq, seen, api: withBackends(pq) };
}

// ranOnly requires that what was run is these files and no more. It
// does not ask deepEqual, which takes minutes to say how two files of
// this length differ.
function ranOnly(name, seen, ...files) {
  assert.equal(seen.ran.length, files.length,
    `${name}: ${seen.ran.length} files were run`);
  files.forEach((file, at) => assert.ok(equal(seen.ran[at], file),
    `${name}: what was run is not what was to be`));
}

// notRun requires that neither the KEM nor the signer could be had,
// for a reason that says why and is marked, and that nothing was run.
async function notRun(name, { pq, seen, api }, why) {
  for (const choose of [pq.kem, pq.dsa]) {
    await assert.rejects(choose, (error) => {
      assert.ok(error instanceof BackendUnavailable, `${name}: ${error}`);
      assert.match(error.message, why, name);
      assert.equal(error.reload, true, `${name}: the failure is marked`);
      return true;
    });
  }
  const said = await api.backends();
  assert.match(said.kem, /^unavailable: /, name);
  assert.match(said.mldsa, /^unavailable: /, name);
  ranOnly(name, seen);
  neverRan(name);
}

test("NOBLE_SHA256 is the hash of the fallback file", () => {
  assert.equal(NOBLE_SHA256, sha256(genuine));
});

test("the fallback that runs is the bytes that were fetched and held " +
  "to the hash", async () => {
  let reads = 0;
  const { pq, seen, api } = served(() => ({
    ok: true,
    status: 200,
    // A second reading would be of other bytes than were hashed.
    arrayBuffer: async () => (++reads === 1 ? genuine : altered).slice()
      .buffer,
  }));
  assert.deepEqual(await api.backends(), {
    kem: "composed", shake256: "noble", sha3_256: "noble", mlkem: "noble",
    p384Point: "noble", mldsa: "noble", ecdh: "native",
  });
  await pq.kem();
  await pq.dsa();
  assert.deepEqual(seen.asked, [fileAt.href],
    "the file is asked for once, beside pq.mjs");
  assert.deepEqual(seen.cache, ["default"],
    "a first request is one the browser's cache may answer");
  assert.equal(reads, 1);
  ranOnly("the file itself", seen, genuine);
  neverRan("the file itself");
});

const flippedAt = (at) => {
  const changed = genuine.slice();
  changed[at] ^= 1;
  return changed;
};
const notTheFile = {
  "the file with a statement more": altered,
  "the file with its first byte changed": flippedAt(0),
  "the file with its last byte changed": flippedAt(genuine.length - 1),
  "the file cut short": genuine.subarray(0, genuine.length - 1),
  "nothing at all": new Uint8Array(0),
  "a page, as a network's sign-in sends": new TextEncoder().encode(
    "<!doctype html><title>Sign in</title>"),
};

test("what arrives and is not the file is not run", async () => {
  for (const [name, content] of Object.entries(notTheFile)) {
    await notRun(name, served(() => answer(content)),
      /what arrived as the fallback file is not the file this rastrillo/);
  }
});

// The hash is the file's or it is not: one that begins as the file's
// does, or ends as it does, is another hash. SHA-256 gives no two files
// such hashes to try this with, so the browser's digest is stood in
// for, for the fallback file alone.
test("a hash that agrees with the file's only in part is not the file's",
  async () => {
    const wanted = unhex(NOBLE_SHA256);
    const last = wanted.slice();
    last[31] ^= 1;
    const first = wanted.slice();
    first[0] ^= 1;
    const nearly = {
      "all but the last byte": last,
      "all but the first byte": first,
      "the first 31 bytes": wanted.subarray(0, 31),
      "a byte more": concat(wanted, [0]),
      "no bytes": new Uint8Array(0),
    };
    const fake = fakeSubtle(noble);
    for (const [name, hash] of Object.entries(nearly)) {
      const subtle = {
        ...fake.subtle,
        digest: async (algorithm, data) => (data.length === genuine.length
          ? hash.slice().buffer : fake.subtle.digest(algorithm, data)),
      };
      await notRun(name, served(() => answer(genuine), { subtle }),
        /what arrived as the fallback file is not the file this rastrillo/);
    }
  });

test("a file whose hash could not be worked out is not run", async () => {
  const fake = fakeSubtle(noble);
  const subtle = {
    ...fake.subtle,
    digest: async (algorithm, data) => {
      if (data.length === altered.length) throw new Error("no digest");
      return fake.subtle.digest(algorithm, data);
    },
  };
  const { pq, seen } = served(() => answer(altered), { subtle });
  for (const choose of [pq.kem, pq.dsa]) {
    await assert.rejects(choose, (error) => {
      assert.ok(error instanceof BackendUnavailable);
      assert.equal(error.cause.message, "no digest");
      return true;
    });
  }
  ranOnly("a file with no hash", seen);
  neverRan("a file with no hash");
});

// A fallback file that did not load is the one failure the module does
// not keep: it says so, with reload, and the next call asks again. A
// browser's HTTP cache would give that call the answer the first had,
// so after a request that brought no file every later one passes the
// cache by.
const didNotArrive = {
  "a request that failed": [() => {
    throw new Error("offline");
  }, "offline"],
  "an answer of 503": [() => answer(genuine, 503),
    "the server answered 503"],
  "an answer of 404": [() => answer("not found", 404),
    "the server answered 404"],
  "a body that broke off": [() => ({
    ok: true,
    status: 200,
    arrayBuffer: async () => {
      throw new Error("cut off");
    },
  }), "cut off"],
};

for (const [name, [failing, cause]] of Object.entries(didNotArrive)) {
  test(`with ${name}, every call throws and says so, and the next call ` +
    "asks for the file again", async () => {
    const key = await good();
    let online = false;
    const { seen, api } = served(
      () => (online ? answer(genuine) : failing()));
    const calls = [...signerCalls(api, key), ...kemCalls(api, key)];
    for (const call of calls) {
      await assert.rejects(call, (error) => {
        assert.ok(error instanceof BackendUnavailable);
        assert.match(error.message, /the fallback file did not arrive/);
        assert.equal(error.reload, true, "the failure is marked");
        assert.equal(error.cause.message, cause);
        return true;
      });
    }
    assert.ok(seen.asked.length >= calls.length, `${seen.asked.length} ` +
      `requests for ${calls.length} calls: the failure is not kept`);
    ranOnly(name, seen);
    online = true;
    for (const call of calls) await call();
    ranOnly(name, seen, genuine);
    assert.deepEqual(seen.cache, ["default",
      ...seen.asked.slice(1).map(() => "reload")],
    "the first request alone is one the browser's cache may answer");
  });
}

test("after a file that was not the one, the next call asks again, and " +
  "holds what comes to the same hash", async () => {
  const { pq, seen } = served(
    (asking) => answer(asking <= 2 ? altered : genuine));
  for (const asking of [1, 2]) {
    await assert.rejects(pq.dsa, /is not the file this rastrillo/);
    assert.equal(seen.asked.length, asking);
  }
  await pq.dsa();
  await pq.kem();
  assert.equal(seen.asked.length, 3, "what ran is kept, and not asked " +
    "for again");
  assert.deepEqual(seen.cache, ["default", "reload", "reload"],
    "the cache that gave another file is not asked a second time");
  ranOnly("a file sent twice before the right one", seen, genuine);
  neverRan("a file sent twice before the right one");
});

// The bytes were the file's, so the browser's cache has done no wrong
// and may answer again.
test("with an import that fails, every call throws and says what a " +
  "policy has to allow", async () => {
  let allowed = false;
  const { pq, seen } = served(() => answer(genuine), {
    run: async (content) => {
      if (!allowed) throw new TypeError("refused");
      return onDisk.run(content);
    },
  });
  for (const choose of [pq.kem, pq.dsa]) {
    await assert.rejects(choose, (error) => {
      assert.ok(error instanceof BackendUnavailable);
      const source = "'sha256-" + createHash("sha256").update(genuine)
        .digest("base64") + "'";
      assert.ok(error.message.includes("has to allow " + source +
        " in script-src-elem, which crypto.JSV2CSPAllow adds"),
        error.message);
      assert.match(error.message, /in a worker, blob: in its place/);
      assert.match(error.message, /requires Trusted Types/);
      assert.equal(error.reload, true);
      assert.equal(error.cause.message, "refused");
      return true;
    });
  }
  assert.equal(seen.asked.length, 2, "the failure is not kept");
  allowed = true;
  await pq.kem();
  assert.deepEqual(seen.cache, ["default", "default", "default"]);
});

// Under Node the module is given no server: it reads the file beside
// it. So this is a copy of the twin with another file where the
// fallback is, and nothing standing in for anything.
test("under Node the twin holds the file on its own disk to the hash",
  async (t) => {
    const copy = await mkdtemp(join(tmpdir(), "rastrillo-twin-"));
    t.after(() => rm(copy, { recursive: true, force: true }));
    await mkdir(join(copy, "vendor"));
    for (const name of ["pq.mjs", "pq-kat.mjs"]) {
      await copyFile(new URL("./" + name, import.meta.url),
        join(copy, name));
    }
    const fallback = join(copy, "vendor", "noble-pq-0.7.1.mjs");
    await writeFile(fallback, altered);
    const twin = await import(pathToFileURL(join(copy, "pq.mjs")).href);
    const pq = twin.selectBackends({ native: false });
    for (const choose of [pq.kem, pq.dsa]) {
      await assert.rejects(choose, (error) => {
        assert.equal(error.name, "BackendUnavailable");
        assert.match(error.message, /is not the file this rastrillo/);
        return true;
      });
    }
    neverRan("a file altered on the disk");
    await writeFile(fallback, genuine);
    assert.equal((await pq.report()).mldsa, "noble");
    neverRan("the file put back");
  });

// What runs under Node is the bytes that were held to the hash, and not
// the file at its path, which may be another by then. So the file on
// the disk is changed for the altered one after its hash is worked out
// and before anything is run.
test("under Node what runs is the bytes that were hashed, whatever " +
  "the disk holds by then", async (t) => {
  const copy = await mkdtemp(join(tmpdir(), "rastrillo-twin-"));
  t.after(() => rm(copy, { recursive: true, force: true }));
  await mkdir(join(copy, "vendor"));
  for (const name of ["pq.mjs", "pq-kat.mjs"]) {
    await copyFile(new URL("./" + name, import.meta.url), join(copy, name));
  }
  const fallback = join(copy, "vendor", "noble-pq-0.7.1.mjs");
  await writeFile(fallback, genuine);
  const twin = await import(pathToFileURL(join(copy, "pq.mjs")).href);
  let swapped = 0;
  const subtle = new Proxy(globalThis.crypto.subtle, {
    get(real, name) {
      if (name !== "digest") return real[name].bind(real);
      return async (algorithm, data) => {
        const hash = await real.digest(algorithm, data);
        if (data.length === genuine.length) {
          await writeFile(fallback, altered);
          swapped++;
        }
        return hash;
      };
    },
  });
  const pq = twin.selectBackends({ native: false, subtle });
  assert.equal((await pq.report()).mldsa, "noble");
  assert.equal(swapped, 1, "the file was changed once, after its hash");
  neverRan("a file changed on the disk after it was hashed");
  // And the file that is there now is not one a fresh page would run.
  await assert.rejects(twin.selectBackends({ native: false }).dsa,
    /is not the file this rastrillo/);
  neverRan("the changed file, asked for afresh");
});

test("callers that wait together are served by one request, and the " +
  "file is run once", async () => {
  let release;
  const held = new Promise((resolve) => {
    release = resolve;
  });
  const { pq, seen } = served(async () => {
    await held;
    return answer(genuine);
  });
  const waiting = [pq.kem(), pq.dsa(), pq.kem(), pq.dsa()];
  release();
  await Promise.all(waiting);
  assert.equal(seen.asked.length, 1);
  assert.equal(seen.ran.length, 1);
});

test("callers that wait together share a request that fails, and then " +
  "one that does not", async () => {
  let release;
  let held = new Promise((resolve) => {
    release = resolve;
  });
  const { pq, seen } = served(async (asking) => {
    await held;
    return answer(asking === 1 ? altered : genuine);
  });
  const together = () => [pq.kem(), pq.dsa(), pq.kem(), pq.dsa()];
  const failing = together().map((call) => call.catch((error) => error));
  release();
  for (const error of await Promise.all(failing)) {
    assert.ok(error instanceof BackendUnavailable, String(error));
    assert.match(error.message, /is not the file this rastrillo/);
    assert.equal(error.reload, true);
  }
  assert.equal(seen.asked.length, 1, "one request failed for them all");
  ranOnly("a file that was not the one", seen);

  held = new Promise((resolve) => {
    release = resolve;
  });
  const again = together();
  release();
  await Promise.all(again);
  assert.equal(seen.asked.length, 2, "one more request served them all");
  assert.deepEqual(seen.cache, ["default", "reload"]);
  ranOnly("the file, at the second asking", seen, genuine);
  neverRan("callers that waited together twice");
});

test("a rejected P-384 candidate is passed over, and the next 48 " +
  "bytes of the same stream are read", async () => {
  const seed = new Uint8Array(32).fill(0xa5);
  for (const vector of golden.scalar_rejection) {
    const stream = unhex(vector.stream);
    const injected = {
      ...noble,
      shake256: (data, options) => (equal(data, seed)
        ? stream.subarray(0, options.dkLen) : noble.shake256(data, options)),
    };
    const { pq } = browser([], {}, injected);
    const kem = await pq.kem();
    const key = await kem.keygen(seed);
    assert.equal(hex(key.publicKey), vector.public, vector.name);
  }
});

// noble's own hybrid is not what the package seals with, and is in the
// fallback file as a third opinion: OpenSSL wrote the vectors, Go's
// crypto/hpke passes them, and here noble's hybrid is held to them
// directly, and to the whole admission.
test("noble's own MLKEM1024-P384 agrees with the vectors", async () => {
  const hybrid = noble.ml_kem1024_p384;
  for (const vector of golden.keys.box) {
    const made = hybrid.keygen(unhex(vector.seed));
    assert.equal("0201" + hex(made.publicKey), vector.public, vector.name);
  }
  for (const vector of golden.seal) {
    const seed = unhex(golden.keys.box
      .find((key) => key.name === vector.recipient).seed);
    assert.equal(hex(hybrid.decapsulate(unhex(vector.enc), seed)),
      vector.shared_secret, vector.name);
  }
  for (const vector of golden.kem) {
    const seed = unhex(vector.seed);
    const sent = hybrid.encapsulate(unhex(vector.public),
      unhex(vector.ikm_e));
    assert.equal(hex(sent.cipherText), vector.enc, vector.name);
    assert.equal(hex(sent.sharedSecret), vector.shared_secret, vector.name);
    for (const changed of vector.decapsulate) {
      let got;
      try {
        got = hex(hybrid.decapsulate(unhex(changed.enc), seed));
      } catch {
        got = "an error";
      }
      assert.equal(got, changed.error === true ? "an error"
        : changed.shared_secret, `${vector.name}: ${changed.why}`);
    }
  }
});

test("admission passes the fallback's own KEM and signer", async () => {
  const digest = async (data) => unhex(sha256(data));
  const parts = await selectBackends({ native: false });
  assert.equal(await admitKEM(await parts.kem(), digest), "");
  assert.equal(await admitDSA(await parts.dsa(), digest), "");
});

test("concat, equal and unhex", () => {
  assert.deepEqual(concat([1, 2], Uint8Array.of(3), []),
    Uint8Array.of(1, 2, 3));
  assert.equal(equal(Uint8Array.of(1, 2), Uint8Array.of(1, 2)), true);
  assert.equal(equal(Uint8Array.of(1, 2), Uint8Array.of(1, 3)), false);
  assert.equal(equal(Uint8Array.of(1), Uint8Array.of(1, 2)), false);
  assert.deepEqual(unhex("00ff10"), Uint8Array.of(0, 255, 16));
});
