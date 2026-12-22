// rastrillo/crypto's JS twin: the family envelope in WebCrypto, byte-
// compatible with the Go package one directory up (and so with keymail's
// crypto.go, amadan's internal/envelope, seapointish's internal/seal).
// Zero dependencies; runs in any browser and in Node ≥ 20 (which carries
// WebCrypto, atob/btoa and TextEncoder as globals).
//
// Formats (see the Go package doc):
//   seal:    ephPub(65, uncompressed P-256 point) ‖ iv(12) ‖ AES-256-GCM ct
//   sign:    ECDSA P-256 over SHA-256(context ‖ 0x00 ‖ msg), raw r‖s (64)
//   sealSym: iv(12) ‖ AES-256-GCM ct
//   derive:  HKDF-SHA256, salt empty (≡ Go's nil salt: HMAC zero-pads
//            either to the same block), info=context, 32 bytes
//   invite:  id/wrapKey/claimSecret = derive(T, context+"-id"/"-wrap"/
//            "-claim"); claimHash = hex SHA-256 of claimSecret;
//            wrapKey/unwrapKey = sealSym/openSym in base64url
//
// All byte parameters and results are Uint8Array. A keypair is
// {signPrivJwk, boxPrivJwk, signPub, boxPub} — JWKs for the private
// halves because WebCrypto cannot derive an EC public point from a bare
// scalar, raw 65-byte points for the public halves.

const te = new TextEncoder();

export function b64(bytes) {
  let s = "";
  const arr = new Uint8Array(bytes);
  for (let i = 0; i < arr.length; i++) s += String.fromCharCode(arr[i]);
  return btoa(s);
}

export function unb64(s) {
  const bin = atob(s);
  const arr = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
  return arr;
}

function b64url(bytes) {
  return b64(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function unhex(s) {
  const arr = new Uint8Array(s.length / 2);
  for (let i = 0; i < arr.length; i++) arr[i] = parseInt(s.slice(i * 2, i * 2 + 2), 16);
  return arr;
}

function concat(...parts) {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let off = 0;
  for (const p of parts) { out.set(p, off); off += p.length; }
  return out;
}

// P-256: y^2 = x^3 - 3x + b modulo p, big-endian.
const P = 2n ** 256n - 2n ** 224n + 2n ** 192n + 2n ** 96n - 1n;
const B = BigInt("0x" +
  "5ac635d8aa3a93e7b3ebbd55769886bc651d06b0cc53b0f63bce3c3e27d2604b");

function integer(bytes) {
  let s = "0x";
  for (const byte of bytes) s += byte.toString(16).padStart(2, "0");
  return BigInt(s);
}

// isPoint reports whether raw is 0x04 and the coordinates of a point of
// P-256, which is what Go's crypto/ecdh asks too.
function isPoint(raw) {
  if (raw.length !== 65 || raw[0] !== 0x04) return false;
  const x = integer(raw.subarray(1, 33));
  const y = integer(raw.subarray(33));
  return x < P && y < P && (y * y - (x * x - 3n) * x - B) % P === 0n;
}

// checkedPoint returns raw once isPoint has passed it, so the twin
// refuses what Go refuses by a check of its own. A point here is always
// public, so BigInt's timing tells nobody anything.
function checkedPoint(raw) {
  if (!isPoint(raw)) {
    throw new Error("rastrillo/crypto: not a P-256 public key");
  }
  return raw;
}

// bytesHeld copies the bytes of any view or buffer. Of anything else it
// gives none: new Uint8Array would take a plain array, and wrap each
// number in it to a byte.
function bytesHeld(given) {
  let view = given;
  if (!ArrayBuffer.isView(given)) {
    try {
      view = new DataView(given);
    } catch {
      return new Uint8Array(0);
    }
  }
  return new Uint8Array(view.buffer, view.byteOffset, view.byteLength)
    .slice();
}

// importPoint imports somebody else's public point. The copy that is
// checked is the copy that is imported.
async function importPoint(point, name, usages) {
  const raw = checkedPoint(bytesHeld(point));
  return crypto.subtle.importKey("raw", raw, { name, namedCurve: "P-256" },
    false, usages);
}

// generate creates a fresh dual keypair (ECDSA sign + ECDH box).
export async function generate() {
  const sign = await crypto.subtle.generateKey(
    { name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"]);
  const box = await crypto.subtle.generateKey(
    { name: "ECDH", namedCurve: "P-256" }, true, ["deriveBits"]);
  return {
    signPrivJwk: await crypto.subtle.exportKey("jwk", sign.privateKey),
    boxPrivJwk: await crypto.subtle.exportKey("jwk", box.privateKey),
    signPub: new Uint8Array(await crypto.subtle.exportKey("raw", sign.publicKey)),
    boxPub: new Uint8Array(await crypto.subtle.exportKey("raw", box.publicKey)),
  };
}

// importKeypair rebuilds a keypair from the Go package's MarshalKeypair
// JSON (hex-encoded private scalars) plus the two 65-byte public points.
// The points are required because WebCrypto cannot compute a public key
// from a private scalar; Go callers get them from SignPub()/BoxPub().
// It throws when either is not a point of P-256.
export function importKeypair(marshaled, signPub, boxPub) {
  const signPoint = checkedPoint(new Uint8Array(signPub));
  const boxPoint = checkedPoint(new Uint8Array(boxPub));
  const kj = typeof marshaled === "string" ? JSON.parse(marshaled) : marshaled;
  const jwk = (d, pub, ops) => ({
    kty: "EC", crv: "P-256",
    x: b64url(pub.slice(1, 33)),
    y: b64url(pub.slice(33, 65)),
    d: b64url(unhex(d)),
    ext: true, key_ops: ops,
  });
  return {
    signPrivJwk: jwk(kj.sign_priv_d, signPoint, ["sign"]),
    boxPrivJwk: jwk(kj.box_priv_d, boxPoint, ["deriveBits"]),
    signPub: signPoint,
    boxPub: boxPoint,
  };
}

async function aesKeyFrom(shared, context, ops) {
  const hkdfKey = await crypto.subtle.importKey("raw", shared, "HKDF", false, ["deriveKey"]);
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: te.encode(context) },
    hkdfKey, { name: "AES-GCM", length: 256 }, false, ops);
}

// seal encrypts plaintext for a recipient's 65-byte box public point,
// domain-separated by context.
export async function seal(recipientBoxPub, context, plaintext) {
  const recipient = await importPoint(recipientBoxPub, "ECDH", []);
  const eph = await crypto.subtle.generateKey(
    { name: "ECDH", namedCurve: "P-256" }, true, ["deriveBits"]);
  const shared = await crypto.subtle.deriveBits(
    { name: "ECDH", public: recipient }, eph.privateKey, 256);
  const aes = await aesKeyFrom(shared, context, ["encrypt"]);
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const ct = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv }, aes, plaintext));
  const ephPub = new Uint8Array(await crypto.subtle.exportKey("raw", eph.publicKey));
  return concat(ephPub, iv, ct);
}

// open decrypts a seal()-format blob with the keypair's box private key.
export async function open(keypair, context, sealed) {
  if (sealed.length < 65 + 12) throw new Error("rastrillo/crypto: sealed input too short");
  const ephPub = await importPoint(sealed.slice(0, 65), "ECDH", []);
  const priv = await crypto.subtle.importKey("jwk", keypair.boxPrivJwk,
    { name: "ECDH", namedCurve: "P-256" }, false, ["deriveBits"]);
  const shared = await crypto.subtle.deriveBits({ name: "ECDH", public: ephPub }, priv, 256);
  const aes = await aesKeyFrom(shared, context, ["decrypt"]);
  const plain = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: sealed.slice(65, 77) }, aes, sealed.slice(77));
  return new Uint8Array(plain);
}

// sign produces the raw 64-byte r‖s signature over
// SHA-256(context ‖ 0x00 ‖ msg). WebCrypto hashes the data itself, so the
// signed payload is context ‖ 0x00 ‖ msg — the same digest Go computes.
export async function sign(keypair, context, msg) {
  const key = await crypto.subtle.importKey("jwk", keypair.signPrivJwk,
    { name: "ECDSA", namedCurve: "P-256" }, false, ["sign"]);
  const data = concat(te.encode(context), new Uint8Array([0]), msg);
  const sig = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, key, data);
  return new Uint8Array(sig);
}

// verify reports whether sig is valid over msg under a 65-byte public
// signing point and context.
export async function verify(signPub, context, msg, sig) {
  try {
    const key = await importPoint(signPub, "ECDSA", ["verify"]);
    const data = concat(te.encode(context), new Uint8Array([0]), msg);
    return await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, key, sig, data);
  } catch {
    return false;
  }
}

// derive expands key into a 32-byte subkey (HKDF-SHA256, info=context).
export async function derive(key, context) {
  const hkdfKey = await crypto.subtle.importKey("raw", key, "HKDF", false, ["deriveBits"]);
  const bits = await crypto.subtle.deriveBits(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: te.encode(context) },
    hkdfKey, 256);
  return new Uint8Array(bits);
}

// newKey generates a fresh 32-byte symmetric key.
export function newKey() {
  return crypto.getRandomValues(new Uint8Array(32));
}

// sealSym encrypts plaintext under a 32-byte key: iv(12) ‖ ct.
export async function sealSym(key, plaintext) {
  const aes = await crypto.subtle.importKey("raw", key, "AES-GCM", false, ["encrypt"]);
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const ct = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv }, aes, plaintext));
  return concat(iv, ct);
}

// openSym decrypts a sealSym()-format blob under key.
export async function openSym(key, sealed) {
  if (sealed.length < 12) throw new Error("rastrillo/crypto: sealed input too short");
  const aes = await crypto.subtle.importKey("raw", key, "AES-GCM", false, ["decrypt"]);
  const plain = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: sealed.slice(0, 12) }, aes, sealed.slice(12));
  return new Uint8Array(plain);
}

// unb64url decodes base64url with or without padding.
function unb64url(s) {
  let t = s.replace(/-/g, "+").replace(/_/g, "/");
  while (t.length % 4 !== 0) t += "=";
  return unb64(t);
}

function hex(bytes) {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

// newInviteSecret mints a fresh 128-bit invite secret T (base64url),
// sized to ride a URL fragment — which never reaches the server.
export function newInviteSecret() {
  return b64url(crypto.getRandomValues(new Uint8Array(16)));
}

// deriveInvite fans the secret T (base64url) into
// {id, wrapKey, claimSecret, claimHash} — deterministic, HKDF-domain-
// separated by context (infos context+"-id"/"-wrap"/"-claim"), matching
// the Go package's DeriveInvite byte for byte. The server stores only
// id and claimHash, so it can neither claim the invite nor unwrap what
// travels under wrapKey.
export async function deriveInvite(context, secret) {
  const t = unb64url(secret);
  const id = await derive(t, context + "-id");
  const wrapKey = await derive(t, context + "-wrap");
  const claim = await derive(t, context + "-claim");
  const claimSecret = b64url(claim);
  const digest = new Uint8Array(
    await crypto.subtle.digest("SHA-256", te.encode(claimSecret)));
  return { id: b64url(id), wrapKey, claimSecret, claimHash: hex(digest) };
}

// wrapKey seals key under kek (sealSym) and returns base64url — the
// encoding invite payloads travel in.
export async function wrapKey(kek, key) {
  return b64url(await sealSym(kek, key));
}

// unwrapKey reverses wrapKey.
export async function unwrapKey(kek, wrapped) {
  return openSym(kek, unb64url(wrapped));
}
