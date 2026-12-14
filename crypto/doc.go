// Package crypto seals data to a public key, signs data, and provides
// symmetric encryption. Every operation uses a context string supplied by
// the caller.
//
// There are two versions. Use v2 for anything new. Its sealing and signing
// functions are `SealV2`, `OpenV2`, `SignV2`, and `VerifyV2`; `KeyID` and
// the keys from `GenerateV2` also belong to v2. v1 is P-256 throughout and
// stays so that data it sealed and signed can still be read. See Legacy
// (v1) below. The symmetric half (`Derive`, `NewKey`, `SealSym`,
// `OpenSym`, `DeriveInvite`, `WrapKey`, `UnwrapKey`) belongs to both and
// is not legacy.
//
// # v2
//
// v2 uses post-quantum cryptography. Sealing uses HPKE (RFC 9180) in base
// mode with the hybrid KEM MLKEM1024-P384, HKDF-SHA256, and AES-256-GCM,
// as Go's `crypto/hpke` implements them. An envelope stays secret unless
// ML-KEM-1024 and ECDH P-384 are both broken. Signing uses ML-DSA-65 (FIPS
// 204) alone, from `crypto/mldsa`.
//
//	SealV2/OpenV2    02 01 ‖ enc(1665) ‖ AES-256-GCM ciphertext
//	SignV2/VerifyV2  02 02 ‖ ML-DSA-65 signature(3309)
//	box public key   02 01 ‖ ML-KEM-1024 key(1568) ‖ P-384 point(97)
//	sign public key  02 02 ‖ ML-DSA-65 public key(1952)
//	KeyID            SHA-256("rastrillo/crypto/v2/key-id" ‖ 00 ‖ key)
//	stored keypair   {"v":2,"sign_seed":"…","box_seed":"…"}
//
// The first byte is the version and the second is the suite. A later
// algorithm change gets a new suite byte; it does not change the meaning
// of these bytes. A sealed envelope is 1,683 bytes longer than its
// plaintext. A signature is 3,311 bytes. Recheck any size cap based on
// v1's 93 and 64.
//
// A `SignKey` and a `BoxKey` are separate keys. Each uses its own 32-byte
// seed, and the seed is the whole private key. `MarshalKeypairV2` writes
// the two seeds in lower-case hex, and `UnmarshalKeypairV2` reads that
// exact document and no other spelling of it. A public key travels as its
// tagged bytes. `KeyID` gives a 32-byte name for one.
//
// SealV2 binds every public input. HPKE's info is
//
//	"rastrillo/crypto/v2/seal" ‖ 00 ‖ be32(len(context)) ‖ context
//	‖ be32(32) ‖ KeyID(recipient)
//
// and the AEAD's associated data is
//
//	"rastrillo/crypto/v2/seal-aad" ‖ 00 ‖ be32(2) ‖ 02 01
//	‖ be32(1665) ‖ enc ‖ be32(len(aad)) ‖ aad
//
// Here, `be32` encodes a length in four big-endian bytes. An envelope
// opens only with the key it was sealed to, under the context and AAD used
// to seal it, and only as the bytes `SealV2` returned. `OpenV2` refuses a
// change to any byte. A context is 1 to 255 bytes of printable ASCII with
// no space. The AAD is at most 65,536 bytes, and the plaintext is at most
// 16 MiB. Seal bulk data with `SealSym`, and its key with `SealV2`.
//
// What `SealV2` does not do:
//
//   - Tell you who sealed. Anybody can seal to a public key. If the
//     recipient must know the sender, sign the message with SignV2 and
//     seal the message and signature together. Put the recipient's KeyID
//     in what is signed, or the recipient can seal the signed message
//     again to somebody else and pass it off as meant for them.
//   - Protect against later theft of the recipient's key: an envelope kept
//     by an attacker opens whenever the key is stolen. It is the caller's
//     job to rotate keys.
//   - Bind an envelope to one key. Somebody who holds two recipients'
//     seeds can build one envelope that opens for both, to different
//     plaintexts. If it matters that an envelope could open only one way,
//     sign inside it as above.
//   - Seal a stream. One envelope holds one message.
//
// Sealing one plaintext twice gives two envelopes, so an envelope's bytes
// cannot serve as a deduplication key. v2 removes a second spelling of one
// envelope.
//
// `SignV2` signs the message as given, with the context as FIPS 204's
// context string. It is hedged: signing one message twice gives two
// signatures, and both verify, so signature bytes identify nothing. Only
// someone with the key can make a signature that verifies. `VerifyV2` lets
// the key's tag choose the algorithm, never the signature's.
//
// `testdata/golden-v2.json` defines the two suites. MLKEM1024-P384 rests
// on drafts (`draft-ietf-hpke-pq`,
// `draft-irtf-cfrg-concrete-hybrid-kems`). The vectors are the contract. A
// C program over OpenSSL wrote them after recomputing the published vectors:
// draft-ietf-hpke-pq's, RFC 9180's own dataset, the concrete-hybrid-kems
// draft's, and the ACVP samples for ML-KEM-1024 and ML-DSA-65.
// This package and its other implementations must pass them. If a Go
// release changes a byte of the suite, the tests fail. Use a new suite
// byte.
//
// # Legacy (v1)
//
// `Generate`, `Seal`, `Open`, `Sign`, `Verify`, `Keypair`,
// `MarshalKeypair`, and `UnmarshalKeypair` are v1. It uses P-256 alone.
// The v2 spec (`docs/superpowers/specs/2026-12-04-crypto-v2-design.md`)
// does not trust P-256 for new work because data sealed with `Seal` can
// remain stored until someone can open it. v1's bytes never change, and
// `Open` and `Verify` stay for existing data.
//
//	Seal/Open    ephPub(65, uncompressed point) ‖ iv(12)
//	             ‖ AES-256-GCM ciphertext
//	Sign/Verify  ECDSA P-256 over SHA-256(context ‖ 0x00 ‖ msg),
//	             raw r‖s (32+32, zero-padded)
//
// A v1 sealed blob is not unique, so never use its bytes to stand for
// its plaintext: not as a dedupe or cache key, and not to detect a
// replay. A signature over a blob is fine, since it covers those exact
// bytes. The ephemeral public key is in neither the HKDF input nor the
// GCM associated data, and negating its Y coordinate leaves the ECDH
// shared X unchanged. So anyone holding a blob can write a second byte
// string that opens to the same plaintext, without any key.
// Confidentiality and integrity of the plaintext hold. v2 binds the
// key, which is the fix (#419).
//
// v1 is byte-compatible with keymail's `crypto.go`, amadan's
// `internal/envelope` and `internal/repokey`, and seapointish's
// `internal/seal`. These are the three hand-rolled copies it replaced.
// `testdata/golden.json` is amadan's pinned fixture. See `amadan
// docs/superpowers/specs/2026-08-03-rastrillo-crypto-prompt.md`. v1 and
// its JS twin (`js/crypto.mjs`, see JS) must pass it. In this module,
// keyring's grants and vault's handoff still seal with v1. assertion,
// granttoken, rootcall, roster, and sessions still sign with it. Each
// moves to v2 in a change of its own.
//
// # JS
//
// `JS` and `JSV2` return the package's JavaScript twins as ES modules
// that use WebCrypto. An app serves them. `JS` is one file for v1 and
// the symmetric functions. `JSV2` has v2's four files, served under one
// path, with no build step. Each twin must pass the same vectors as
// this package.
//
// The v2 twin uses the browser's own ML-KEM-1024 and ML-DSA-65 where
// available, and otherwise uses a fallback: `@noble/post-quantum` 0.7.1,
// bundled into one file. `js/vendor/RECORD.md` says how to build it
// again. Each backend is used only after it gives known answers from
// the vectors, some of which it must refuse to give. Sealing and signing
// are checked separately. If the fallback fails too, or did not load,
// every call that needs the primitive it was for throws.
// Nothing is sealed, opened, signed or verified by code that has not
// passed. A fallback file that did not arrive, was not the file, or
// failed as it was imported is fetched again at the next call, and the
// error's reload is true. Every other failure is kept until the page is
// reloaded.
//
// What the fallback costs:
//
//   - Pure JavaScript is not constant-time. Its `BigInt` and
//     typed-array operations can vary in timing under a compiler that
//     changes the generated code. Another tab, process or virtual
//     machine on the same hardware that can measure timing or cache
//     effects may learn bits of a secret. The twin makes no claim to
//     resist that. The fallback has not been independently audited.
//     Native primitives are preferred for these reasons.
//   - Without native ML-KEM and ML-DSA that pass, decapsulating and
//     signing run in JavaScript at every call. A box key's P-384 scalar
//     is multiplied in JavaScript once for each key loaded whenever
//     (await backends()).p384Point is "noble". That is so when neither
//     of the two native methods the twin tries gives a right public
//     point, and also when the KEM made from the browser's own parts
//     fails its known answers: the twin then takes the point, ML-KEM and
//     SHA-3 from the fallback. The ECDH itself is always the browser's.
//   - A seed held as a Uint8Array can be zeroed by the caller. One that
//     was ever a hex string cannot. The twin keeps what it derived from
//     a key for as long as the key object is reachable.
//   - The server serves this JavaScript. The twin holds the fallback
//     file to its hash, as below. Nothing holds the twin or the page:
//     they have exactly the trust of every other script the app serves.
//
// The twin does not import the fallback from its address. It fetches
// the file, runs it only if its SHA-256 is the one written in pq.mjs,
// which a test here holds to the embedded file, and runs those bytes
// from a blob: address. So the fallback that runs in a page is, byte
// for byte, the one this package was built with, whatever a server, a
// cache or the page's import map did with the file's own address. A
// page's Content-Security-Policy has to allow that file, which the
// default one does not: JSV2CSPAllow adds its hash to script-src-elem,
// for Options.CSPAllow, and allows no other script. A module worker
// needs a policy of its own. Without it, or with a file that is not the
// one, every call that needs the fallback throws and says which.
//
// # Symmetric
//
// The symmetric functions are shared by both versions and already use
// 256-bit keys:
//
//	SealSym/OpenSym  iv(12) ‖ AES-256-GCM ciphertext
//	Derive           HKDF-SHA256, salt=nil, info=context, 32 bytes
//	DeriveInvite     id/wrapKey/claimSecret = Derive(T, context +
//	                 "-id"/"-wrap"/"-claim"), claimHash = hex
//	                 SHA-256(claimSecret); WrapKey/UnwrapKey = SealSym
//	                 in base64url
//
// `WrapKey`, `UnwrapKey`, and `DeriveInvite` (`invite.go`) were added
// after a consumer fixed their contract. eleven's messenger did so
// (`internal/e2ee`, `crypto.js deriveInvite`), and `testdata/invites.json`
// carries its vectors verbatim. The context `"lchat-invite"` reproduces
// its wire format byte for byte.
package crypto
