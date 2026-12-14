// v2-vectors.mjs holds the JavaScript twin to crypto/testdata/
// golden-v2.json, one section of the file at a time. It is test
// support and is not served: golden-v2.test.mjs runs it in Node for
// each backend, and the browser test runs the same checks in a page,
// so that what a browser is held to is what Node is held to.
//
// A section takes a run, made by newRun, and reports each thing that
// is wrong through run.check. Nothing here knows node:test or a DOM.
import {
  SEAL_OVERHEAD, SIGNATURE_LENGTH, internals, withBackends,
} from "./crypto-v2.mjs";
import { concat, equal, readSeedStream, unhex } from "./pq.mjs";

const encoder = new TextEncoder();
const subtle = globalThis.crypto.subtle;

export function hex(value) {
  return Array.from(value, (byte) => byte.toString(16).padStart(2, "0"))
    .join("");
}

// codeOf is the code of the error an attempt throws, or "" for none.
async function codeOf(attempt) {
  try {
    await attempt();
  } catch (error) {
    return error?.code ?? error?.name ?? "an error";
  }
  return "";
}

// The file's names for the refusals are this twin's error codes, but
// for a recipient that is no box key.
const codeFor = (name) => (name === "recipient" ? "public_key" : name);

// newRun gathers what a section needs.
//
//   golden     the parsed file
//   pq         backends from selectBackends
//   shake256   (bytes, length) => bytes, for fixtures: an
//              implementation from outside the code under test where
//              the environment has one
export async function newRun({ golden, pq, shake256 }) {
  const api = withBackends(pq);
  const using = await pq.report();
  const failures = [];
  const large = new Map();
  const run = {
    golden, pq, api, using, failures, shake256,
    // Whether this backend can be handed the randomness of a vector:
    // only noble's ML-KEM and ML-DSA take it.
    injects: using.kem === "composed" && using.mlkem === "noble",
    deterministic: using.mldsa === "noble",
    check(right, what) {
      if (right !== true) failures.push(what);
    },
    fixture: (label, length) => shake256(
      encoder.encode("rastrillo/crypto/v2/vectors/" + label), length),
    boxes: new Map(),
    signers: new Map(),
  };
  // value is a member the file gives whole, as hex, or by the name of
  // a large value.
  run.value = (vector, member) => {
    const name = vector[member + "_large"];
    if (name === undefined) return unhex(vector[member]);
    if (vector[member] !== undefined) {
      throw new Error(`${member} is given whole and as ${name}`);
    }
    return run.large(name);
  };
  // large builds a large value as its recipe says, once, and refuses
  // one whose length or SHA-256 is not the file's: a value built wrong
  // here never reaches the code under test.
  run.large = (name) => {
    if (!large.has(name)) large.set(name, buildLarge(run, name));
    return large.get(name);
  };
  for (const vector of golden.keys.box) {
    run.boxes.set(vector.name, await api.boxKeyFromSeed(unhex(vector.seed)));
  }
  for (const vector of golden.keys.sign) {
    run.signers.set(vector.name,
      await api.signKeyFromSeed(unhex(vector.seed)));
  }
  return run;
}

async function buildLarge(run, name) {
  const vector = run.golden.large.find((entry) => entry.name === name);
  if (vector === undefined) throw new Error("no large value " + name);
  let built;
  if (vector.fixture !== undefined) {
    built = await run.fixture(vector.fixture, vector.length);
  } else if (vector.sealed !== undefined) {
    const recipe = vector.sealed;
    const key = await subtle.importKey("raw", unhex(recipe.key), "AES-GCM",
      false, ["encrypt"]);
    const ciphertext = new Uint8Array(await subtle.encrypt({
      name: "AES-GCM", iv: unhex(recipe.base_nonce),
      additionalData: unhex(recipe.aead_aad), tagLength: 128,
    }, key, await run.large(recipe.plaintext)));
    built = concat([0x02, 0x01], unhex(recipe.enc), ciphertext);
  } else {
    built = (await run.large(vector.retagged.of)).slice();
    built.set(unhex(vector.retagged.tag));
  }
  const sum = hex(new Uint8Array(await subtle.digest("SHA-256", built)));
  if (built.length !== vector.length || sum !== vector.sha256) {
    throw new Error(`large value ${name}: built ${built.length} bytes ` +
      `with SHA-256 ${sum}, and the file has ${vector.length} bytes ` +
      `with ${vector.sha256}`);
  }
  return built;
}

// withRandomness is the backends with one vector's randomness in the
// place of the browser's, to reproduce the vector's enc and sealed.
function withRandomness(pq, randomness) {
  return {
    ...pq,
    async kem() {
      const kem = await pq.kem();
      return {
        ...kem,
        encapsulate: (publicKey) => kem.encapsulate(publicKey, randomness),
      };
    },
  };
}

async function keys(run) {
  const { api, check, golden } = run;
  for (const vector of golden.keys.box) {
    const key = run.boxes.get(vector.name);
    check(hex(key.pub) === vector.public, `${vector.name}: public key`);
    check(hex(await api.keyId(key.pub)) === vector.key_id,
      `${vector.name}: key id`);
    const read = readSeedStream(await run.shake256(unhex(vector.seed), 256));
    check(read !== null && read.rejected === 0 &&
      hex(read.mlkemSeed) === vector.mlkem_seed &&
      hex(read.scalar) === vector.p384_scalar,
    `${vector.name}: the seed's expansion`);
    check(equal(await run.fixture(vector.name + "/seed", 32),
      unhex(vector.seed)), `${vector.name}: the seed is its fixture`);
  }
  for (const vector of golden.keys.sign) {
    const key = run.signers.get(vector.name);
    check(hex(key.pub) === vector.public, `${vector.name}: public key`);
    check(hex(await api.keyId(key.pub)) === vector.key_id,
      `${vector.name}: key id`);
  }
}

async function keypairJSON(run) {
  const { api, check, golden } = run;
  for (const vector of golden.keypair_json.valid) {
    for (const [form, document] of [["text", vector.json],
      ["bytes", encoder.encode(vector.json)]]) {
      const keypair = await api.unmarshalKeypairV2(document);
      check(equal(keypair.signPub, run.signers.get(vector.sign).pub) &&
        equal(keypair.boxPub, run.boxes.get(vector.box).pub),
      `the valid document, as ${form}, loads as its two keys`);
      check(api.marshalKeypairV2(keypair) === vector.json,
        `the valid document, as ${form}, is written back as it was`);
    }
  }
  for (const vector of golden.keypair_json.refused) {
    for (const [form, document] of [["text", vector.json],
      ["bytes", encoder.encode(vector.json)]]) {
      check(await codeOf(() => api.unmarshalKeypairV2(document)) ===
        "keypair", `keypair refused "${vector.why}", as ${form}: it loads`);
    }
  }
}

async function contextsRefused(run) {
  const { api, check, golden } = run;
  const box = run.boxes.get("box-a");
  const signer = run.signers.get("sign-a");
  const sealed = unhex(golden.seal.find((c) => c.name === "seal-key").sealed);
  const signed = golden.sign.find((c) => c.name === "sign-short");
  const message = unhex(signed.message);
  for (const { why, context } of golden.contexts_refused) {
    check(await codeOf(() => api.sealV2(box.pub, context, null, message)) ===
      "context", `context "${why}": sealV2`);
    check(await codeOf(() => api.openV2(box, context, null, sealed)) ===
      "context", `context "${why}": openV2`);
    check(await codeOf(() => api.signV2(signer, context, message)) ===
      "context", `context "${why}": signV2`);
    check(await api.verifyV2(signer.pub, context, message,
      unhex(signed.signature)) === false, `context "${why}": verifyV2`);
  }
}

async function publicKeys(run) {
  const { api, check, golden } = run;
  const context = "example/grant/v2";
  const signed = golden.sign.find((c) => c.name === "sign-short");
  for (const vector of golden.public_keys_accepted) {
    const pub = unhex(vector.public);
    check(hex(await api.keyId(pub)) === vector.key_id,
      `accepted "${vector.why}": key id`);
    const sealed = await api.sealV2(pub, context, null, Uint8Array.of(1));
    check(sealed.length === 1 + SEAL_OVERHEAD,
      `accepted "${vector.why}": sealing to it`);
  }
  for (const vector of golden.public_keys_refused) {
    const pub = unhex(vector.public);
    check(await codeOf(() => api.keyId(pub)) === "public_key",
      `refused "${vector.why}": it has a key id`);
    check(await codeOf(() => api.sealV2(pub, context, null, null)) ===
      "public_key", `refused "${vector.why}": sealV2 seals to it`);
    check(await api.verifyV2(pub, signed.context, unhex(signed.message),
      unhex(signed.signature)) === false,
    `refused "${vector.why}": verifyV2 verifies under it`);
  }
  for (const vector of golden.seal_refused) {
    check(await codeOf(() => api.sealV2(unhex(vector.public), context,
      null, null)) === "public_key", `seal refused "${vector.why}"`);
  }
}

// sealCase holds a seal case, or a limit case, to everything the file
// records of it.
async function sealCase(run, vector) {
  const { api, check } = run;
  const name = vector.name;
  const key = run.boxes.get(vector.recipient);
  const aad = await run.value(vector, "aad");
  const plaintext = await run.value(vector, "plaintext");
  const sealed = await run.value(vector, "sealed");
  const enc = unhex(vector.enc);
  const opened = await api.openV2(key, vector.context, aad, sealed);
  check(equal(opened, plaintext), `${name}: opens to its plaintext`);
  check(sealed.length === plaintext.length + SEAL_OVERHEAD,
    `${name}: the overhead`);
  check(equal(sealed.subarray(0, 2 + enc.length), concat([2, 1], enc)),
    `${name}: sealed begins 02 01 ‖ enc`);
  const info = internals.sealInfo(encoder.encode(vector.context),
    await api.keyId(key.pub));
  check(hex(info) === vector.info, `${name}: info`);
  const associated = internals.sealAAD(enc, aad);
  if (vector.aead_aad !== undefined) {
    check(hex(associated) === vector.aead_aad, `${name}: aead_aad`);
  }
  const schedule = await internals.schedule(unhex(vector.shared_secret),
    info);
  check(hex(schedule.key) === vector.key &&
    hex(schedule.baseNonce) === vector.base_nonce,
  `${name}: key and base_nonce from shared_secret`);
  const fresh = await api.sealV2(key.pub, vector.context, aad, plaintext);
  check(equal(await api.openV2(key, vector.context, aad, fresh), plaintext),
    `${name}: a fresh envelope opens`);
  check(!equal(fresh.subarray(0, 64), sealed.subarray(0, 64)),
    `${name}: a fresh envelope is the vector's`);
  if (run.injects) {
    const fixed = withBackends(withRandomness(run.pq, unhex(vector.ikm_e)));
    check(equal(await fixed.sealV2(key.pub, vector.context, aad, plaintext),
      sealed), `${name}: sealed, from ikm_e`);
  }
}

async function seal(run) {
  for (const vector of run.golden.seal) {
    await sealCase(run, vector);
    run.check(vector.sealed === "0201" + vector.enc + vector.ciphertext,
      `${vector.name}: sealed is 02 01 ‖ enc ‖ ciphertext`);
  }
}

async function openRefused(run) {
  const { api, check, golden } = run;
  for (const vector of golden.open_refused) {
    const got = await codeOf(() => api.openV2(
      run.boxes.get(vector.recipient), vector.context, unhex(vector.aad),
      unhex(vector.sealed)));
    check(got === vector.error, `open refused "${vector.why}" (from ` +
      `${vector.base}): ${got || "it opens"}, want ${vector.error}`);
  }
}

async function sign(run) {
  const { api, check, golden } = run;
  for (const vector of golden.sign) {
    const signer = run.signers.get(vector.key);
    const message = unhex(vector.message);
    const signature = unhex(vector.signature);
    check(await api.verifyV2(signer.pub, vector.context, message,
      signature) === true, `${vector.name}: verifies`);
    const fresh = await api.signV2(signer, vector.context, message);
    check(fresh.length === SIGNATURE_LENGTH && fresh[0] === 2 &&
      fresh[1] === 2 && await api.verifyV2(signer.pub, vector.context,
      message, fresh) === true, `${vector.name}: a fresh signature verifies`);
    if (!run.deterministic) continue;
    // noble signs hedged unless asked, and asked reproduces the bytes.
    const again = await api.signV2(signer, vector.context, message);
    check(!equal(fresh, again), `${vector.name}: signing is hedged`);
    const dsa = await run.pq.dsa();
    const key = await dsa.keygen(unhex(
      golden.keys.sign.find((k) => k.name === vector.key).seed));
    const exact = await dsa.sign(key, encoder.encode(vector.context),
      message, true);
    check(equal(concat([2, 2], exact), signature),
      `${vector.name}: the deterministic signature`);
  }
}

async function verifyRefused(run) {
  const { api, check, golden } = run;
  for (const vector of golden.verify_refused) {
    check(await api.verifyV2(unhex(vector.public), vector.context,
      unhex(vector.message), unhex(vector.signature)) === false,
    `verify refused "${vector.why}" (from ${vector.base}): it verifies`);
  }
}

async function kem(run) {
  const { check, golden } = run;
  const backend = await run.pq.kem();
  for (const vector of golden.kem) {
    const key = await backend.keygen(unhex(vector.seed));
    check(hex(key.publicKey) === vector.public, `${vector.name}: public`);
    check(hex(await backend.decapsulate(key, unhex(vector.enc))) ===
      vector.shared_secret, `${vector.name}: shared_secret`);
    for (const changed of vector.decapsulate) {
      let got;
      try {
        got = hex(await backend.decapsulate(key, unhex(changed.enc)));
      } catch {
        got = "an error";
      }
      const want = changed.error === true ? "an error"
        : changed.shared_secret;
      check(got === want, `${vector.name} "${changed.why}": ` +
        (got === "an error" ? got : "a secret that is not the file's"));
    }
    if (!run.injects) continue;
    const sent = await backend.encapsulate(unhex(vector.public),
      unhex(vector.ikm_e));
    check(hex(sent.enc) === vector.enc &&
      hex(sent.secret) === vector.shared_secret,
    `${vector.name}: enc and shared_secret, from ikm_e`);
  }
}

async function scalarRejection(run) {
  for (const vector of run.golden.scalar_rejection) {
    const read = readSeedStream(unhex(vector.stream));
    run.check(read !== null && read.rejected === vector.rejected &&
      hex(read.mlkemSeed) === vector.mlkem_seed &&
      hex(read.scalar) === vector.p384_scalar,
    `${vector.name}: ${vector.why}`);
  }
}

async function large(run) {
  for (const vector of run.golden.large) {
    try {
      await run.large(vector.name);
    } catch (error) {
      run.check(false, error.message);
    }
  }
}

async function limits(run) {
  for (const vector of run.golden.limits) await sealCase(run, vector);
}

async function refusalOrder(run) {
  const { api, check, golden } = run;
  for (const vector of golden.refusal_order.seal) {
    const got = await codeOf(async () => api.sealV2(unhex(vector.public),
      vector.context, await run.value(vector, "aad"),
      await run.value(vector, "plaintext")));
    check(got === codeFor(vector.error), `order of sealing "${vector.why}"` +
      `: ${got || "it seals"}, want ${vector.error}`);
  }
  for (const vector of golden.refusal_order.open) {
    const got = await codeOf(async () => api.openV2(
      run.boxes.get(vector.recipient), vector.context,
      await run.value(vector, "aad"), await run.value(vector, "sealed")));
    check(got === codeFor(vector.error), `order of opening "${vector.why}"` +
      `: ${got || "it opens"}, want ${vector.error}`);
  }
}

// One for each section the file describes. golden-v2.test.mjs checks
// that none is missing, so a section the generator adds fails there
// until something here reads it.
export const sections = {
  keys,
  keypair_json: keypairJSON,
  contexts_refused: contextsRefused,
  public_keys_accepted: publicKeys,
  public_keys_refused: publicKeys,
  seal_refused: publicKeys,
  seal,
  open_refused: openRefused,
  sign,
  verify_refused: verifyRefused,
  kem,
  scalar_rejection: scalarRejection,
  large,
  limits,
  refusal_order: refusalOrder,
};

// runSections runs every section once and returns what failed. skip
// leaves sections out by name, for a page that cannot afford the
// 16 MiB values.
export async function runSections(run, skip = []) {
  const ran = new Set();
  for (const [name, section] of Object.entries(sections)) {
    if (skip.includes(name) || ran.has(section)) continue;
    ran.add(section);
    try {
      await section(run);
    } catch (error) {
      run.failures.push(`${name}: threw ${error?.stack ?? error}`);
    }
  }
  return run.failures;
}
