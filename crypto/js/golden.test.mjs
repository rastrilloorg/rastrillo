// The JS twin's half of the compatibility contract: replay the same
// pinned fixture (../testdata/golden.json) the Go package replays, plus
// cross-shape round trips. Run via `node --test` (Node ≥ 20); the Go
// test suite runs it automatically when node is on PATH (js_test.go).
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import {
  importKeypair, generate, seal, open, sign, verify,
  derive, sealSym, openSym, unb64, b64,
  deriveInvite, newInviteSecret, wrapKey, unwrapKey, newKey,
} from "./crypto.mjs";

const golden = JSON.parse(
  await readFile(fileURLToPath(new URL("../testdata/golden.json", import.meta.url)), "utf8"));

const kp = importKeypair(
  golden.envelope.keypair,
  unb64(golden.envelope.sign_pub),
  unb64(golden.envelope.box_pub));

test("open replays the pinned sealed blob", async () => {
  const got = await open(kp, golden.envelope.seal.context, unb64(golden.envelope.seal.sealed));
  assert.equal(b64(got), golden.envelope.seal.plaintext);
});

test("verify replays the pinned signature", async () => {
  const ok = await verify(
    unb64(golden.envelope.sign_pub),
    golden.envelope.sign.context,
    unb64(golden.envelope.sign.message),
    unb64(golden.envelope.sign.signature));
  assert.equal(ok, true);
});

test("verify rejects the pinned signature under the wrong context", async () => {
  const ok = await verify(
    unb64(golden.envelope.sign_pub),
    "not-the-context",
    unb64(golden.envelope.sign.message),
    unb64(golden.envelope.sign.signature));
  assert.equal(ok, false);
});

test("derive reproduces the pinned subkeys", async () => {
  const key = unb64(golden.repokey.key);
  for (const [ctx, want] of [
    ["amadan-pack-v1", golden.repokey.derive.pack],
    ["amadan-manifest-v1", golden.repokey.derive.manifest],
    ["amadan-browse-v1", golden.repokey.derive.browse],
    ["amadan-ci-v1", golden.repokey.derive.ci],
  ]) {
    assert.equal(b64(await derive(key, ctx)), want, `derive(${ctx})`);
  }
});

test("openSym replays the pinned sealed blob", async () => {
  const got = await openSym(unb64(golden.repokey.key), unb64(golden.repokey.sealsym.sealed));
  assert.equal(b64(got), golden.repokey.sealsym.plaintext);
});

test("seal here, open with the golden private key", async () => {
  const plain = new TextEncoder().encode("js twin round trip");
  const sealed = await seal(kp.boxPub, "twin-v1", plain);
  const got = await open(kp, "twin-v1", sealed);
  assert.deepEqual(got, plain);
});

test("sign here verifies here, and fails on tamper", async () => {
  const fresh = await generate();
  const msg = new TextEncoder().encode("attest");
  const sig = await sign(fresh, "attest-v1", msg);
  assert.equal(sig.length, 64);
  assert.equal(await verify(fresh.signPub, "attest-v1", msg, sig), true);
  msg[0] ^= 1;
  assert.equal(await verify(fresh.signPub, "attest-v1", msg, sig), false);
});

test("sealSym/openSym round trip with a fresh key", async () => {
  const key = crypto.getRandomValues(new Uint8Array(32));
  const plain = new TextEncoder().encode("symmetric");
  const got = await openSym(key, await sealSym(key, plain));
  assert.deepEqual(got, plain);
});

const invites = JSON.parse(
  await readFile(fileURLToPath(new URL("../testdata/invites.json", import.meta.url)), "utf8"));

// unb64url: the vectors carry unpadded base64url; unb64 wants standard.
function unb64url(s) {
  let t = s.replace(/-/g, "+").replace(/_/g, "/");
  while (t.length % 4 !== 0) t += "=";
  return unb64(t);
}

test("deriveInvite replays eleven's pinned vectors", async () => {
  for (const vec of invites.invites) {
    const inv = await deriveInvite(invites.context, vec.t);
    assert.equal(inv.id, vec.id);
    assert.equal(inv.claimSecret, vec.claimSecret);
    assert.equal(inv.claimHash, vec.claimHash);
    // The pinned wrapped blob opens under the derived wrapKey to the
    // pinned group key (wrap uses a random IV, so only unwrap replays).
    const key = await unwrapKey(inv.wrapKey, vec.wrappedGroupKey);
    assert.deepEqual(key, unb64url(vec.groupKey));
  }
});

test("wrapKey/unwrapKey round trip, foreign context refused", async () => {
  const secret = newInviteSecret();
  const inv = await deriveInvite("app-invite", secret);
  const key = newKey();
  const wrapped = await wrapKey(inv.wrapKey, key);
  assert.deepEqual(await unwrapKey(inv.wrapKey, wrapped), key);

  const other = await deriveInvite("other-app", secret);
  await assert.rejects(() => unwrapKey(other.wrapKey, wrapped));
});

// An importKey that checks nothing of a point and records each one, so
// that what is under test is the twin's own check.
async function recordingPoints(work) {
  const real = crypto.subtle.importKey;
  const seen = [];
  Object.defineProperty(crypto.subtle, "importKey", {
    configurable: true,
    async value(format, data, algorithm, extractable, usages) {
      if (format === "raw" && algorithm.namedCurve !== undefined) {
        seen.push(b64(data));
        try {
          return await real.call(this, format, data, algorithm, extractable,
            usages);
        } catch {
          const pair = await crypto.subtle.generateKey(algorithm, true,
            algorithm.name === "ECDH" ? ["deriveBits"] : ["sign", "verify"]);
          return pair.publicKey;
        }
      }
      return real.call(this, format, data, algorithm, extractable, usages);
    },
  });
  try {
    await work();
  } finally {
    delete crypto.subtle.importKey;
  }
  return seen;
}

const bytesOf = (text) => Uint8Array.from(text.match(/../g),
  (pair) => parseInt(pair, 16));

// The x of P-256's point at y = 1.
const lowX = bytesOf("09e78d4ef60d05f750f6636209092bc4" +
  "3cbdd6b47e11a9de20a9feb2a50bb96c");

// badPoints are 65 bytes or so that are not a point of P-256 in the one
// form a key or an envelope may hold.
function badPoints(good) {
  const changed = (at) => good.map((byte, i) => (i === at ? byte ^ 1 : byte));
  const withX = (x, y) => new Uint8Array([4, ...x, ...y]);
  const x = good.slice(1, 33);
  const p = bytesOf("ffffffff00000001" + "0".repeat(24) + "f".repeat(24));
  // The curve has this point at x = 0, which 32 bytes can also spell
  // as p.
  const root = bytesOf("66485c780e2f83d72433bd5d84a06bb6" +
    "541c2af31dae871728bf856a174f93f4");
  return {
    "another x": changed(1),
    "another y": changed(64),
    "y of nought, which no point of P-256 has":
      withX(x, new Uint8Array(32)),
    "both coordinates nought": withX(new Uint8Array(32), new Uint8Array(32)),
    "the hybrid form": new Uint8Array([6 | (good[64] & 1),
      ...good.slice(1)]),
    "x spelt as p": withX(p, root),
    // And this one at y = 1, which 32 bytes can also spell as p + 1.
    "y spelt as p + 1": withX(lowX, bytesOf("ffffffff00000001" +
      "0".repeat(23) + "1" + "0".repeat(24))),
  };
}

test("the twin checks a P-256 point itself, before importKey",
  async () => {
    const { seal: pinned, sign: signed } = golden.envelope;
    const sealed = unb64(pinned.sealed);
    const signPub = unb64(golden.envelope.sign_pub);
    const refused = /not a P-256 public key/;
    const seen = await recordingPoints(async () => {
      for (const [what, point] of Object.entries(
        badPoints(sealed.slice(0, 65)))) {
        const envelope = new Uint8Array([...point, ...sealed.slice(65)]);
        await assert.rejects(open(kp, pinned.context, envelope), refused,
          "open: " + what);
      }
      for (const [what, point] of Object.entries(badPoints(kp.boxPub))) {
        await assert.rejects(seal(point, "ctx", new Uint8Array(1)), refused,
          "seal: " + what);
      }
      for (const [what, point] of Object.entries(badPoints(signPub))) {
        assert.equal(await verify(point, signed.context,
          unb64(signed.message), unb64(signed.signature)), false,
        "verify: " + what);
      }
    });
    assert.deepEqual(seen, []);
  });

test("a key of the wrong length is refused", async () => {
  for (const length of [0, 1, 33, 64, 66]) {
    const point = new Uint8Array(length);
    point.set(kp.boxPub.slice(0, length));
    await assert.rejects(seal(point, "ctx", new Uint8Array(1)),
      /not a P-256 public key/, length + " bytes");
  }
});

test("points WebCrypto makes, and the curve's at x = 0 and y = 1, are " +
  "taken",
  async () => {
    const one = new Uint8Array(32);
    one[31] = 1;
    await seal(new Uint8Array([4, ...lowX, ...one]), "ctx",
      new Uint8Array(1));
    const root = bytesOf("66485c780e2f83d72433bd5d84a06bb6" +
      "541c2af31dae871728bf856a174f93f4");
    await seal(new Uint8Array([4, ...new Uint8Array(32), ...root]), "ctx",
      new Uint8Array(1));
    for (let i = 0; i < 50; i++) {
      const mine = await generate();
      const sealed = await seal(mine.boxPub, "ctx", new Uint8Array([i]));
      assert.deepEqual(await open(mine, "ctx", sealed), new Uint8Array([i]));
    }
  });

test("a key is read as the bytes it is, in any view or buffer", async () => {
  const message = new Uint8Array([7]);
  const padded = new Uint8Array(80);
  padded.set(kp.boxPub, 5);
  // A buffer of a class whose constructor takes the bytes.
  class Held extends ArrayBuffer {
    constructor(bytes) {
      super(bytes.length);
      new Uint8Array(this).set(bytes);
    }
  }
  for (const [what, key] of Object.entries({
    "a buffer": kp.boxPub.slice().buffer,
    "a buffer of a class of its own": new Held(kp.boxPub),
    "a DataView with an offset": new DataView(padded.buffer, 5, 65),
    "a Buffer with an offset": Buffer.from(padded.buffer, 5, 65),
  })) {
    assert.deepEqual(await open(kp, "ctx", await seal(key, "ctx", message)),
      message, what);
  }
  // 65 numbers that are a point, in 130 bytes that are not.
  await assert.rejects(seal(Uint16Array.from(kp.boxPub), "ctx", message),
    /not a P-256 public key/);
});

test("a keypair is refused when either public half is not a key", () => {
  const signPub = unb64(golden.envelope.sign_pub);
  const boxPub = kp.boxPub;
  const refused = /not a P-256 public key/;
  for (const [what, point] of Object.entries({
    ...badPoints(signPub),
    "another first byte": new Uint8Array([5, ...signPub.slice(1)]),
    "a byte short": signPub.slice(0, 64),
    "a byte long": new Uint8Array([...signPub, 0]),
  })) {
    assert.throws(() => importKeypair(golden.envelope.keypair, point, boxPub),
      refused, "sign: " + what);
    assert.throws(() => importKeypair(golden.envelope.keypair, signPub, point),
      refused, "box: " + what);
  }
});

test("a keypair's public halves may be plain arrays, as JSON keeps them",
  async () => {
    const signPub = unb64(golden.envelope.sign_pub);
    const read = importKeypair(golden.envelope.keypair, [...signPub],
      [...kp.boxPub]);
    assert.deepEqual(read.signPub, signPub);
    const message = new Uint8Array([7]);
    const signature = await sign(read, "ctx", message);
    assert.equal(await verify(read.signPub, "ctx", message, signature), true);
    assert.deepEqual(await open(read, "ctx",
      await seal(read.boxPub, "ctx", message)), message);
  });

test("a key to seal to or verify with is bytes, and not numbers that wrap " +
  "to them",
  async () => {
    const { context, message, signature } = golden.envelope.sign;
    const signPub = unb64(golden.envelope.sign_pub);
    const wrapped = (point) => Array.from(point, (byte) => byte + 256);
    for (const given of [wrapped, (point) => [...point], () => 65,
      () => undefined]) {
      assert.equal(await verify(given(signPub), context, unb64(message),
        unb64(signature)), false);
      await assert.rejects(seal(given(kp.boxPub), "ctx", new Uint8Array(1)),
        /not a P-256 public key/);
    }
  });
