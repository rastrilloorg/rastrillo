// The entry of noble-pq-0.7.1.mjs: what pq.mjs falls back to where a
// browser has no native primitive, or has one that fails its known
// answers. Only what is exported here is in the bundle, so a name
// added here is a change to what every app serves: RECORD.md says how
// the bundle is made again, and the reference page what it is for.
//
// ml_kem1024_p384 is noble's own hybrid. The package does not use it:
// it composes the hybrid itself, over WebCrypto's P-384 (pq.mjs says
// why). It is here for the tests, as a third opinion on the vectors.
export { ml_kem1024 } from "@noble/post-quantum/ml-kem.js";
export { ml_dsa65 } from "@noble/post-quantum/ml-dsa.js";
export { ml_kem1024_p384 } from "@noble/post-quantum/hybrid.js";
export { sha3_256, shake256 } from "@noble/hashes/sha3.js";
import { p384 } from "@noble/curves/nist.js";

// p384PublicKey is the uncompressed point, 97 bytes, of a 48-byte
// big-endian scalar in [1, n-1], for a browser that cannot derive it.
export function p384PublicKey(scalar) {
  return p384.getPublicKey(scalar, false);
}
