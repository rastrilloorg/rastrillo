// crypto-v2.mjs's tests of what the vectors do not hold: what a key
// object is, when an argument is read, what the module does with a
// caller's mistakes, and the property that no changed envelope or
// signature is taken. Each runs on both backends. The vectors are
// golden-v2.test.mjs's. Run with node --test; the Go tests run it when
// node is on PATH.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import * as standard from "./crypto-v2.mjs";
import { generate, open, seal } from "./crypto.mjs";
import { selectBackends, unhex } from "./pq.mjs";

const { CryptoV2Error, SEAL_OVERHEAD, withBackends } = standard;

const golden = JSON.parse(await readFile(
  new URL("../testdata/golden-v2.json", import.meta.url), "utf8"));

const context = "example/grant/v2";
const text = (value) => new TextEncoder().encode(value);
const message = text("what the vectors do not hold");
const boxSeed = unhex(golden.keys.box[0].seed);
const signSeed = unhex(golden.keys.sign[0].seed);
const exhaustive = process.env.RASTRILLO_CRYPTO_EXHAUSTIVE === "1";

// refused requires an attempt to throw a CryptoV2Error of that code,
// with the package's name at its head.
async function refused(code, attempt, what) {
  await assert.rejects(attempt, (error) => {
    assert.ok(error instanceof CryptoV2Error, `${what}: ${error}`);
    assert.equal(error.code, code, what);
    assert.match(error.message, /^rastrillo\/crypto: /);
    return true;
  }, what);
}

const backendsUnderTest = [
  ["this Node's own primitives", {}],
  ["the fallback alone", { native: false }],
];

for (const [backend, options] of backendsUnderTest) {
  const api = withBackends(selectBackends(options));
  const on = (name, body) => test(`${name} (${backend})`, body);

  on("a key is one kind of key, and a keypair is both", async () => {
    const box = await api.boxKeyFromSeed(boxSeed);
    const signer = await api.signKeyFromSeed(signSeed);
    const sealed = await api.sealV2(box.pub, context, null, message);
    const signature = await api.signV2(signer, context, message);
    for (const none of [null, undefined, {}, 7, "key", []]) {
      await refused("key", () => api.openV2(none, context, null, sealed),
        `openV2 with ${JSON.stringify(none)} for a key`);
      await refused("key", () => api.signV2(none, context, message),
        `signV2 with ${JSON.stringify(none)} for a key`);
    }
    await refused("key", () => api.openV2(signer, context, null, sealed),
      "openV2 with a sign key");
    await refused("key", () => api.signV2(box, context, message),
      "signV2 with a box key");
    const keypair = await api.unmarshalKeypairV2(
      api.marshalKeypairV2({ signSeed, boxSeed }));
    assert.deepEqual(await api.openV2(keypair, context, null, sealed),
      message);
    assert.equal(await api.verifyV2(keypair.signPub, context, message,
      await api.signV2(keypair, context, message)), true);
    assert.equal(await api.verifyV2(signer.pub, context, message,
      signature), true);
    // A seed alone is a key too: openV2 and signV2 say which kind.
    assert.deepEqual(await api.openV2({ seed: boxSeed }, context, null,
      sealed), message);
  });

  // The vectors fix the order of refusal among a context, an AAD, a
  // tag and a length. No vector can hold "no key", which comes before
  // them all, so it is held here.
  on("no key is refused before anything else is looked at", async () => {
    const longAAD = new Uint8Array(65537);
    const otherTag = Uint8Array.of(3, 1);
    for (const none of [null, {}]) {
      await refused("key",
        () => api.openV2(none, "bad context", longAAD, otherTag),
        "openV2 with no key, and everything after it wrong too");
      await refused("key", () => api.signV2(none, "bad context", message),
        "signV2 with no key and a context with a space");
    }
    const box = await api.boxKeyFromSeed(boxSeed);
    await refused("context",
      () => api.openV2(box, "bad context", longAAD, otherTag),
      "openV2 with a key, and everything after it wrong");
  });

  on("a seed is 32 bytes", async () => {
    for (const seed of [new Uint8Array(31), new Uint8Array(33),
      new Uint8Array(0), "seed", null, undefined, Array(32).fill(0)]) {
      await refused("seed", () => api.boxKeyFromSeed(seed), "boxKeyFromSeed");
      await refused("seed", () => api.signKeyFromSeed(seed),
        "signKeyFromSeed");
    }
    await refused("seed", () => api.openV2({ seed: new Uint8Array(5) },
      context, null, new Uint8Array(SEAL_OVERHEAD)), "openV2");
    assert.throws(() => api.marshalKeypairV2(
      { signSeed, boxSeed: new Uint8Array(31) }), { code: "seed" });
    for (const keypair of [null, undefined, {}, { signSeed }, { boxSeed }]) {
      assert.throws(() => api.marshalKeypairV2(keypair), { code: "key" });
    }
  });

  on("generateV2 makes fresh keys that store and load", async () => {
    const first = await api.generateV2();
    const second = await api.generateV2();
    assert.notDeepEqual(first.signSeed, second.signSeed);
    assert.notDeepEqual(first.boxSeed, second.boxSeed);
    assert.notDeepEqual(first.signSeed, first.boxSeed);
    const stored = api.marshalKeypairV2(first);
    assert.equal(stored.length, 164);
    const loaded = await api.unmarshalKeypairV2(stored);
    assert.deepEqual(loaded.signPub, first.signPub);
    assert.deepEqual(loaded.boxPub, first.boxPub);
    assert.equal(api.marshalKeypairV2(loaded), stored);
    const sealed = await api.sealV2(first.boxPub, context, null, message);
    assert.deepEqual(await api.openV2(loaded, context, null, sealed),
      message);
    await refused("refused", () => api.openV2(second, context, null, sealed),
      "another keypair");
  });

  on("a key holds copies of what it was given and gives", async () => {
    const seed = boxSeed.slice();
    const key = await api.boxKeyFromSeed(seed);
    const pub = key.pub.slice();
    seed.fill(0);
    assert.deepEqual(key.seed, boxSeed, "the key kept its own seed");
    key.pub.fill(0);
    const sealed = await api.sealV2(pub, context, null, message);
    assert.deepEqual(await api.openV2(key, context, null, sealed), message);
    assert.deepEqual((await api.boxKeyFromSeed(boxSeed)).pub, pub);
    assert.throws(() => {
      "use strict";
      key.seed = signSeed;
    }, TypeError, "a key object does not change");
  });

  // Every function returns a promise, and a caller may zero a seed, or
  // write the next message into a buffer, before the promise settles.
  // Each array is tried as a Uint8Array and as a Buffer, whose slice
  // is a view of the same memory and not a copy.
  const holders = [
    ["a Uint8Array", (bytes) => new Uint8Array(bytes)],
    ["a Buffer", (bytes) => Buffer.from(bytes)],
  ];

  on("a seed is taken at the call, whatever holds it", async () => {
    const box = await api.boxKeyFromSeed(boxSeed);
    const signer = await api.signKeyFromSeed(signSeed);
    const sealed = await api.sealV2(box.pub, context, null, message);
    const verifies = async (signature) => assert.equal(
      await api.verifyV2(signer.pub, context, message, signature), true);
    for (const [held, holder] of holders) {
      for (const [make, seed, want] of [
        [api.boxKeyFromSeed, boxSeed, box],
        [api.signKeyFromSeed, signSeed, signer],
      ]) {
        const early = holder(seed);
        const pending = make(early);
        early.fill(0);
        const key = await pending;
        assert.deepEqual(key.pub, want.pub,
          `${held} zeroed before the key is made: the key is the seed's`);
        assert.deepEqual(key.seed, seed);
        const late = holder(seed);
        const made = await make(late);
        late.fill(0);
        assert.deepEqual(made.seed, seed,
          `${held} zeroed after the key is made: the key kept its own`);
        assert.equal(Object.getPrototypeOf(made.seed), Uint8Array.prototype,
          "a key's seed is a plain Uint8Array");
      }
      // A key the caller made is loaded when it is first used, and
      // from the seed as it was at that call.
      const seeds = { seed: holder(boxSeed) };
      const opening = api.openV2(seeds, context, null, sealed);
      seeds.seed.fill(0);
      assert.deepEqual(await opening, message, `openV2 with ${held}`);
      const signs = { seed: holder(signSeed) };
      const signing = api.signV2(signs, context, message);
      signs.seed.fill(0);
      await verifies(await signing);
      const pair = { signSeed: holder(signSeed), boxSeed: holder(boxSeed) };
      const both = [api.openV2(pair, context, null, sealed),
        api.signV2(pair, context, message)];
      pair.signSeed.fill(0);
      pair.boxSeed.fill(0);
      assert.deepEqual(await both[0], message, `a keypair of ${held}`);
      await verifies(await both[1]);
    }
  });

  on("what is done to an argument after a call changes nothing",
    async () => {
      const box = await api.boxKeyFromSeed(boxSeed);
      const signer = await api.signKeyFromSeed(signSeed);
      const aad = text("bound, not sealed");
      // after calls with copies of these arrays, and overwrites every
      // copy before the promise it returns is waited for.
      const after = (call, ...arrays) => {
        const pending = call(...arrays);
        for (const array of arrays) array.fill(0xa5);
        return pending;
      };
      for (const [held, holder] of holders) {
        const sealed = await after(
          (pub, bound, plaintext) => api.sealV2(pub, context, bound, plaintext),
          holder(box.pub), holder(aad), holder(message));
        assert.deepEqual(await api.openV2(box, context, aad, sealed), message,
          `sealV2 with ${held} for its key, its AAD and its plaintext`);
        assert.deepEqual(await after(
          (bound, envelope) => api.openV2(box, context, bound, envelope),
          holder(aad), holder(sealed)), message, `openV2 with ${held}`);
        const signature = await after(
          (signed) => api.signV2(signer, context, signed), holder(message));
        assert.equal(await api.verifyV2(signer.pub, context, message,
          signature), true, `signV2 with ${held}`);
        assert.equal(await after(
          (pub, signed, said) => api.verifyV2(pub, context, signed, said),
          holder(signer.pub), holder(message), holder(signature)), true,
        `verifyV2 with ${held}`);
        for (const pub of [box.pub, signer.pub]) {
          assert.deepEqual(await after(api.keyId, holder(pub)),
            await api.keyId(pub), `keyId with ${held}`);
        }
      }
    });

  on("sealV2 seals afresh each time, and openV2 opens it", async () => {
    const key = await api.boxKeyFromSeed(boxSeed);
    const other = await api.boxKeyFromSeed(unhex(golden.keys.box[1].seed));
    const aad = text("bound, not sealed");
    for (const size of [0, 1, 15, 16, 17, 255, 256, 65536]) {
      const plaintext = new Uint8Array(size).fill(size);
      const sealed = await api.sealV2(key.pub, context, aad, plaintext);
      assert.equal(sealed.length, size + SEAL_OVERHEAD);
      assert.deepEqual(await api.openV2(key, context, aad, sealed),
        plaintext);
      assert.notDeepEqual(
        await api.sealV2(key.pub, context, aad, plaintext), sealed);
      await refused("refused",
        () => api.openV2(key, context + "x", aad, sealed), "another context");
      await refused("refused",
        () => api.openV2(key, context, null, sealed), "another AAD");
      await refused("refused",
        () => api.openV2(other, context, aad, sealed), "another key");
    }
    // What may be left out is the same as nothing.
    const bare = await api.sealV2(key.pub, context, undefined, undefined);
    assert.equal(bare.length, SEAL_OVERHEAD);
    assert.deepEqual(await api.openV2(key, context, new Uint8Array(0), bare),
      new Uint8Array(0));
    await assert.rejects(() => api.sealV2(key.pub, context, "aad", message),
      TypeError);
    await assert.rejects(() => api.sealV2(key.pub, context, null, "text"),
      TypeError);
  });

  on("verifyV2 answers false to anything malformed, and never throws",
    async () => {
      const signer = await api.signKeyFromSeed(signSeed);
      const signature = await api.signV2(signer, context, message);
      const junk = [undefined, null, 7, "text", {}, [], new Uint8Array(0),
        new Uint8Array(5000), new ArrayBuffer(8)];
      for (const value of junk) {
        assert.equal(await api.verifyV2(value, context, message, signature),
          false);
        assert.equal(await api.verifyV2(signer.pub, context, message, value),
          false);
        if (typeof value === "string") continue;
        assert.equal(await api.verifyV2(signer.pub, value, message,
          signature), false);
      }
      for (const value of [7, "text", {}, [], new ArrayBuffer(8)]) {
        assert.equal(await api.verifyV2(signer.pub, context, value,
          signature), false);
      }
      // No message is the empty message, as in Go.
      const empty = await api.signV2(signer, context, null);
      assert.equal(await api.verifyV2(signer.pub, context, new Uint8Array(0),
        empty), true);
      assert.equal(await api.verifyV2(signer.pub, context, undefined, empty),
        true);
    });

  // A refused document may hold real seeds, and errors reach logs.
  on("a keypair's errors never quote the document", async () => {
    const valid = golden.keypair_json.valid[0].json;
    const seeds = [valid.slice(20, 84), valid.slice(98, 162)];
    for (const vector of golden.keypair_json.refused) {
      const error = await api.unmarshalKeypairV2(vector.json)
        .catch((caught) => caught);
      assert.equal(error.code, "keypair", vector.why);
      for (const seed of seeds) {
        assert.ok(!error.message.toLowerCase().includes(seed.slice(0, 8)),
          `${vector.why}: the error quotes a seed: ${error.message}`);
      }
    }
    for (const document of [7, null, undefined, {}, [], new ArrayBuffer(8)]) {
      await refused("keypair", () => api.unmarshalKeypairV2(document),
        `a document that is ${JSON.stringify(document)}`);
    }
    const old = '{"sign_priv_d":"01","box_priv_d":"01"}';
    const error = await api.unmarshalKeypairV2(old).catch((caught) => caught);
    assert.equal(error.message,
      "rastrillo/crypto: v1 keypair: use importKeypair in crypto.mjs");
  });

  // A v1 envelope begins with its ephemeral point's 0x04, so openV2
  // calls it unsupported and an app holding both kinds can tell them
  // apart; v1's open refuses a v2 envelope.
  on("a v1 envelope and a v2 one are never taken for each other",
    async () => {
      const key = await api.boxKeyFromSeed(boxSeed);
      const old = await generate();
      const sealedOld = await seal(old.boxPub, "example/grant/v1",
        new Uint8Array(2000));
      await refused("unsupported",
        () => api.openV2(key, "example/grant/v1", null, sealedOld),
        "openV2 of a v1 envelope");
      const sealed = await api.sealV2(key.pub, context, null, message);
      await assert.rejects(() => open(old, context, sealed));
    });

  // The spec's section 7: every specified corruption of a fixed valid
  // object is refused. That is #419's fix as a property: an envelope
  // has one spelling. A plain run takes an even spread;
  // RASTRILLO_CRYPTO_EXHAUSTIVE=1 takes every one.
  on("no changed envelope opens", async () => {
    let tried = 0;
    for (const vector of golden.seal) {
      const key = await api.boxKeyFromSeed(unhex(golden.keys.box
        .find((box) => box.name === vector.recipient).seed));
      const sealed = unhex(vector.sealed);
      const aad = unhex(vector.aad);
      const attempt = async (changed, what) => {
        const want = changed.length >= 2 &&
          (changed[0] !== 2 || changed[1] !== 1) ? "unsupported" : "refused";
        await refused(want, () => api.openV2(key, vector.context, aad,
          changed), `${vector.name}: ${what}`);
        tried++;
      };
      const bits = 8 * sealed.length;
      const step = exhaustive ? 1 : Math.max(1, Math.floor(bits / 150));
      for (let bit = 0; bit < bits; bit += step) {
        const changed = sealed.slice();
        changed[bit >> 3] ^= 1 << (bit & 7);
        await attempt(changed, `bit ${bit} flipped`);
      }
      const cut = exhaustive ? 1 : Math.max(1, Math.floor(sealed.length / 40));
      for (let length = 0; length < sealed.length; length += cut) {
        await attempt(sealed.subarray(0, length), `cut to ${length} bytes`);
      }
      for (const added of exhaustive ? Array(256).keys() : [0, 1, 255]) {
        const longer = new Uint8Array(sealed.length + 1);
        longer.set(sealed);
        longer[sealed.length] = added;
        await attempt(longer, `one byte, ${added}, added`);
      }
    }
    assert.ok(tried > 1000, `${tried} corruptions were tried`);
  });

  on("no changed signature, message or key verifies", async () => {
    let tried = 0;
    for (const vector of golden.sign) {
      const pub = unhex(golden.keys.sign
        .find((key) => key.name === vector.key).public);
      const signed = unhex(vector.message);
      const signature = unhex(vector.signature);
      assert.equal(await api.verifyV2(pub, vector.context, signed,
        signature), true, vector.name);
      for (const [what, value, verify] of [
        ["signature", signature,
          (changed) => api.verifyV2(pub, vector.context, signed, changed)],
        ["message", signed,
          (changed) => api.verifyV2(pub, vector.context, changed, signature)],
        ["key", pub,
          (changed) => api.verifyV2(changed, vector.context, signed,
            signature)],
      ]) {
        const bits = 8 * value.length;
        const step = exhaustive ? 1 : Math.max(1, Math.floor(bits / 40));
        for (let bit = 0; bit < bits; bit += step) {
          const changed = value.slice();
          changed[bit >> 3] ^= 1 << (bit & 7);
          assert.equal(await verify(changed), false,
            `${vector.name}: bit ${bit} of the ${what} flipped`);
          tried++;
        }
      }
      for (const other of [vector.context + "x", vector.context.slice(1),
        "example/other/v2"]) {
        if (other === "") continue;
        assert.equal(await api.verifyV2(pub, other, signed, signature),
          false, `${vector.name}: under ${other}`);
        tried++;
      }
    }
    assert.ok(tried > 400, `${tried} corruptions were tried`);
  });
}

// The module's own exports are the same API over the page's backends.
test("the module's exports seal, open, sign and verify", async () => {
  const keypair = await standard.generateV2();
  const sealed = await standard.sealV2(keypair.boxPub, context, null,
    message);
  assert.deepEqual(await standard.openV2(keypair, context, null, sealed),
    message);
  const signature = await standard.signV2(keypair, context, message);
  assert.equal(await standard.verifyV2(keypair.signPub, context, message,
    signature), true);
  assert.equal((await standard.keyId(keypair.boxPub)).length, 32);
  const using = await standard.backends();
  assert.equal(using.ecdh, "native");
  assert.match(using.kem, /^(native|composed)$/);
  assert.match(using.mldsa, /^(native|noble)$/);
  const key = await standard.boxKeyFromSeed(boxSeed);
  assert.equal(standard.marshalKeypairV2(await standard.unmarshalKeypairV2(
    golden.keypair_json.valid[0].json)), golden.keypair_json.valid[0].json);
  assert.equal(key.pub.length, standard.BOX_PUBLIC_KEY_LENGTH);
  assert.equal((await standard.signKeyFromSeed(signSeed)).pub.length,
    standard.SIGN_PUBLIC_KEY_LENGTH);
  assert.equal(signature.length, standard.SIGNATURE_LENGTH);
  assert.equal(standard.SEED_LENGTH, 32);
});

// A page served over plain http from anywhere but localhost has no
// crypto.subtle. The twin says so, where it would otherwise fail with
// a TypeError from somewhere inside it.
test("a page that is no secure context is told so", async () => {
  const real = Object.getOwnPropertyDescriptor(globalThis, "crypto");
  Object.defineProperty(globalThis, "crypto",
    { value: { getRandomValues: () => assert.fail("nothing is made") },
      configurable: true });
  try {
    const insecure = await import("./crypto-v2.mjs?insecure");
    for (const call of [
      () => insecure.generateV2(),
      () => insecure.boxKeyFromSeed(boxSeed),
      () => insecure.keyId(new Uint8Array(1667)),
      () => insecure.sealV2(new Uint8Array(1667), context, null, message),
      () => insecure.openV2({ seed: boxSeed }, context, null, message),
      () => insecure.signV2({ seed: signSeed }, context, message),
      () => insecure.verifyV2(new Uint8Array(1954), context, message,
        new Uint8Array(3311)),
      () => insecure.backends(),
    ]) {
      await assert.rejects(call, (error) => {
        assert.ok(error instanceof standard.BackendUnavailable);
        assert.match(error.message, /needs https, or localhost/);
        return true;
      });
    }
  } finally {
    Object.defineProperty(globalThis, "crypto", real);
  }
});
