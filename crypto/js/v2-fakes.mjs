// v2-fakes.mjs makes browsers that do not exist yet, and browsers that
// are wrong, for pq.test.mjs: a SubtleCrypto with the post-quantum
// algorithms of the WICG "modern algorithms" draft added to the real
// one, each of them right or wrong in a way a test chooses. With them
// is what stands in under Node for a server and for a browser's
// import. It is test support and is not served.
//
// The added algorithms are noble's underneath. That is not a circle:
// what is under test is whether pq.mjs admits a backend for what it
// does, and a backend is told from another only through this
// interface.

import { readFile } from "node:fs/promises";

// onDisk is a fetch and a run for selectBackends under Node, for a
// test that stands in for one of them and wants the other real. fetch
// answers with the fallback file's bytes from the disk, and run runs
// the bytes it is handed, from a data: address. So what a test sees
// run is what pq.mjs chose to run, and not a file found by another
// road. pq.mjs does the same by itself where it is given neither.
export const onDisk = {
  fetch: async (url) => new Response(await readFile(new URL(url))),
  run: (content) => import("data:text/javascript;base64," +
    Buffer.from(content).toString("base64")),
};

const name = (algorithm) =>
  (typeof algorithm === "string" ? algorithm : algorithm.name);

const copy = (value) => value.slice().buffer;

// fakeSubtle returns {subtle, supports} for selectBackends, and points,
// which gathers the P-384 point of every public key and enc that this
// browser is handed, good or bad.
//
//   algorithms   which of "MLKEM1024-P384", "ML-KEM-1024" and
//                "ML-DSA-65" this browser has
//   faults       how it gets them wrong, any of:
//     verifierAlwaysAccepts       verify answers true to everything
//     signsUnderEmptyContext      sign ignores the caller's context
//     decapsulationIgnoresInput   decapsulate answers every ciphertext
//                                 with the secret of the first it saw
//     changedGetsTheSameSecret    a ciphertext that is not the first
//                                 it saw, and that it did not make,
//                                 gets the first one's secret, where
//                                 FIPS 203 answers with another:
//                                 right in every honest use, and with
//                                 no implicit rejection
//     changedIsRefused            the same ciphertexts are an error
//     takesAnyPoint               a malformed P-384 point gets a
//                                 secret, not an error
//     importsAnyPoint             importKey checks nothing of a P-384
//                                 point, so only the twin's check is
//                                 under test
//     encapsulatesTheSame         every encapsulation is the first
//     olderDraft                  keys come out of another derivation
//     noGetPublicKey              it has no getPublicKey at all, as a
//                                 browser before the draft has not
export function fakeSubtle(noble, { algorithms = [], faults = {} } = {}) {
  const real = globalThis.crypto.subtle;
  const fakes = new WeakMap();
  const has = (algorithm) => algorithms.includes(name(algorithm));
  const make = (algorithm, type, material) => {
    const key = Object.freeze({
      type, algorithm: Object.freeze({ name: algorithm }),
    });
    fakes.set(key, { algorithm, type, ...material });
    return key;
  };
  const kemOf = (algorithm) => (algorithm === "MLKEM1024-P384"
    ? noble.ml_kem1024_p384 : noble.ml_kem1024);
  let seeds = 0;
  let firstSecret;
  let firstVerifier;
  let firstCiphertext;
  let firstSent;
  const points = [];
  const handed = (value) => points.push(new Uint8Array(value).slice(-97));
  // What this browser encapsulated itself: with the first ciphertext
  // it is shown, the ones it can take for genuine.
  const made = new Set();
  const spelt = (value) => Array.from(value).join(",");

  function keygen(algorithm, seed) {
    const from = faults.olderDraft === true
      ? seed.map((byte) => byte ^ 0xff) : seed;
    if (algorithm === "ML-DSA-65") return noble.ml_dsa65.keygen(from);
    return kemOf(algorithm).keygen(from);
  }

  const subtle = {
    async importKey(format, data, algorithm, extractable, usages) {
      if (!has(algorithm)) {
        if (format === "raw" && algorithm.namedCurve === "P-384") handed(data);
        try {
          return await real.importKey(format, data, algorithm, extractable,
            usages);
        } catch (error) {
          if (faults.importsAnyPoint !== true || format !== "raw" ||
            data.length !== 97) throw error;
          const pair = await real.generateKey(algorithm, true, ["deriveBits"]);
          return pair.publicKey;
        }
      }
      const bytes = new Uint8Array(data);
      if (format === "raw-seed") {
        if (faults.failsItsFirstSeed === true && seeds++ === 0) {
          throw new DOMException("try again", "OperationError");
        }
        return make(name(algorithm), "private",
          keygen(name(algorithm), bytes));
      }
      if (format === "raw-public") {
        if (name(algorithm) === "MLKEM1024-P384") handed(bytes);
        return make(name(algorithm), "public", { publicKey: bytes.slice() });
      }
      throw new DOMException("no such format", "NotSupportedError");
    },
    async getPublicKey(key, usages) {
      if (faults.noGetPublicKey === true) {
        throw new TypeError("subtle.getPublicKey is not a function");
      }
      const fake = fakes.get(key);
      if (fake === undefined) return real.getPublicKey(key, usages);
      if (faults.givesNoPublicKey === true) return undefined;
      return make(fake.algorithm, "public", { publicKey: fake.publicKey });
    },
    async exportKey(format, key) {
      const fake = fakes.get(key);
      if (fake === undefined) return real.exportKey(format, key);
      if (format !== "raw-public" || fake.type !== "public") {
        throw new DOMException("not exportable", "InvalidAccessError");
      }
      return copy(fake.publicKey);
    },
    async sign(algorithm, key, data) {
      const fake = fakes.get(key);
      if (fake === undefined) return real.sign(algorithm, key, data);
      if (faults.signsWithAnError !== undefined) {
        throw new DOMException("not a context", faults.signsWithAnError);
      }
      const context = faults.signsUnderEmptyContext === true
        ? new Uint8Array(0) : new Uint8Array(algorithm.context);
      return copy(noble.ml_dsa65.sign(new Uint8Array(data), fake.secretKey,
        { context }));
    },
    async verify(algorithm, key, signature, data) {
      const fake = fakes.get(key);
      if (fake === undefined) {
        return real.verify(algorithm, key, signature, data);
      }
      if (faults.verifierAlwaysAccepts === true) return true;
      firstVerifier ??= fake.publicKey;
      const publicKey = faults.verifierKeepsItsFirstKey === true
        ? firstVerifier : fake.publicKey;
      return noble.ml_dsa65.verify(new Uint8Array(signature),
        new Uint8Array(data), publicKey,
        { context: new Uint8Array(algorithm.context) });
    },
    async encapsulateBits(algorithm, key) {
      const fake = fakes.get(key);
      if (fake === undefined) return real.encapsulateBits(algorithm, key);
      let sent = kemOf(fake.algorithm).encapsulate(fake.publicKey);
      if (faults.encapsulatesTheSame === true) {
        firstSent ??= sent;
        sent = firstSent;
      }
      made.add(spelt(sent.cipherText));
      return {
        sharedKey: copy(sent.sharedSecret), ciphertext: copy(sent.cipherText),
      };
    },
    async decapsulateBits(algorithm, key, ciphertext) {
      const fake = fakes.get(key);
      if (fake === undefined) {
        return real.decapsulateBits(algorithm, key, ciphertext);
      }
      const sent = new Uint8Array(ciphertext);
      if (fake.algorithm === "MLKEM1024-P384") handed(sent);
      if (faults.decapsulationIgnoresInput === true &&
        firstSecret !== undefined) {
        return copy(firstSecret);
      }
      firstCiphertext ??= sent.slice();
      const changed = spelt(sent) !== spelt(firstCiphertext) &&
        !made.has(spelt(sent));
      if (changed && faults.changedIsRefused === true) {
        throw new DOMException("changed", "OperationError");
      }
      if (changed && faults.changedGetsTheSameSecret === true) {
        return copy(firstSecret);
      }
      let secret;
      try {
        secret = kemOf(fake.algorithm).decapsulate(sent, fake.secretKey);
      } catch (error) {
        if (faults.takesAnyPoint !== true) throw error;
        secret = new Uint8Array(32);
      }
      firstSecret ??= secret;
      return copy(secret);
    },
  };
  // Everything else is the real SubtleCrypto's.
  for (const method of ["digest", "generateKey", "deriveBits", "deriveKey",
    "encrypt", "decrypt"]) {
    subtle[method] = (...given) => real[method](...given);
  }
  return {
    subtle,
    points,
    // It answers for the three algorithms it may add, and for nothing
    // else, so that a test of a fake is not also a test of whatever
    // this Node happens to have.
    supports: (operation, algorithm) => has(algorithm),
  };
}

// brokenNoble is the fallback gone wrong in one way, for the tests of
// failing closed: fault is one of fakeSubtle's first three.
export function brokenNoble(noble, fault) {
  const broken = { ...noble };
  if (fault === "verifierAlwaysAccepts") {
    broken.ml_dsa65 = { ...noble.ml_dsa65, verify: () => true };
  } else if (fault === "signsUnderEmptyContext") {
    broken.ml_dsa65 = {
      ...noble.ml_dsa65,
      sign: (message, key, options) => noble.ml_dsa65.sign(message, key,
        { ...options, context: new Uint8Array(0) }),
    };
  } else if (fault === "decapsulationIgnoresInput") {
    let first;
    broken.ml_kem1024 = {
      ...noble.ml_kem1024,
      decapsulate: (ciphertext, key) => {
        first ??= noble.ml_kem1024.decapsulate(ciphertext, key);
        return first.slice();
      },
    };
  } else {
    throw new Error("no such fault: " + fault);
  }
  return broken;
}
