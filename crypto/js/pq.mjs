// `pq.mjs`: the post-quantum primitives used by `crypto-v2.mjs`, plus
// the test each must pass before use.
//
// A browser may have a primitive natively, in WebCrypto, or not. Native
// is preferred, one primitive at a time, because pure JavaScript is not
// constant-time. Where a native one is missing, the vendored noble
// file stands in (vendor/RECORD.md says what that is). P-384 ECDH,
// HMAC, SHA-256 and AES-256-GCM are native in every browser and have no
// fallback.
//
//   the whole KEM   WebCrypto "MLKEM1024-P384", or composed here from:
//   ML-KEM-1024     WebCrypto "ML-KEM-1024", or noble's ml_kem1024
//   P-384 point     of a private scalar: getPublicKey, or a PKCS#8
//                   import and a JWK export, or noble's P-384
//   SHAKE256        WebCrypto "cSHAKE256", or noble's
//   SHA3-256        WebCrypto "SHA3-256", or noble's
//   ML-DSA-65       WebCrypto "ML-DSA-65", or noble's ml_dsa65
//
// Finding a primitive does not establish that it is correct. A browser
// may implement an older draft, and positive answers alone would admit
// a verifier that says yes to everything. A KEM and a signer are
// therefore each admitted on known answers from
// `crypto/testdata/golden-v2.json` (`pq-kat.mjs`), including negative
// answers. `admitKEM` and `admitDSA` define the checks. A native
// primitive that fails is left for the fallback, with one warning on
// the console. If the fallback fails too, or cannot be run, kem() and
// dsa() throw BackendUnavailable and nothing is sealed, opened, signed
// or verified by a path that has not passed. The choice, whether it
// passed or failed, is kept for the life of the page. A fallback file
// that did not load is the exception. `BackendUnavailable` describes
// what happens then.
//
// The fallback is not imported from its address. This module fetches
// the file, holds its bytes to the hash below, and runs those bytes:
// selectBackends says how, and what that does and does not show.
//
// All bytes are Uint8Array.
import { kat as hexKAT } from "./pq-kat.mjs";

const NOBLE = "./vendor/noble-pq-0.7.1.mjs";

// NOBLE_SHA256 is the SHA-256 of that file as this rastrillo was built
// with it. The file is run only if what the server sent has this hash:
// selectBackends says how. It is typed here, and checked against the
// bundle three times over: the Go package's tests hold it to the file
// crypto.JSV2 serves, pq.test.mjs to the file beside this one, and
// vendor/build.mjs to the bundle it rebuilds. A file that changes
// without it fails all three.
export const NOBLE_SHA256 =
  "193e9cdeee232b30dd78fad65682c61253e2c10299483069a2224847a89e2f82";

// NOBLE_INTEGRITY is the same hash as a script element and a policy
// write it.
const NOBLE_INTEGRITY =
  "sha256-" + btoa(String.fromCharCode(...unhex(NOBLE_SHA256)));

const HYBRID = "MLKEM1024-P384";
const MLKEM = "ML-KEM-1024";
const MLDSA = "ML-DSA-65";
const ECDH = { name: "ECDH", namedCurve: "P-384" };

// An MLKEM1024-P384 public key and its enc are each an ML-KEM-1024
// part of 1568 bytes and then an uncompressed P-384 point of 97.
const MLKEM_PART = 1568;
const POINT = 97;
const SCALAR = 48;
export const KEM_PUBLIC = MLKEM_PART + POINT;
export const KEM_ENC = MLKEM_PART + POINT;
export const DSA_PUBLIC = 1952;
export const DSA_SIGNATURE = 3309;

const LABEL = new TextEncoder().encode(HYBRID);

// `BackendUnavailable` is thrown by every v2 call that needs a
// primitive when no backend here has passed the checks.
//
// reload is true where the reason is that the fallback file did not
// load: it did not arrive, or what arrived was not the file, or the
// import of it failed, as it does where the page's policy refuses it.
// Those three alone are not kept. The next call asks for the file
// again, and holds what comes to the same hash. Every other failure is
// kept for the life of the page, a hash that could not be worked out
// among them.
export class BackendUnavailable extends Error {
  constructor(what, options = {}) {
    super("rastrillo/crypto: no working backend for " + what, options);
    this.name = "BackendUnavailable";
    this.reload = options.reload === true;
  }
}

// ON_DISK is whether this module was itself loaded from a file:
// address and not from a server. It says how the module came, not what
// is running it. Node loads it so, for the twin's tests and an app's
// own. Node's fetch reads no file: address and its import takes no
// blob: one, so there the fallback is read from the disk beside this
// module and run from a data: address, held to the same hash first. A
// browser that was given this module from a file: address comes this
// way too. It has no node:fs/promises, so it gets no fallback, and
// BackendUnavailable.
const ON_DISK = import.meta.url.startsWith("file:");

// fetchFile asks for the fallback file where this module came from.
// init says what the browser's HTTP cache may answer: selectBackends
// says when it may not. A disk has no such cache.
async function fetchFile(url, init) {
  if (!ON_DISK) return fetch(url, init);
  const { readFile } = await import("node:fs/promises");
  return new Response(await readFile(new URL(url)));
}

// runBytes runs a module from its bytes. In a browser that is from a
// blob: address, which is made for these bytes, names nothing else,
// and is taken back once the import has come to an end, and not
// before: a browser need not have read the bytes until then. The
// vendored file imports nothing and does not ask where it was loaded
// from, so it runs from such an address as it does from its own.
//
// The page's Content-Security-Policy has to allow it, and it can do so
// by the file's hash, which crypto.JSV2CSPAllow, in Go, adds to
// script-src-elem. A browser holds a script to a hash in the policy
// only where the script's element carries that hash, and an import()
// carries none. So in a page loadElement has the address loaded first.
// The import() after it is given the module the browser then has, and
// is how this gets the module's exports.
//
// A worker has no document, so there the import() is alone, and the
// policy the worker's script was served with has to allow blob:.
async function runBytes(content) {
  if (ON_DISK) {
    let text = "";
    for (let at = 0; at < content.length; at += 0x8000) {
      text += String.fromCharCode(...content.subarray(at, at + 0x8000));
    }
    return import("data:text/javascript;base64," + btoa(text));
  }
  const address = URL.createObjectURL(
    new Blob([content], { type: "text/javascript" }));
  try {
    if (globalThis.document !== undefined) await loadElement(address);
    return await import(address);
  } finally {
    URL.revokeObjectURL(address);
  }
}

// loadElement loads a module by a script element that carries the
// vendored file's hash, and takes the element away again. The browser
// holds what is at the address to that hash as well. It then sends the
// element a load or an error event. Neither comes if other code moves
// the element to another document, and the calls that need the fallback
// then wait for good. An element that fails does not say why: the
// browser's console does. Where the page requires Trusted Types,
// setting src throws unless the app's default policy passes the address.
async function loadElement(address) {
  const script = document.createElement("script");
  script.type = "module";
  script.integrity = NOBLE_INTEGRITY;
  try {
    script.src = address;
    await new Promise((resolve, reject) => {
      script.addEventListener("load", resolve);
      script.addEventListener("error", () => reject(
        new Error("the browser did not load the script element")));
      document.documentElement.append(script);
    });
  } finally {
    script.remove();
  }
}

export function unhex(text) {
  const out = new Uint8Array(text.length / 2);
  for (let i = 0; i < out.length; i++) {
    out[i] = parseInt(text.slice(2 * i, 2 * i + 2), 16);
  }
  return out;
}

export function concat(...parts) {
  let length = 0;
  for (const part of parts) length += part.length;
  const out = new Uint8Array(length);
  let at = 0;
  for (const part of parts) {
    out.set(part, at);
    at += part.length;
  }
  return out;
}

// equal compares public values and test answers. It is not for secrets:
// it stops at the first byte that differs.
export function equal(left, right) {
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i++) {
    if (left[i] !== right[i]) return false;
  }
  return true;
}

const bytes = (buffer) => new Uint8Array(buffer);

function flipped(value, at) {
  const out = value.slice();
  out[at] ^= 1;
  return out;
}

const kat = {
  kem: Object.fromEntries(Object.entries(hexKAT.kem)
    .map(([name, value]) => [name, unhex(value)])),
  dsa: {
    seed: unhex(hexKAT.dsa.seed),
    publicSha256: unhex(hexKAT.dsa.publicSha256),
    context: new TextEncoder().encode(hexKAT.dsa.context),
    message: unhex(hexKAT.dsa.message),
    signature: unhex(hexKAT.dsa.signature),
  },
};

// The order n of P-384, big-endian.
const ORDER = unhex("ffffffffffffffffffffffffffffffffffffffffffffffff" +
  "c7634d81f4372ddf581a0db248b0a77aecec196accc52973");

// scalarInRange reports whether 48 big-endian bytes are in [1, n-1].
// The bytes are a private scalar, so it looks at all of them whatever
// they hold: no early exit, and the same work for every value.
function scalarInRange(candidate) {
  let borrow = 0;
  let any = 0;
  for (let i = SCALAR - 1; i >= 0; i--) {
    borrow = ((candidate[i] - ORDER[i] - borrow) >> 8) & 1;
    any |= candidate[i];
  }
  return borrow === 1 && any !== 0;
}

// readSeedStream reads what SHAKE256 gives for a box seed as Go's
// crypto/hpke does: 64 bytes for ML-KEM-1024 (d, then z), then 48-byte
// candidates for the P-384 scalar until one is in [1, n-1]. A candidate
// is rejected less than once in 2^190 seeds, so no real seed shows it;
// the next 48 bytes of the same stream must be read all the same, and
// the vectors have streams made to show that. It returns null when the
// stream ends before a scalar is found. Exported for those tests.
export function readSeedStream(stream) {
  for (let at = 64; at + SCALAR <= stream.length; at += SCALAR) {
    const candidate = stream.subarray(at, at + SCALAR);
    if (scalarInRange(candidate)) {
      return {
        mlkemSeed: stream.subarray(0, 64),
        scalar: candidate,
        rejected: (at - 64) / SCALAR,
      };
    }
  }
  return null;
}

// It starts with four candidates, though the first is rejected for
// less than one seed in 2^190. If all four are, it asks for twice as
// many from the same stream, which begins with the same bytes.
async function expandSeed(shake256, seed) {
  for (let candidates = 4; ; candidates *= 2) {
    const read = readSeedStream(
      await shake256(seed, 64 + SCALAR * candidates));
    if (read !== null) return read;
  }
}

// A P-384 private key as PKCS#8 with no public half: everything of the
// DER but the scalar, which is its last 48 bytes.
const PKCS8_HEAD = unhex("304e020100301006072a8648ce3d020106052b81040022" +
  "04373035020101" + "0430");

function base64url(value) {
  let text = "";
  for (const byte of value) text += String.fromCharCode(byte);
  return btoa(text).replace(/\+/g, "-").replace(/\//g, "_")
    .replace(/=+$/, "");
}

// `coordinate` reads a JWK's x or y as 48 bytes. A JWK should give a
// coordinate at its full length. This function adds missing leading
// zeros, which would otherwise make a public key a byte short, for
// about one key in 128.
function coordinate(text) {
  const binary = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(SCALAR);
  out.set(Uint8Array.from(binary, (character) => character.charCodeAt(0)),
    SCALAR - binary.length);
  return out;
}

// P-384: y^2 = x^3 - 3x + b modulo p, big-endian.
const P = 2n ** 384n - 2n ** 128n - 2n ** 96n + 2n ** 32n - 1n;
const B = BigInt("0x" +
  "b3312fa7e23ee7e4988e056be3f82d19181d9c6efe814112" +
  "0314088f5013875ac656398d8a2ed19d2a85c8edd3ec2aef");

function integer(value) {
  let text = "0x";
  for (const byte of value) text += byte.toString(16).padStart(2, "0");
  return BigInt(text);
}

// isPoint reports whether point is a point of P-384 in the one form an
// envelope or a key may hold: 0x04 and both coordinates. The twin asks
// this itself, so that it refuses what Go refuses by one rule of its
// own. WebCrypto's may be wider: Chromium's and OpenSSL's read the
// compressed and hybrid forms too. A point here is always public, so
// BigInt's timing tells nobody anything.
export function isPoint(point) {
  if (point.length !== POINT || point[0] !== 0x04) return false;
  const x = integer(point.subarray(1, 1 + SCALAR));
  const y = integer(point.subarray(1 + SCALAR));
  return x < P && y < P && (y * y - (x * x - 3n) * x - B) % P === 0n;
}

// importPoint reads a P-384 point for ECDH, once isPoint has passed it.
function importPoint(subtle, point) {
  if (!isPoint(point)) throw new Error("not a P-384 point");
  return subtle.importKey("raw", point, ECDH, false, []);
}

// ecdh is the X coordinate of the shared point, 48 bytes, which is
// what the combiner hashes.
async function ecdh(subtle, privateKey, publicKey) {
  return bytes(await subtle.deriveBits(
    { name: "ECDH", public: publicKey }, privateKey, 8 * SCALAR));
}

// The three ways to a private scalar's public point. Each returns the
// point and a private key that cannot be exported.
const scalarLoaders = {
  getPublicKey: (subtle) => async (scalar) => {
    const key = await subtle.importKey("pkcs8", concat(PKCS8_HEAD, scalar),
      ECDH, false, ["deriveBits"]);
    const publicKey = await subtle.getPublicKey(key, []);
    return { key, point: bytes(await subtle.exportKey("raw", publicKey)) };
  },
  // The private key has to be exportable for its JWK to be read, so it
  // is imported a second time as one that is not.
  pkcs8: (subtle) => async (scalar) => {
    const der = concat(PKCS8_HEAD, scalar);
    const open = await subtle.importKey("pkcs8", der, ECDH, true,
      ["deriveBits"]);
    const jwk = await subtle.exportKey("jwk", open);
    const point = concat([0x04], coordinate(jwk.x), coordinate(jwk.y));
    const key = await subtle.importKey("pkcs8", der, ECDH, false,
      ["deriveBits"]);
    return { key, point };
  },
  noble: (subtle, noble) => async (scalar) => {
    const point = noble.p384PublicKey(scalar);
    const jwk = {
      kty: "EC", crv: "P-384", d: base64url(scalar),
      x: base64url(point.subarray(1, 1 + SCALAR)),
      y: base64url(point.subarray(1 + SCALAR)),
    };
    const key = await subtle.importKey("jwk", jwk, ECDH, false,
      ["deriveBits"]);
    return { key, point };
  },
};

const importSeed = (subtle, seed, algorithm, usage) =>
  subtle.importKey("raw-seed", seed, algorithm, false, [usage]);

// askFor makes the two calls that a browser without algorithm, or from
// before the draft, does not know: see absent. What they give back is
// for the known answers to judge.
async function askFor(subtle, seed, algorithm, usage, publicUsage) {
  const key = await importSeed(subtle, seed, algorithm, usage);
  await subtle.getPublicKey(key, [publicUsage]);
}

const nativeMLKEM = (subtle) => ({
  async keygen(seed) {
    const key = await importSeed(subtle, seed, MLKEM, "decapsulateBits");
    const publicKey = await subtle.getPublicKey(key, ["encapsulateBits"]);
    return {
      key,
      publicKey: bytes(await subtle.exportKey("raw-public", publicKey)),
    };
  },
  async encapsulate(publicKey, randomness) {
    if (randomness !== undefined) {
      throw new Error("native ML-KEM takes no randomness");
    }
    const key = await subtle.importKey("raw-public", publicKey, MLKEM,
      false, ["encapsulateBits"]);
    const sent = await subtle.encapsulateBits(MLKEM, key);
    return {
      ciphertext: bytes(sent.ciphertext), secret: bytes(sent.sharedKey),
    };
  },
  async decapsulate(key, ciphertext) {
    return bytes(await subtle.decapsulateBits(MLKEM, key, ciphertext));
  },
});

const nobleMLKEM = (noble) => ({
  async keygen(seed) {
    const made = noble.ml_kem1024.keygen(seed);
    return { key: made.secretKey, publicKey: made.publicKey };
  },
  async encapsulate(publicKey, randomness) {
    const sent = noble.ml_kem1024.encapsulate(publicKey, randomness);
    return { ciphertext: sent.cipherText, secret: sent.sharedSecret };
  },
  async decapsulate(key, ciphertext) {
    return noble.ml_kem1024.decapsulate(ciphertext, key);
  },
});

// `composedKEM` builds MLKEM1024-P384 the way Go's `crypto/hpke` builds
// it, from these parts: {subtle, shake256, sha3_256, mlkem,
// loadScalar}. The hybrid is composed here, while noble's own hybrid is
// used only in tests, for two reasons. P-384 ECDH has to be WebCrypto's
// in every browser, and noble's hybrid throws on a rejected scalar
// candidate where Go reads on.
function composedKEM(parts) {
  const { subtle } = parts;
  // The combiner of draft-irtf-cfrg-concrete-hybrid-kems: both secrets,
  // the P-384 ciphertext and public key, and the label.
  const combine = (mlkemSecret, p384Secret, sentPoint, keyPoint) =>
    parts.sha3_256(concat(mlkemSecret, p384Secret, sentPoint, keyPoint,
      LABEL));
  return {
    async keygen(seed) {
      const expanded = await expandSeed(parts.shake256, seed);
      const mlkem = await parts.mlkem.keygen(expanded.mlkemSeed);
      const p384 = await parts.loadScalar(expanded.scalar);
      return {
        publicKey: concat(mlkem.publicKey, p384.point),
        mlkem: mlkem.key, p384: p384.key, point: p384.point,
      };
    },
    // randomness is for tests that reproduce a vector's enc: 32 bytes
    // for ML-KEM, then the ephemeral P-384 scalar, as Go's
    // derandomised encapsulation reads it. Without it the ephemeral
    // key is the browser's own, and never leaves it.
    async encapsulate(publicKey, randomness) {
      const keyPoint = publicKey.subarray(MLKEM_PART);
      const recipient = await importPoint(subtle, keyPoint);
      let ephemeral;
      if (randomness === undefined) {
        const pair = await subtle.generateKey(ECDH, false, ["deriveBits"]);
        ephemeral = {
          key: pair.privateKey,
          point: bytes(await subtle.exportKey("raw", pair.publicKey)),
        };
      } else {
        ephemeral = await parts.loadScalar(randomness.subarray(32));
      }
      const sent = await parts.mlkem.encapsulate(
        publicKey.subarray(0, MLKEM_PART), randomness?.subarray(0, 32));
      const p384Secret = await ecdh(subtle, ephemeral.key, recipient);
      return {
        enc: concat(sent.ciphertext, ephemeral.point),
        secret: await combine(sent.secret, p384Secret, ephemeral.point,
          keyPoint),
      };
    },
    // A changed ML-KEM half is not an error: FIPS 203 answers it with
    // another secret. A P-384 half that is not an uncompressed point on
    // the curve is an error.
    async decapsulate(key, enc) {
      if (enc.length !== KEM_ENC) throw new Error("enc is not 1665 bytes");
      const sentPoint = enc.subarray(MLKEM_PART);
      const sender = await importPoint(subtle, sentPoint);
      const mlkemSecret = await parts.mlkem.decapsulate(key.mlkem,
        enc.subarray(0, MLKEM_PART));
      const p384Secret = await ecdh(subtle, key.p384, sender);
      return combine(mlkemSecret, p384Secret, sentPoint, key.point);
    },
  };
}

// The whole KEM from the browser, where it has one.
const nativeKEM = (subtle) => ({
  async keygen(seed) {
    const key = await importSeed(subtle, seed, HYBRID, "decapsulateBits");
    const publicKey = await subtle.getPublicKey(key, ["encapsulateBits"]);
    return {
      key,
      publicKey: bytes(await subtle.exportKey("raw-public", publicKey)),
    };
  },
  async encapsulate(publicKey, randomness) {
    if (randomness !== undefined) {
      throw new Error("a native KEM takes no randomness");
    }
    const key = await subtle.importKey("raw-public", publicKey, HYBRID,
      false, ["encapsulateBits"]);
    const sent = await subtle.encapsulateBits(HYBRID, key);
    return { enc: bytes(sent.ciphertext), secret: bytes(sent.sharedKey) };
  },
  async decapsulate(key, enc) {
    return bytes(await subtle.decapsulateBits(HYBRID, key.key, enc));
  },
});

// checked is an admitted native KEM behind the same rule: isPoint
// passes the P-384 half of every public key and enc before it. It goes
// on after admission, so that admission still judges the browser and
// not this.
const checked = (kem) => {
  const hold = (value) => {
    if (value.length !== KEM_ENC || !isPoint(value.subarray(MLKEM_PART))) {
      throw new Error("not a P-384 point");
    }
  };
  return {
    ...kem,
    async encapsulate(publicKey, randomness) {
      hold(publicKey);
      return kem.encapsulate(publicKey, randomness);
    },
    async decapsulate(key, enc) {
      hold(enc);
      return kem.decapsulate(key, enc);
    },
  };
};

// The noble path signs with hedged randomness by default.
// `deterministic` is for tests that reproduce a vector's signature, and
// nothing else asks for it.
const nobleDSA = (noble) => ({
  async keygen(seed) {
    const made = noble.ml_dsa65.keygen(seed);
    return { key: made.secretKey, publicKey: made.publicKey };
  },
  async sign(key, context, message, deterministic) {
    const options = deterministic === true
      ? { context, extraEntropy: false } : { context };
    return noble.ml_dsa65.sign(message, key.key, options);
  },
  async verify(publicKey, context, message, signature) {
    try {
      return noble.ml_dsa65.verify(signature, message, publicKey,
        { context }) === true;
    } catch {
      return false;
    }
  },
});

const nativeDSA = (subtle) => ({
  async keygen(seed) {
    const key = await importSeed(subtle, seed, MLDSA, "sign");
    const publicKey = await subtle.getPublicKey(key, ["verify"]);
    return {
      key,
      publicKey: bytes(await subtle.exportKey("raw-public", publicKey)),
    };
  },
  async sign(key, context, message, deterministic) {
    if (deterministic === true) {
      throw new Error("native ML-DSA does not sign deterministically");
    }
    return bytes(await subtle.sign({ name: MLDSA, context }, key.key,
      message));
  },
  async verify(publicKey, context, message, signature) {
    try {
      const key = await subtle.importKey("raw-public", publicKey, MLDSA,
        false, ["verify"]);
      return await subtle.verify({ name: MLDSA, context }, key, signature,
        message) === true;
    } catch {
      return false;
    }
  },
});

async function refuses(attempt) {
  try {
    await attempt();
  } catch {
    return true;
  }
  return false;
}

// `malformedPoints` returns encodings in place of `enc`'s P-384 point
// that must be rejected: points off the curve, compressed and hybrid
// forms, and the identity. Two are shorter than a point, for a reader
// that would trust the first byte to determine the encoding's length.
function malformedPoints(enc) {
  const head = enc.subarray(0, MLKEM_PART);
  const point = enc.subarray(MLKEM_PART);
  const parity = point[POINT - 1] & 1;
  const withPrefix = (prefix) => concat([prefix], point.subarray(1));
  const points = [
    withPrefix(0x05),
    flipped(point, SCALAR),
    flipped(point, POINT - 1),
    withPrefix(0x02 | parity),
    withPrefix(0x06 | parity),
    new Uint8Array(POINT),
    concat([0x04], new Uint8Array(POINT - 1)),
    concat([0x02 | parity], point.subarray(1, 1 + SCALAR)),
    new Uint8Array(1),
  ];
  return points.map((malformed) => concat(head, malformed));
}

// `admitKEM` returns "" for a KEM that may be used, and the row it
// failed for one that gave a wrong answer. An error the KEM throws
// where it should have answered is passed on, and the caller counts it
// as a failure. Every row is needed. Without the third, a KEM that
// answers a changed ciphertext with an error or with the same secret
// would pass. Without the fourth, a KEM that accepts a point off the
// curve would pass.
export async function admitKEM(kem, sha256) {
  const known = kat.kem;
  const key = await kem.keygen(known.seed);
  if (!equal(await sha256(key.publicKey), known.publicSha256)) {
    return "the public key of the known seed";
  }
  if (!equal(await kem.decapsulate(key, known.enc), known.secret)) {
    return "the secret of the known enc";
  }
  const other = await kem.decapsulate(key, flipped(known.enc, 0));
  if (!equal(other, known.flippedSecret)) {
    return "implicit rejection: the other secret of a changed ciphertext";
  }
  for (const enc of malformedPoints(known.enc)) {
    if (!await refuses(() => kem.decapsulate(key, enc))) {
      return "refusing a malformed P-384 point";
    }
  }
  const sent = await kem.encapsulate(key.publicKey);
  const again = await kem.encapsulate(key.publicKey);
  if (sent.enc.length !== KEM_ENC || sent.secret.length !== 32 ||
    equal(sent.enc, again.enc) || equal(sent.secret, again.secret)) {
    return "encapsulating afresh each time";
  }
  if (!equal(await kem.decapsulate(key, sent.enc), sent.secret)) {
    return "decapsulating what it encapsulated";
  }
  return "";
}

// admitDSA is admitKEM for a signer. The rows that must be refused are
// for a verifier that says yes to everything, and for one that goes on
// using a key it was given before. The last is for a signer that signs
// under another context than the caller's.
export async function admitDSA(dsa, sha256) {
  const known = kat.dsa;
  const key = await dsa.keygen(known.seed);
  if (key.publicKey.length !== DSA_PUBLIC ||
    !equal(await sha256(key.publicKey), known.publicSha256)) {
    return "the public key of the known seed";
  }
  const verify = (context, message, signature) =>
    dsa.verify(key.publicKey, context, message, signature);
  const { context, message, signature } = known;
  if (await verify(context, message, signature) !== true) {
    return "verifying the known signature";
  }
  if (await verify(flipped(context, 0), message, signature) !== false) {
    return "refusing the known signature under another context";
  }
  if (await verify(context, message, flipped(signature, 100)) !== false ||
    await verify(context, flipped(message, 0), signature) !== false) {
    return "refusing a changed signature and a changed message";
  }
  // Any bytes of the right length are some public key.
  if (await dsa.verify(flipped(key.publicKey, 100), context, message,
    signature) !== false) {
    return "refusing the known signature under another key";
  }
  const fresh = await dsa.sign(key, context, message);
  if (fresh.length !== DSA_SIGNATURE ||
    await verify(context, message, fresh) !== true) {
    return "verifying what it signed, under the context it signed with";
  }
  return "";
}

// A browser that does not have a candidate at all says so the first
// time it is asked for anything: with a NotSupportedError, or with a
// TypeError, or Firefox's SyntaxError, from a method, a key format or a
// usage it has never heard of. That is no fault, and gets no warning.
// The same error from a candidate that has begun to answer is one.
function absent(error) {
  return error instanceof TypeError ||
    error?.name === "NotSupportedError" || error?.name === "SyntaxError";
}

// tried turns a check's thrown error into the reason it failed, so
// that a candidate which throws half way through its known answers is
// refused like one that answers wrong, and the next is tried.
async function tried(check) {
  try {
    return await check();
  } catch (error) {
    return "an error: " + (error?.message ?? error);
  }
}

// selectBackends decides, once, what a page seals and signs with. Its
// options are for tests and diagnostics:
//
//   native: false   never use a native post-quantum primitive
//   subtle          a SubtleCrypto in the place of crypto.subtle
//   supports        SubtleCrypto.supports, or a stand-in; null for none
//   fetch           what fetches the vendored noble file, as fetch
//                   does: an address, and { cache }
//   run             what runs a module from its bytes
//   warn            console.warn, or a stand-in
export function selectBackends(options = {}) {
  const subtle = options.subtle ?? globalThis.crypto?.subtle;
  const supports = options.supports !== undefined ? options.supports
    : globalThis.SubtleCrypto?.supports?.bind(globalThis.SubtleCrypto);
  const useNative = options.native !== false;
  const get = options.fetch ?? fetchFile;
  const run = options.run ?? runBytes;
  const warn = options.warn ?? ((message) => console.warn(message));
  const using = {};
  const sha256 = async (data) => bytes(await subtle.digest("SHA-256", data));

  // Detection is SubtleCrypto.supports where the browser has it. Where
  // it has not, or cannot say, the candidate is tried and its known
  // answers decide.
  function has(operation, algorithm) {
    if (!useNative) return false;
    if (typeof supports !== "function") return true;
    try {
      return supports(operation, algorithm) !== false;
    } catch {
      return true;
    }
  }

  // The fallback that runs is, byte for byte, the file this rastrillo
  // was built with. It is fetched from beside this module, as bytes,
  // and those bytes are run only if their SHA-256 is NOBLE_SHA256, and
  // then it is they that run and not the address they came from. So
  // nothing between the server's disk and this call can put other code
  // in the fallback's place: not a server that sends another file, not
  // an import map that names another address, not a module the page
  // loaded from that address before.
  //
  // That is all it shows. This module, the page that imported it and
  // the page's other scripts are trusted as they were served: whoever
  // can change those can change this check.
  //
  // Three things keep what a browser was sent, and they are not one.
  // The module map keeps a module by its address, and this never asks
  // it for the file's. loading and once, below, keep what this page
  // made of the file, and let go of a file that did not load. The
  // browser's HTTP cache keeps the server's answer, for as long as the
  // server said it might, and would give a second request the answer
  // the first had. So the first request leaves the cache to answer,
  // which is what a file that does not change is cached for. After a
  // request that brought no file, or another file, every later one
  // made here passes the cache by. What the server then sends may
  // take the place of what the cache held, where the rules of caching
  // let it be kept: an answer sent as no-store is not. The first call
  // can still fail on an answer the cache already had, and it is the
  // next call that asks the server. Another selectBackends begins
  // again with the cache. An import that failed had the right bytes,
  // and changes nothing.
  const file = new URL(NOBLE, import.meta.url).href;
  const wanted = unhex(NOBLE_SHA256);
  const notLoaded = (why, cause) => new BackendUnavailable(
    "this page: " + why + ". The next call asks for the file again",
    { cause, reload: true });
  let cache = "default";

  async function verified() {
    let content;
    try {
      const response = await get(file, { cache });
      if (response.ok !== true) {
        throw new Error("the server answered " + response.status);
      }
      content = bytes(await response.arrayBuffer());
    } catch (error) {
      cache = "reload";
      throw notLoaded("the fallback file did not arrive", error);
    }
    if (!equal(await sha256(content), wanted)) {
      cache = "reload";
      throw notLoaded("what arrived as the fallback file is not the " +
        "file this rastrillo was built with, and was not run");
    }
    // What failed here is the import, and why is the browser's to
    // know. A policy refuses before anything runs. A module that
    // throws as it runs fails here too, having begun, so this does
    // not say that nothing ran: only that the bytes were the file's
    // and that there is no fallback to use.
    try {
      return await run(content);
    } catch (error) {
      throw notLoaded("the fallback file arrived whole, and the import " +
        "of it failed. If the page's Content-Security-Policy refused " +
        "it, the policy has to allow '" + NOBLE_INTEGRITY + "' in " +
        "script-src-elem, which crypto.JSV2CSPAllow adds, or, in a " +
        "worker, blob: in its place. One that requires Trusted Types " +
        "has to pass the file's blob: address as well", error);
    }
  }

  // One fetch serves every caller that is waiting. A fallback that did
  // not load is not kept here, and is marked for once below.
  let loading;
  function noble() {
    loading ??= verified().catch((error) => {
      loading = undefined;
      throw error;
    });
    return loading;
  }

  // passes runs a native candidate's known answers: check gives "" or
  // the reason it failed. first asks for the least that shows whether
  // the browser has the candidate, and only there is an error taken to
  // say that it has not: see absent. A candidate the browser has and
  // gets wrong is warned about, and since what is chosen is kept, once.
  async function passes(what, first, check) {
    let asked = true;
    const failed = await tried(async () => {
      try {
        await first();
      } catch (error) {
        asked = !absent(error);
        throw error;
      }
      return check();
    });
    if (!asked) return false;
    if (failed === "") return true;
    warn("rastrillo/crypto: this browser's " + what + " failed its " +
      "known answers (" + failed + ") and is not used. The next " +
      "backend is tried.");
    return false;
  }

  // The known answers of each part by itself. They are positive only:
  // the whole KEM that the parts make is what admitKEM then holds to
  // the negative ones.
  const known = kat.kem;
  const answer = (right) => (right ? "" : "a known answer");
  const combined = concat(known.mlkemSecret, known.p384Secret,
    known.enc.subarray(MLKEM_PART), known.point, LABEL);
  const shakeAnswers = async (shake256) => answer(equal(
    await shake256(known.seed, known.expanded.length), known.expanded));
  const sha3Answers = async (sha3_256) =>
    answer(equal(await sha3_256(combined), known.secret));
  const mlkemAnswers = async (mlkem) => {
    const key = await mlkem.keygen(known.expanded.subarray(0, 64));
    return answer(
      equal(await sha256(key.publicKey), known.mlkemKeySha256) &&
      equal(await mlkem.decapsulate(key.key,
        known.enc.subarray(0, MLKEM_PART)), known.mlkemSecret));
  };
  const scalarAnswers = async (loadScalar) => {
    const loaded = await loadScalar(known.expanded.subarray(64));
    const sender = await importPoint(subtle, known.enc.subarray(MLKEM_PART));
    return answer(equal(loaded.point, known.point) &&
      equal(await ecdh(subtle, loaded.key, sender), known.p384Secret));
  };

  // The draft has called cSHAKE's length outputLength and, before
  // that, length. A dictionary ignores the member it does not know.
  const shakeParams = (length) =>
    ({ name: "cSHAKE256", outputLength: 8 * length, length: 8 * length });
  const nativeShake = async (data, length) =>
    bytes(await subtle.digest(shakeParams(length), data));
  const nativeSHA3 = async (data) =>
    bytes(await subtle.digest("SHA3-256", data));

  // chooseParts chooses each part of the composed KEM: the native one
  // where the browser has it and it gives its known answers, else
  // noble's, which has to give them too. names is what was chosen.
  async function chooseParts(native) {
    const names = {};
    const parts = { subtle };
    const fallback = async (name, what, check, make) => {
      const made = make(await noble());
      const failed = await tried(() => check(made));
      if (failed !== "") {
        throw new BackendUnavailable(what + ": the fallback failed its " +
          "known answers (" + failed + ")");
      }
      names[name] = "noble";
      return made;
    };
    const choose = async (name, what, supported, first, check, made,
      make) => {
      if (native && supported &&
        await passes(what, first, () => check(made))) {
        names[name] = "native";
        return made;
      }
      return fallback(name, what, check, make);
    };
    parts.shake256 = await choose("shake256", "SHAKE256",
      has("digest", shakeParams(32)), () => nativeShake(known.seed, 32),
      shakeAnswers, nativeShake,
      (lib) => async (data, length) => lib.shake256(data, { dkLen: length }));
    parts.sha3_256 = await choose("sha3_256", "SHA3-256",
      has("digest", "SHA3-256"), () => nativeSHA3(known.seed),
      sha3Answers, nativeSHA3,
      (lib) => async (data) => lib.sha3_256(data));
    parts.mlkem = await choose("mlkem", MLKEM, has("decapsulateBits", MLKEM),
      () => askFor(subtle, known.expanded.subarray(0, 64), MLKEM,
        "decapsulateBits", "encapsulateBits"), mlkemAnswers,
      nativeMLKEM(subtle), nobleMLKEM);
    // Neither native way is warned about: a browser may have no
    // getPublicKey, or refuse a PKCS#8 key with no public half, as
    // Safari has, and both only mean that the next way is taken.
    for (const way of native ? ["getPublicKey", "pkcs8"] : []) {
      const loadScalar = scalarLoaders[way](subtle);
      if (has("importKey", ECDH) &&
        await tried(() => scalarAnswers(loadScalar)) === "") {
        parts.loadScalar = loadScalar;
        names.p384Point = way;
        break;
      }
    }
    parts.loadScalar ??= await fallback("p384Point", "P-384 public key",
      scalarAnswers, (lib) => scalarLoaders.noble(subtle, lib));
    return { parts, names };
  }

  async function chooseKEM() {
    if (has("decapsulateBits", HYBRID)) {
      const kem = nativeKEM(subtle);
      if (await passes(HYBRID,
        () => askFor(subtle, kat.kem.seed, HYBRID, "decapsulateBits",
          "encapsulateBits"),
        () => admitKEM(kem, sha256))) {
        using.kem = "native";
        return checked(kem);
      }
    }
    let chosen = await chooseParts(useNative);
    let kem = composedKEM(chosen.parts);
    let failed = await tried(() => admitKEM(kem, sha256));
    const someNative = Object.values(chosen.names)
      .some((name) => name !== "noble");
    if (failed !== "" && someNative) {
      warn("rastrillo/crypto: with this browser's own primitives the " +
        "KEM failed its known answers (" + failed + "). They are not " +
        "used. The fallback is tried.");
      chosen = await chooseParts(false);
      kem = composedKEM(chosen.parts);
      failed = await tried(() => admitKEM(kem, sha256));
    }
    if (failed !== "") {
      throw new BackendUnavailable(HYBRID + ": it failed its known " +
        "answers (" + failed + ")");
    }
    Object.assign(using, { kem: "composed", ...chosen.names });
    return kem;
  }

  async function chooseDSA() {
    if (has("sign", MLDSA)) {
      const dsa = nativeDSA(subtle);
      if (await passes(MLDSA,
        () => askFor(subtle, kat.dsa.seed, MLDSA, "sign", "verify"),
        () => admitDSA(dsa, sha256))) {
        using.mldsa = "native";
        return dsa;
      }
    }
    const dsa = nobleDSA(await noble());
    const failed = await tried(() => admitDSA(dsa, sha256));
    if (failed !== "") {
      throw new BackendUnavailable(MLDSA + ": the fallback failed its " +
        "known answers (" + failed + ")");
    }
    using.mldsa = "noble";
    return dsa;
  }

  // once keeps what a choice came to, pass or fail, for the life of
  // the page. The one failure it does not keep is a fallback file that
  // did not load, which is marked. A hash that could not be worked out
  // is not marked, and is kept.
  function once(choose) {
    let chosen;
    return () => {
      chosen ??= choose().catch((error) => {
        const failure = error instanceof BackendUnavailable ? error
          : new BackendUnavailable("this browser", { cause: error });
        if (failure.reload) chosen = undefined;
        throw failure;
      });
      return chosen;
    };
  }

  const kem = once(chooseKEM);
  const dsa = once(chooseDSA);
  return {
    kem,
    dsa,
    // report says which backend each primitive uses, for diagnostics:
    // "native", "noble", or how the P-384 point is derived. It chooses
    // both the KEM and the signer, so it loads the fallback if either
    // needs it. It does not throw: a part with no working backend says
    // so in its place.
    async report() {
      const said = { ecdh: "native" };
      for (const [name, choose] of [["kem", kem], ["mldsa", dsa]]) {
        try {
          await choose();
        } catch (error) {
          said[name] = "unavailable: " + error.message;
        }
      }
      return { ...using, ...said };
    },
  };
}
