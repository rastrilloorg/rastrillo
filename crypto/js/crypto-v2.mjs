// crypto-v2.mjs: rastrillo/crypto v2 in the browser. It is the twin of
// the Go package's SealV2, OpenV2, SignV2 and VerifyV2, byte for byte:
// crypto/testdata/golden-v2.json defines both, and each passes every
// vector in it.
//
//   sealed          02 01 ‖ enc(1665) ‖ AES-256-GCM ciphertext
//   signature       02 02 ‖ ML-DSA-65 signature(3309)
//   box public key  02 01 ‖ ML-KEM-1024 key(1568) ‖ P-384 point(97)
//   sign public key 02 02 ‖ ML-DSA-65 public key(1952)
//
// Sealing is HPKE (RFC 9180) in base mode with the hybrid KEM
// MLKEM1024-P384, HKDF-SHA256 and AES-256-GCM. Signing is ML-DSA-65
// with `context` as FIPS 204's context string. This file defines the
// formats, HPKE's key schedule and the AEAD, all over WebCrypto. The
// KEM and the signer come from `pq.mjs`, which uses the browser's own
// primitives where available if they pass their known answers, and a
// vendored fallback otherwise.
//
// Serve this file, pq.mjs, pq-kat.mjs and vendor/noble-pq-0.7.1.mjs
// under one path, as crypto.JSV2 holds them: they find each other by
// relative path. The fallback, in vendor, is fetched only if it is
// needed, and run only if it is the file this rastrillo was built
// with: pq.mjs says how. For that the page's Content-Security-Policy
// has to allow that file's hash in script-src-elem, which
// crypto.JSV2CSPAllow adds.
//
// All bytes are `Uint8Array`. Every function returns a promise except
// `marshalKeypairV2`, and each reads its arguments before returning.
// Changing an array after a call, including zeroing a seed, does not
// change that call. A seed is a private key. `generateV2`, the FromSeed
// functions and `unmarshalKeypairV2` return copies in plain objects.
// You may zero those copies when you are done, and the module keeps
// what it derived from them for as long as the object is reachable.
//
// What the fallback costs you is in the Go package's doc: pure
// JavaScript is not constant-time.
import {
  BackendUnavailable, DSA_PUBLIC, DSA_SIGNATURE, KEM_ENC, KEM_PUBLIC,
  concat, selectBackends, unhex,
} from "./pq.mjs";

export { BackendUnavailable };

export const SEED_LENGTH = 32;
export const BOX_PUBLIC_KEY_LENGTH = 2 + KEM_PUBLIC;
export const SIGN_PUBLIC_KEY_LENGTH = 2 + DSA_PUBLIC;
export const SIGNATURE_LENGTH = 2 + DSA_SIGNATURE;
export const SEAL_OVERHEAD = 2 + KEM_ENC + 16;

const MAX_CONTEXT = 255;
const MAX_AAD = 65536;
const MAX_PLAINTEXT = 16 * 1024 * 1024;

// The version byte, then the suite: 01 seals, 02 signs.
const TAG_SEAL = Uint8Array.of(0x02, 0x01);
const TAG_SIGN = Uint8Array.of(0x02, 0x02);

const encoder = new TextEncoder();
// A page that is not a secure context has no crypto.subtle at all:
// served over plain http from anywhere but localhost, say.
const subtle = globalThis.crypto?.subtle;
const NONE = new Uint8Array(0);

// A domain label, with the 0x00 that ends it.
const label = (text) => encoder.encode(text + "\0");
const KEY_ID_LABEL = label("rastrillo/crypto/v2/key-id");
const INFO_LABEL = label("rastrillo/crypto/v2/seal");
const AAD_LABEL = label("rastrillo/crypto/v2/seal-aad");

// `CryptoV2Error` represents every refusal here but two:
// `BackendUnavailable`, and the `TypeError` for an AAD, plaintext,
// envelope or message to sign that is neither a `Uint8Array` nor left
// out. Its `code` identifies the refusal, so an app can tell them apart
// without reading messages:
//
//   context      not 1 to 255 bytes of printable ASCII with no space
//   aad          over 65,536 bytes
//   too_large    a plaintext over 16 MiB, or an envelope too long to
//                hold one
//   unsupported  an envelope whose two tag bytes are not 02 01
//   refused      it does not open: one error, which does not say
//                whether the key, the context, the AAD or the
//                envelope was wrong
//   public_key   not a v2 public key of the kind wanted
//   key          no key, or a key of the other kind
//   seed         a seed that is not 32 bytes
//   keypair      not a stored v2 keypair
//
// The `unsupported` result is based on two bytes read before anything
// is authenticated, so it proves nothing about who wrote them. Treat it
// as "this may need a newer version", never as proof that one made the
// envelope.
export class CryptoV2Error extends Error {
  constructor(code, message) {
    super("rastrillo/crypto: " + message);
    this.name = "CryptoV2Error";
    this.code = code;
  }
}

const refuse = {
  context: () => new CryptoV2Error("context", "context must be 1 to " +
    "255 bytes of printable ASCII with no space"),
  aad: () => new CryptoV2Error("aad", "AAD is over 65,536 bytes"),
  tooLarge: () => new CryptoV2Error("too_large",
    "plaintext is over 16 MiB"),
  unsupported: () => new CryptoV2Error("unsupported",
    "unsupported version or suite"),
  open: () => new CryptoV2Error("refused", "cannot open: wrong key, " +
    "context or AAD, or the sealed bytes were changed"),
  boxPublic: () => new CryptoV2Error("public_key", "not a v2 box public " +
    "key: need " + BOX_PUBLIC_KEY_LENGTH + " bytes beginning 02 01"),
  boxPublicBody: () => new CryptoV2Error("public_key", "v2 box public " +
    "key: its ML-KEM-1024 key or its P-384 point is not valid"),
  signPublic: () => new CryptoV2Error("public_key", "not a v2 sign " +
    "public key: need " + SIGN_PUBLIC_KEY_LENGTH + " bytes beginning 02 02"),
  anyPublic: () => new CryptoV2Error("public_key", "not a v2 public key: " +
    "use one beginning with 02 01 (box) or 02 02 (sign)"),
  noKey: (kind) => new CryptoV2Error("key", kind + " key is missing"),
  otherKey: (kind) => new CryptoV2Error("key", "not a " + kind +
    " key: this is a " + (kind === "box" ? "sign" : "box") + " key"),
  seed: (length) => new CryptoV2Error("seed", "a v2 seed must be " +
    SEED_LENGTH + " bytes, got " + length),
  keypair: () => new CryptoV2Error("keypair", "not a v2 keypair: use " +
    'exactly {"v":2,"sign_seed":"…","box_seed":"…"}, each seed 64 ' +
    "lower-case hex digits, with no spaces or line breaks"),
  keypairV1: () => new CryptoV2Error("keypair", "v1 keypair: use " +
    "importKeypair in crypto.mjs"),
  noKeypair: () => new CryptoV2Error("key", "keypair is missing a key"),
};

// A `Uint8Array` from another window also counts, even though it is not
// an instance of this window's `Uint8Array`.
const isBytes = (value) => value instanceof Uint8Array ||
  Object.prototype.toString.call(value) === "[object Uint8Array]";

// `given` reads an optional argument, as Go treats `nil`.
function given(value, name) {
  if (value === undefined || value === null) return NONE;
  if (!isBytes(value)) throw new TypeError(name + " must be a Uint8Array");
  return value;
}

// `taken` copies the caller's bytes at call time into an array owned by
// this module. Every function copies its arguments before it first
// waits, as WebCrypto does, so later changes to the caller's array
// cannot reach a key or result. It is never slice: a Buffer's slice,
// and that of any other subclass that says so, is a view of the same
// memory.
const taken = (value) => new Uint8Array(value);

const sha256 = async (data) =>
  new Uint8Array(await subtle.digest("SHA-256", data));

// `contextBytes` converts a context for the rule shared by ML-DSA and
// the sealing info. One string serves both, and the context does not
// include the `0x00` that ends a label. It returns `null` for an
// invalid context.
function contextBytes(context) {
  if (typeof context !== "string" || context.length < 1 ||
    context.length > MAX_CONTEXT) {
    return null;
  }
  const out = new Uint8Array(context.length);
  for (let i = 0; i < context.length; i++) {
    const code = context.charCodeAt(i);
    if (code < 0x21 || code > 0x7e) return null;
    out[i] = code;
  }
  return out;
}

function checkedContext(context) {
  const out = contextBytes(context);
  if (out === null) throw refuse.context();
  return out;
}

function checkedAAD(aad) {
  const out = given(aad, "aad");
  if (out.length > MAX_AAD) throw refuse.aad();
  return taken(out);
}

function checkedSeed(seed) {
  if (!isBytes(seed) || seed.length !== SEED_LENGTH) {
    throw refuse.seed(isBytes(seed) ? seed.length : 0);
  }
  return seed;
}

function hasTag(value, tag) {
  return isBytes(value) && value.length >= 2 && value[0] === tag[0] &&
    value[1] === tag[1];
}

// FIPS 203's modulus check on an ML-KEM-1024 encapsulation key: each of
// its 1,024 coefficients, twelve bits apiece and two to every three
// bytes, must be below q. It is made here, whatever a backend does
// with such a key, so that every backend refuses the same keys.
function mlkemKeyInRange(key) {
  const q = 3329;
  for (let at = 0; at < 1536; at += 3) {
    const first = key[at] | ((key[at + 1] & 0x0f) << 8);
    const second = (key[at + 1] >> 4) | (key[at + 2] << 4);
    if (first >= q || second >= q) return false;
  }
  return true;
}

// The length and the 0x04 are checked here because WebCrypto may also
// read the compressed and hybrid forms of a point; the import refuses
// one that is not on the curve.
async function pointOnCurve(point) {
  if (point.length !== 97 || point[0] !== 0x04) return false;
  try {
    await subtle.importKey("raw", point,
      { name: "ECDH", namedCurve: "P-384" }, false, []);
    return true;
  } catch {
    return false;
  }
}

// `boxPublic` checks a tagged box public key and returns the checked
// key. It returns its own copy, so changes to the caller's array while
// the point is checked do not affect it.
async function boxPublic(pub) {
  if (!hasTag(pub, TAG_SEAL) || pub.length !== BOX_PUBLIC_KEY_LENGTH) {
    throw refuse.boxPublic();
  }
  const own = taken(pub);
  const body = own.subarray(2);
  if (!mlkemKeyInRange(body) || !await pointOnCurve(body.subarray(1568))) {
    throw refuse.boxPublicBody();
  }
  return own;
}

// FIPS 204 gives a public key no validity test beyond its length.
function isSignPublic(pub) {
  return hasTag(pub, TAG_SIGN) && pub.length === SIGN_PUBLIC_KEY_LENGTH;
}

// `concat` copies `pub` synchronously, before any `await`.
const keyIdOf = (pub) => sha256(concat(KEY_ID_LABEL, pub));

// framed is a part behind its length as four big-endian bytes, so that
// no two lists of parts give the same bytes.
function framed(part) {
  const length = part.length;
  return concat([length >>> 24, (length >>> 16) & 0xff,
    (length >>> 8) & 0xff, length & 0xff], part);
}

// sealInfo is HPKE's info: the context and the id of the whole
// recipient key, so the key schedule differs for each of them.
const sealInfo = (context, keyId) =>
  concat(INFO_LABEL, framed(context), framed(keyId));

// `sealAAD` builds the AEAD's associated data from the tag, `enc` and
// the caller's AAD. The KEM already binds `enc`. Binding it here as
// well gives the envelope one spelling.
const sealAAD = (enc, aad) =>
  concat(AAD_LABEL, framed(TAG_SEAL), framed(enc), framed(aad));

// HPKE's key schedule, RFC 9180 section 5.1, in base mode with an
// empty psk, for the suite MLKEM1024-P384 (0x0051), HKDF-SHA256
// (0x0001), AES-256-GCM (0x0002). It is HMAC, not WebCrypto's HKDF,
// which cannot run Extract by itself.
const HPKE = encoder.encode("HPKE-v1");
const SUITE = concat(encoder.encode("HPKE"),
  [0x00, 0x51, 0x00, 0x01, 0x00, 0x02]);

async function hmac(key, data) {
  const imported = await subtle.importKey("raw", key,
    { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await subtle.sign("HMAC", imported, data));
}

// An absent salt is 32 zero bytes, written out because WebCrypto will
// not take an empty HMAC key.
const labeledExtract = (salt, name, input) =>
  hmac(salt, concat(HPKE, SUITE, encoder.encode(name), input));

// One block of HKDF-Expand is all a 32-byte key or a 12-byte nonce
// takes.
async function labeledExpand(secret, name, info, length) {
  const block = await hmac(secret, concat([length >> 8, length & 0xff],
    HPKE, SUITE, encoder.encode(name), info, [0x01]));
  return block.subarray(0, length);
}

async function schedule(sharedSecret, info) {
  const unsalted = new Uint8Array(32);
  const context = concat([0x00],
    await labeledExtract(unsalted, "psk_id_hash", NONE),
    await labeledExtract(unsalted, "info_hash", info));
  const secret = await labeledExtract(sharedSecret, "secret", NONE);
  return {
    key: await labeledExpand(secret, "key", context, 32),
    baseNonce: await labeledExpand(secret, "base_nonce", context, 12),
  };
}

// One message is sealed per HPKE context, so the sequence number is
// always 0 and the nonce is the base nonce.
async function aead(operation, key, nonce, associated, data) {
  const usage = operation === "seal" ? "encrypt" : "decrypt";
  const imported = await subtle.importKey("raw", key, "AES-GCM", false,
    [usage]);
  return new Uint8Array(await subtle[usage]({
    name: "AES-GCM", iv: nonce, additionalData: associated, tagLength: 128,
  }, imported, data));
}

const HEX = Array.from({ length: 256 },
  (unused, byte) => byte.toString(16).padStart(2, "0"));

function hex(value) {
  let text = "";
  for (const byte of value) text += HEX[byte];
  return text;
}

// A stored v2 keypair is 164 bytes: two seeds, each 64 lower-case hex
// digits, and three fixed pieces, with nothing else.
const KEYPAIR_HEAD = '{"v":2,"sign_seed":"';
const KEYPAIR_MIDDLE = '","box_seed":"';
const KEYPAIR_TAIL = '"}';
const SEED_HEX = /^[0-9a-f]{64}$/;

// `seedsOfDocument` matches a document against the one allowed spelling
// and returns its seeds. It reads no JSON, so a reader cannot
// reinterpret the document's whitespace, order, case, numbers or
// escapes. It reads bytes one to a character, never as UTF-8, so no
// byte outside ASCII can turn into a matching character. Its errors
// never quote the document, which holds keys.
function seedsOfDocument(document) {
  let text = document;
  if (isBytes(document)) {
    text = "";
    for (const byte of document) text += String.fromCharCode(byte);
  }
  if (typeof text !== "string") throw refuse.keypair();
  const signAt = KEYPAIR_HEAD.length;
  const middleAt = signAt + 64;
  const boxAt = middleAt + KEYPAIR_MIDDLE.length;
  const tailAt = boxAt + 64;
  const sign = text.slice(signAt, middleAt);
  const box = text.slice(boxAt, tailAt);
  if (text.length !== tailAt + KEYPAIR_TAIL.length ||
    text.slice(0, signAt) !== KEYPAIR_HEAD ||
    text.slice(middleAt, boxAt) !== KEYPAIR_MIDDLE ||
    text.slice(tailAt) !== KEYPAIR_TAIL ||
    !SEED_HEX.test(sign) || !SEED_HEX.test(box)) {
    throw text.includes('"sign_priv_d"') ? refuse.keypairV1()
      : refuse.keypair();
  }
  return { signSeed: unhex(sign), boxSeed: unhex(box) };
}

// withBackends is the whole API over one choice of backends. The
// module's own exports are withBackends(selectBackends()), which is
// what an app uses; tests call it with backends of their choosing.
export function withBackends(pq) {
  // What a key object's seed loads to, kept against the object so that
  // a key is derived once and not at every call. A seed costs a SHAKE,
  // an ML-KEM key generation and a P-384 scalar multiplication to
  // load, the last of them in JavaScript on the fallback path.
  const boxes = new WeakMap();
  const signers = new WeakMap();

  function loaded(cache, object, load) {
    let state = cache.get(object);
    if (state === undefined) {
      state = load();
      cache.set(object, state);
      state.catch(() => cache.delete(object));
    }
    return state;
  }

  async function loadBox(seed) {
    const kem = await pq.kem();
    const key = await kem.keygen(seed);
    const pub = concat(TAG_SEAL, key.publicKey);
    return { kem, key, pub, id: await keyIdOf(pub) };
  }

  async function loadSigner(seed) {
    const dsa = await pq.dsa();
    const key = await dsa.keygen(seed);
    return { dsa, key, pub: concat(TAG_SIGN, key.publicKey) };
  }

  // seedOf finds the seed of the kind wanted in what a caller passed:
  // a key from boxKeyFromSeed or signKeyFromSeed, a whole keypair, or
  // a seed in an object of the caller's own. A key that this module
  // made as the other kind is refused, and so is one whose public key
  // carries the other kind's tag. A key it made is known by the
  // object, not by its pub, which the caller may have written over.
  function seedOf(object, kind) {
    const [mine, others, tag, member] = kind === "box"
      ? [boxes, signers, TAG_SEAL, "boxSeed"]
      : [signers, boxes, TAG_SIGN, "signSeed"];
    if (object === null || typeof object !== "object") {
      throw refuse.noKey(kind);
    }
    if (object[member] !== undefined) return checkedSeed(object[member]);
    if (object.seed === undefined) throw refuse.noKey(kind);
    if (!mine.has(object) && (others.has(object) ||
      (object.pub !== undefined && !hasTag(object.pub, tag)))) {
      throw refuse.otherKey(kind);
    }
    return checkedSeed(object.seed);
  }

  // A key that is loaded here is loaded from the seed as it is now:
  // loading waits for a backend before it reads the seed.
  const boxOf = (object) => {
    const seed = seedOf(object, "box");
    return loaded(boxes, object, () => loadBox(taken(seed)));
  };
  const signerOf = (object) => {
    const seed = seedOf(object, "sign");
    return loaded(signers, object, () => loadSigner(taken(seed)));
  };

  // `boxKeyFromSeed` makes a box key from a 32-byte seed:
  // `{seed, pub}`, where `pub` is the 1,667-byte tagged public key used
  // for sealing. The same seed always gives the same key. Never use one
  // seed for both kinds of key.
  async function boxKeyFromSeed(seed) {
    const key = { seed: taken(checkedSeed(seed)), pub: undefined };
    const state = loadBox(key.seed);
    key.pub = (await state).pub.slice();
    boxes.set(Object.freeze(key), state);
    return key;
  }

  // `signKeyFromSeed` makes a signing key from a 32-byte seed:
  // `{seed, pub}`, where `pub` is the 1,954-byte tagged public key used
  // for verification.
  async function signKeyFromSeed(seed) {
    const key = { seed: taken(checkedSeed(seed)), pub: undefined };
    const state = loadSigner(key.seed);
    key.pub = (await state).pub.slice();
    signers.set(Object.freeze(key), state);
    return key;
  }

  // Both are awaited together, so that when one fails the other's
  // failure is not left with nobody to hear it.
  async function keypairOfSeeds(signSeed, boxSeed) {
    const [signer, box] = await Promise.all(
      [loadSigner(signSeed), loadBox(boxSeed)]);
    const keypair = Object.freeze({
      signSeed, boxSeed, signPub: signer.pub.slice(), boxPub: box.pub.slice(),
    });
    signers.set(keypair, Promise.resolve(signer));
    boxes.set(keypair, Promise.resolve(box));
    return keypair;
  }

  // generateV2 makes a fresh keypair from two random seeds:
  // {signSeed, boxSeed, signPub, boxPub}. signV2 and openV2 take it
  // as their key.
  function generateV2() {
    const random = () =>
      globalThis.crypto.getRandomValues(new Uint8Array(SEED_LENGTH));
    return keypairOfSeeds(random(), random());
  }

  // `marshalKeypairV2` writes a keypair's two seeds for storage as
  // {"v":2,"sign_seed":"…","box_seed":"…"} in lower-case hex. Store it
  // as you would any private key. It returns a string synchronously.
  function marshalKeypairV2(keypair) {
    if (keypair === null || typeof keypair !== "object" ||
      keypair.signSeed === undefined || keypair.boxSeed === undefined) {
      throw refuse.noKeypair();
    }
    return KEYPAIR_HEAD + hex(checkedSeed(keypair.signSeed)) +
      KEYPAIR_MIDDLE + hex(checkedSeed(keypair.boxSeed)) + KEYPAIR_TAIL;
  }

  // `unmarshalKeypairV2` reads exactly what `marshalKeypairV2` wrote,
  // as a string or as bytes, and nothing else: no spaces, no final line
  // break and no other order. Trim a document that somebody may have
  // edited before you pass it.
  async function unmarshalKeypairV2(document) {
    const seeds = seedsOfDocument(document);
    return keypairOfSeeds(seeds.signSeed, seeds.boxSeed);
  }

  // keyId is the 32-byte name of a tagged v2 public key of either
  // kind: SHA-256("rastrillo/crypto/v2/key-id" ‖ 0x00 ‖ pub). It
  // refuses what is not a valid public key, so an id always names a
  // key that can be sealed to or verified under.
  async function keyId(pub) {
    if (hasTag(pub, TAG_SEAL)) return keyIdOf(await boxPublic(pub));
    if (!hasTag(pub, TAG_SIGN)) throw refuse.anyPublic();
    if (!isSignPublic(pub)) throw refuse.signPublic();
    return keyIdOf(pub);
  }

  // sealV2 seals plaintext so that only the holder of the box key that
  // recipientPub belongs to can open it, and returns
  // 02 01 ‖ enc(1665) ‖ ciphertext: SEAL_OVERHEAD bytes more than the
  // plaintext. context says what the envelope is for. aad is bound to
  // the envelope and neither sealed nor sent: openV2 must be given the
  // same bytes. It checks context, then aad, then the plaintext's
  // size, then the recipient's key, and stops at the first that is
  // wrong.
  //
  // Anybody can seal to a public key, so an envelope says nothing
  // about who made it. Where that matters, sign inside it.
  async function sealV2(recipientPub, context, aad, plaintext) {
    const contextIs = checkedContext(context);
    const associated = checkedAAD(aad);
    const message = given(plaintext, "plaintext");
    if (message.length > MAX_PLAINTEXT) throw refuse.tooLarge();
    const kept = taken(message);
    const recipient = await boxPublic(recipientPub);
    const kem = await pq.kem();
    const sent = await kem.encapsulate(recipient.subarray(2));
    const info = sealInfo(contextIs, await keyIdOf(recipient));
    const { key, baseNonce } = await schedule(sent.secret, info);
    return concat(TAG_SEAL, sent.enc, await aead("seal", key, baseNonce,
      sealAAD(sent.enc, associated), kept));
  }

  // `openV2` opens an envelope that `sealV2` sealed to `boxKey`'s
  // public key, given the context and AAD it was sealed with. `boxKey`
  // is what `boxKeyFromSeed` returned, or a keypair. It refuses in this
  // order and stops at the first case that applies:
  //
  //  1. no key, or a sign key: code key; a seed that is not 32
  //     bytes: code seed
  //  2. a context that is not well formed: code context
  //  3. an aad over 65,536 bytes: code aad
  //  4. fewer than two bytes of envelope: code refused
  //  5. two tag bytes that are not 02 01: code unsupported
  //  6. an envelope shorter than `SEAL_OVERHEAD`: code refused; one too
  //     long to hold a 16 MiB plaintext: code too_large
  //  7. anything else: code refused
  //
  // Steps 1 to 6 do no work with the key.
  async function openV2(boxKey, context, aad, sealed) {
    seedOf(boxKey, "box");
    const contextIs = checkedContext(context);
    const associated = checkedAAD(aad);
    const envelope = given(sealed, "sealed");
    if (envelope.length < 2) throw refuse.open();
    if (!hasTag(envelope, TAG_SEAL)) throw refuse.unsupported();
    if (envelope.length < SEAL_OVERHEAD) throw refuse.open();
    if (envelope.length > SEAL_OVERHEAD + MAX_PLAINTEXT) {
      throw refuse.tooLarge();
    }
    const kept = taken(envelope);
    const box = await boxOf(boxKey);
    const enc = kept.subarray(2, 2 + KEM_ENC);
    // A changed ML-KEM half of `enc` is not refused here: it gives
    // another secret, and the AEAD check refuses the envelope below. A
    // P-384 half that is not a point is refused here.
    let secret;
    try {
      secret = await box.kem.decapsulate(box.key, enc);
    } catch {
      throw refuse.open();
    }
    const { key, baseNonce } = await schedule(secret,
      sealInfo(contextIs, box.id));
    try {
      return await aead("open", key, baseNonce, sealAAD(enc, associated),
        kept.subarray(2 + KEM_ENC));
    } catch {
      throw refuse.open();
    }
  }

  // `signV2` signs `message` with ML-DSA-65 under `context`, as given
  // and with no digest made first, and returns 02 02 ‖ signature(3309).
  // `signKey` is what `signKeyFromSeed` returned, or a keypair. Signing
  // is hedged where the backend hedges, so two signatures of one
  // message differ and both verify. A signature's bytes identify
  // nothing.
  async function signV2(signKey, context, message) {
    seedOf(signKey, "sign");
    const contextIs = checkedContext(context);
    const kept = taken(given(message, "message"));
    const signer = await signerOf(signKey);
    return concat(TAG_SIGN, await signer.dsa.sign(signer.key, contextIs,
      kept));
  }

  // `verifyV2` reports whether `signature` verifies for `message` under
  // `signPub` and `context`. It returns false for anything malformed
  // and throws only `BackendUnavailable`. The key's tag chooses the
  // algorithm, never the signature's, which only has to carry the same
  // tag.
  async function verifyV2(signPub, context, message, signature) {
    const contextIs = contextBytes(context);
    const body = message === undefined || message === null ? NONE
      : message;
    if (!isSignPublic(signPub) || !isBytes(signature) ||
      signature.length !== SIGNATURE_LENGTH ||
      signature[0] !== signPub[0] || signature[1] !== signPub[1] ||
      contextIs === null || !isBytes(body)) {
      return false;
    }
    const [pub, kept, signed] = [signPub, body, signature].map(taken);
    const dsa = await pq.dsa();
    return await dsa.verify(pub.subarray(2), contextIs, kept,
      signed.subarray(2)) === true;
  }

  // `secure` reports this when the page has no WebCrypto. Otherwise the
  // failure would surface as a `TypeError` from inside the module.
  const secure = (call) => async (...given) => {
    if (subtle === undefined) {
      throw new BackendUnavailable(
        "this page: WebCrypto needs https, or localhost");
    }
    return call(...given);
  };

  return {
    marshalKeypairV2,
    generateV2: secure(generateV2),
    signKeyFromSeed: secure(signKeyFromSeed),
    boxKeyFromSeed: secure(boxKeyFromSeed),
    unmarshalKeypairV2: secure(unmarshalKeypairV2),
    keyId: secure(keyId),
    sealV2: secure(sealV2),
    openV2: secure(openV2),
    signV2: secure(signV2),
    verifyV2: secure(verifyV2),
    // backends reports which backend each primitive uses, for
    // diagnostics: pq.mjs says what it holds. It chooses them all, as
    // the first seal and the first signature would, so a page that
    // asks it early learns then whether its fallback will run.
    backends: secure(() => pq.report()),
  };
}

const standard = withBackends(selectBackends());

export const {
  generateV2, signKeyFromSeed, boxKeyFromSeed, marshalKeypairV2,
  unmarshalKeypairV2, keyId, sealV2, openV2, signV2, verifyV2, backends,
} = standard;

// internals are the pieces the vectors hold one at a time, for the
// tests: info and aead_aad as the file frames them, and key and
// base_nonce from shared_secret.
export const internals = { sealInfo, sealAAD, schedule };
