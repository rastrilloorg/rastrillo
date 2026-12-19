# crypto v2: post-quantum sealing and signing

2026-12-04. Asked for by Paul after NSA's advisory of 1 December and
Filippo Valsorda's reading of it (https://words.filippo.io/nsa-advisory/).
Design only. Written by Claude Opus 5.5; reviewed independently by Fable
5.2 and gpt-6-Astra (both "approve after edits",
`~/amadan.net/oficina/polish-audit/contra-pq/review-{fable,astra}.md`);
revision 2 applies every finding from both and records Paul's decisions of
the same day (end of this spec). Revision 3 applies the second round
(Fable: approve; Astra: approve after edits; no P1, so reviews stop). Then it is built in the slices of
section 12.

The first consumer is Contra, whose own adoption spec is
`docs/superpowers/specs/2026-12-04-pq-v2.md` on carlos/contra branch
`spec/pq-v2`. The advisors' reports behind both specs are
`~/amadan.net/oficina/polish-audit/contra-pq/{fable,astra}.md`.

Marks: **[V]** verified here by reading source, `go doc`, the SDK interface or
`openssl list`; **[B]** believed, not checked. Nothing was built or run.

## The problem

`crypto` is entirely P-256 (package doc, `crypto/crypto.go`):

- `Seal`/`Open`: ephemeral ECDH P-256 → HKDF-SHA256 → AES-256-GCM,
  `ephPub(65) ‖ iv(12) ‖ ct`.
- `Sign`/`Verify`: ECDSA P-256 over SHA-256(context ‖ 0x00 ‖ msg), raw r‖s.

Under Filippo's reading of the advisory, 256-bit elliptic curves (P-256 and
the Curve25519 family) are suspect to a classical attack, P-384 and RSA-3072
"might be fine as an interim", and ML-KEM and ML-DSA are sound. Anything
sealed with `Seal` and stored is a harvest-now-decrypt-later target: the
ciphertext and the recipient's public key are both at rest.

`Seal` also has a second spelling (#419): the ephemeral point is in neither
the HKDF input nor the GCM AAD, so negating its Y gives a different byte
string that opens to the same plaintext. And `Seal` takes no caller AAD,
which is why Contra's grants had to put every binding inside a signed
payload (Contra decision 15).

Two smaller facts found while writing this:

- v1 signatures have a second spelling too: ECDSA accepts both (r, s) and
  (r, n−s), and Go's `ecdsa.Verify` does not normalise s **[B]**. Nothing in
  this repo keys on signature bytes. v2 does not make signatures unique
  either (section 2): hedged ML-DSA gives many valid signatures per
  message, so signature bytes never identify a message in any version.
- The Makefile holds the gate on Go 1.26 "deliberately" because x/tools
  before v0.50.0 could not read 1.27 export data. go.mod now requires
  x/tools v0.53.0 **[V]**, so that blocker is gone; the comment is stale.

## Paul's rulings (2026-12-04), which this spec works within

1. Sealing is hybrid ML-KEM-1024 + ECDH P-384 as **standard HPKE (RFC 9180)
   with the MLKEM1024-P384 KEM that Go 1.27's `crypto/hpke` implements**,
   not a home-made combiner. Every public input is bound, caller AAD is
   supported, and #419 is fixed.
2. Signatures are **ML-DSA-65 alone**, with FIPS 204 context strings for
   domain separation, seed-derived where the caller derives from a seed.
3. (Contra) Account Key and recovery code stay 128-bit.
4. Browsers: native WebCrypto ML-KEM/ML-DSA where present (feature-detected;
   Chrome 155+), otherwise **one vendored, pinned noble-post-quantum file**
   with its exact version, hash and audit status recorded and checked
   against OpenSSL-generated vectors. P-384 ECDH is native WebCrypto
   everywhere. No build step, no CDN.

   Refined the same day, once both reviewers found that upstream ships no
   standalone file (section 5.3): the file is **a reproducible single-file
   ESM bundle we build once** from pinned npm packages, with the bundler,
   its version, the exact command, every input hash, the licences and the
   output hash recorded, checked in CI, and verified against the OpenSSL
   vectors. Apps vendor it with no build step.

Also decided with both advisors: rastrillo crypto v2 first, Contra adopts;
separate sign and KEM keys; the symmetric layer stays (AES-256-GCM,
HKDF-SHA256, SealSym, Derive); Go 1.27.x in rastrillo; OpenSSL ≥ 3.5 for
vectors; a version and suite byte in every envelope, signature and key so
the next change is versioned.

## v2 in one table

| | v1 (kept, legacy) | v2 |
|---|---|---|
| Seal | ECDH P-256, HKDF-SHA256, AES-256-GCM, no AAD | HPKE base mode, KEM MLKEM1024-P384 (0x0051), KDF HKDF-SHA256 (0x0001), AEAD AES-256-GCM (0x0002), caller AAD |
| Seal layout | `ephPub(65) ‖ iv(12) ‖ ct` | `02 01 ‖ enc(1665) ‖ ct` |
| Seal overhead | 93 bytes | 1,683 bytes |
| Sign | ECDSA P-256, SHA-256(ctx ‖ 0 ‖ msg) | ML-DSA-65, pure, hedged, FIPS 204 ctx |
| Signature | 64 bytes, raw r‖s | `02 02 ‖ sig(3309)` = 3,311 bytes |
| Sign public key | 65-byte point | `02 02 ‖ pk(1952)` = 1,954 bytes |
| Box public key | 65-byte point | `02 01 ‖ pk(1665)` = 1,667 bytes |
| Private keys | two P-256 scalars, hex JSON | two 32-byte seeds, hex JSON with `"v":2` |
| Second spelling of one envelope | yes (#419) | no |
| Second valid signature for one message | yes (ECDSA's s; random k) | yes, by design (hedged); no forgery without the key |
| Symmetric (`Derive`, `SealSym`, `OpenSym`, `NewKey`, invites) | unchanged | unchanged, shared |

## 1. Sealing

### 1.1 Mode: HPKE base

Base mode (`mode_base`, 0x00). The alternatives:

- **Auth mode** needs a KEM with `AuthEncap`, which only DH-based KEMs have.
  draft-ietf-hpke-pq's ML-KEM and hybrid KEMs do not, and Go's `crypto/hpke`
  implements no auth mode at all **[V, `go doc crypto/hpke`: `NewSender(pk,
  kdf, aead, info)` only]**. Even with a DH KEM, auth mode's sender
  authentication would rest on P-384 alone, so it would not be post-quantum,
  and it is open to key-compromise impersonation by design.
- **PSK mode** needs a secret both sides already share. None of our uses
  has one; where one exists, `SealSym` is the tool.

Where the recipient must know who sealed, the caller signs with ML-DSA-65
and seals `message ‖ signature` (sign-then-seal), binding the recipient's
key id inside the signed bytes so the recipient cannot re-seal the signed
message to somebody else and pass it off as addressed to them. Contra's
grants already do exactly this (`recipient_fingerprint`). v2 documents the
pattern; it does not add a combined helper, because each caller's signed
format already exists and a second canonical format would be one more
thing to pin.

### 1.2 Suite

| Part | Choice | HPKE id |
|---|---|---|
| KEM | MLKEM1024-P384, draft-ietf-hpke-pq, combiner per draft-irtf-cfrg-concrete-hybrid-kems-04 | 0x0051 |
| KDF | HKDF-SHA256 | 0x0001 |
| AEAD | AES-256-GCM | 0x0002 |

The KEM, exactly as Go 1.27.3 implements it **[V, `src/crypto/hpke/pq.go`]**:

- **Private key**: a 32-byte seed. `SHAKE256(seed)` is read in order: 64
  bytes for ML-KEM-1024 (`d ‖ z`, FIPS 203 `KeyGen_internal`), then 48-byte
  candidates for the P-384 scalar until one is in [1, n−1]. A rejection has
  probability below 2^-190, so no vector can exercise it; every twin must
  still read the next 48 bytes of the same stream, as Go does, rather than
  fail. (draft-04 is loose here; Go is the reference.)
- **Public key** (Nek 1665): ML-KEM-1024 encapsulation key (1568) ‖ P-384
  uncompressed point (97).
- **Encapsulation** (Nenc 1665): ML-KEM-1024 ciphertext (1568) ‖ P-384
  ephemeral uncompressed point (97).
- **Shared secret**: `SHA3-256(ss_MLKEM ‖ ss_P384 ‖ ct_P384 ‖ ek_P384 ‖
  "MLKEM1024-P384")`, where `ss_P384` is the **X coordinate only** (48
  bytes), as draft-04 §3.1.1 says and as WebCrypto's ECDH `deriveBits` and
  Go's `ecdh` return **[V draft text; V Go source]**.

**Why HKDF-SHA256 and not HKDF-SHA384.** The ruling keeps the symmetric
layer on SHA-256, and this is the one hash the whole family already pins.
The published MLKEM1024-P384 test vector in draft-ietf-hpke-pq uses KDF
0x0002 and AEAD 0x0002 **[V, Go's `testdata/hpke-pq.json`]**, so no
published vector covers our exact triple. That is acceptable because the
two halves are checked separately (section 6): the KEM against the
published vector's `shared_secret`, and the SHA-256 key schedule against
the DHKEM(P-256, HKDF-SHA256), AES-256-GCM base-mode vector (0x0010,
0x0001, 0x0002). That vector is in the CFRG companion JSON that Go copies
as `testdata/rfc9180.json`, not in RFC 9180's printed appendix. The KEM's
secret is 32 bytes, so SHA-384 would add no strength (Fable). Paul
confirmed SHA-256 (decision 1, end of spec).

**Suite 0x01 is defined by our vectors, not by an RFC.** MLKEM1024-P384
rests on two drafts (draft-ietf-hpke-pq, draft-irtf-cfrg-concrete-hybrid-kems).
So `golden-v2.json` is the definition of suite 0x01, pinned with the
draft revisions and vector-file hashes it was checked against (section 6).
If a future Go release, a browser or a draft revision changes a single
byte of MLKEM1024-P384, the gate fails; the answer is a new suite byte
with its own vectors, never a quiet change to 0x01.

### 1.3 Wire format

```
sealed = 0x02 (version) ‖ 0x01 (suite) ‖ enc (1665) ‖ ct (len(plaintext) + 16)
```

One message per HPKE context, sequence 0, so the AEAD nonce is HPKE's
`base_nonce` and no nonce travels. Go: `hpke.NewSender` then
`Sender.Seal(aad, plaintext)`, and `hpke.NewRecipient` then
`Recipient.Open(aad, ct)`. Not the one-shot `hpke.Seal`/`hpke.Open`, which
take no AAD **[V]**.

### 1.4 Binding every public input

```
key_id(pub) = SHA-256("rastrillo/crypto/v2/key-id" ‖ 0x00 ‖ pub)
              where pub is the tagged public key, 1,667 or 1,954 bytes

info = "rastrillo/crypto/v2/seal" ‖ 0x00
       ‖ be32(len(context)) ‖ context
       ‖ be32(32) ‖ key_id(recipient box public key)

aad  = "rastrillo/crypto/v2/seal-aad" ‖ 0x00
       ‖ be32(2) ‖ 0x02 0x01
       ‖ be32(1665) ‖ enc
       ‖ be32(len(caller_aad)) ‖ caller_aad
```

`context` is 1 to 255 bytes, each 0x21 to 0x7e (printable ASCII, no space
or NUL), the same rule as an ML-DSA context so one string can serve both.
`caller_aad` is 0 to 65,536 bytes and the plaintext 0 to 16 MiB
(`ErrTooLargeV2` above that: v2 seals keys and messages, and bulk data
belongs under `SealSym` with a sealed key). Length prefixes make both encodings
injective; the domain tags keep them from being confused with any other
length-prefixed structure.

What each input is bound by:

| Public input | Bound by |
|---|---|
| Version and suite | AAD, and parsing (an unknown pair is refused before any key work) |
| Context | `info`, so the key schedule differs per context |
| Recipient public key, all of it | `key_id` in `info`; its P-384 half also in the KEM combiner |
| Ephemeral P-384 point | KEM combiner (`ct_P384`) and AAD |
| ML-KEM ciphertext | ML-KEM's re-encryption check (a changed ciphertext decapsulates to an unrelated key), and AAD |
| Caller AAD | AAD |

**#419 is fixed by construction.** Negating the ephemeral Y changes
`ct_P384`, so the combiner gives a different key, and it changes `enc` in
the AAD; either alone makes GCM refuse. Every single-byte change to a v2
envelope fails. The AAD binding of `enc` is belt and braces: it makes
uniqueness a property a reviewer can check in one line, without an
argument about KEM binding notions.

A sealed blob is still not a deduplication key: sealing the same plaintext
twice gives two blobs. What v2 removes is a second spelling of *one* blob.

### 1.5 Opening

1. Exactly `0x02 0x01`, or `ErrUnsupportedV2` (a distinct error, so an app
   can say "made by a newer version" rather than "tampered").
2. Length at least 2 + 1665 + 16.
3. Parse `enc`: the P-384 half must be an uncompressed (0x04) point on the
   curve and not the identity (`ecdh.P384().NewPublicKey` refuses the rest).
4. Decapsulate. ML-KEM never fails here (implicit rejection); a wrong key
   or a forged ciphertext surfaces at step 6.
5. Key schedule with `info`.
6. AES-256-GCM open with `aad`. Any failure after step 2 is one opaque
   error.

### 1.6 What v2 sealing does not do

- Authenticate the sender (sign inside; 1.1).
- Protect against later theft of the recipient's private key: a harvested
  envelope opens with the key whenever it is stolen. Rotation is the
  caller's.
- **Commit to a key. No key commitment is claimed.** AES-GCM is not
  key-committing, and an attacker who controls two recipients' seeds knows
  both decapsulation outputs, the implicit-rejection secret included, so it
  can build one envelope that opens, to different plaintexts, under both
  (a GCM multicollision; Astra). Against honest recipients whose seeds the
  attacker does not hold this gives nothing, but a caller whose security
  depends on "this envelope could only have opened one way for anybody"
  must not rely on v2 for it: sign inside, binding the recipient's key id
  (1.1).
- Stream or seal several messages per context. Single-shot only; no
  `Export`.

## 2. Signing

- **Algorithm**: ML-DSA-65 (FIPS 204), pure (no pre-hash, no HashML-DSA).
  Ruling 2. Level 65 over 87: category 3 is ample for live-only uses, and
  signatures are 3,309 bytes rather than 4,627 (Astra's reasoning, Paul's
  ruling). No hybrid with ECDSA: every signature use in the family is
  live-only, so a classical leg buys little and doubles the formats.
- **Context**: the caller's context string becomes the FIPS 204 context
  `ctx` (1 to 255 printable ASCII bytes, 1.4's rule). The message is signed
  as given. v1's `SHA-256(context ‖ 0x00 ‖ msg)` pre-digest goes; the ctx
  does that job inside the standard.
- **Signing is hedged** (FIPS 204's default; Go's `PrivateKey.Sign`
  ignores its reader and randomises internally **[V]**). Hedged signing
  resists fault and side-channel attacks that deterministic signing does
  not. No deterministic signing is exposed; tests reach it through
  `mldsa.PrivateKey.SignDeterministic` directly.
- **Layout**: signature `0x02 0x02 ‖ sig(3309)`; public key
  `0x02 0x02 ‖ pk(1952)`; private key the 32-byte seed ξ
  (`mldsa.NewPrivateKey(MLDSA65(), seed)`).
- **Verification**: the *key's* tag chooses the algorithm, never the
  signature's. The signature's tag must equal the key's, lengths must be
  exact, then `mldsa.Verify(pk, msg, sig, &mldsa.Options{Context: ctx})`.
  Returns a bool, as v1 does.
- **Not unique.** ML-DSA is strongly unforgeable: without the key, nobody
  can make a new valid signature, even for a message already signed. But
  hedged signing deliberately gives many valid signatures for one message,
  so a signature's bytes identify nothing, exactly as in v1. The fuzz
  oracle (section 7) is written for that.

## 3. Keys

Sign and box keys are always separate, each from its own seed. Neither is
derived from the other, and one seed never feeds both.

| Key | Seed | Public | Notes |
|---|---|---|---|
| Sign (ML-DSA-65) | 32 bytes, ξ | 1,954 bytes tagged | Seed-derived where the caller derives from a seed (Contra's login keys) |
| Box (MLKEM1024-P384) | 32 bytes | 1,667 bytes tagged | Random in every known use |

**Input validation of public keys**: tag and exact length; for box keys,
`hpke.MLKEM1024P384().NewPublicKey` (FIPS 203 modulus check on the ML-KEM
half, on-curve check on the P-384 half) **[V]**; for sign keys,
`mldsa.NewPublicKey` (FIPS 204 has no validity check beyond decoding).

**MarshalKeypairV2** writes, and UnmarshalKeypairV2 accepts only:

```json
{"v":2,"sign_seed":"<64 lower-case hex>","box_seed":"<64 lower-case hex>"}
```

Unknown fields, duplicate members (at any case folding `encoding/json`
would merge), upper-case hex, other lengths and any `v` but 2 are refused. `UnmarshalKeypair` (v1) gains one check: a document with `"v":2`
is refused with "a v2 keypair: use UnmarshalKeypairV2" instead of the
confusing zero-scalar error it would give today. v1 documents keep loading
exactly as now. A v2 document holds 64 bytes of secret against v1's 64, so
files stay the same order of size.

## 4. Go API

New files beside `crypto.go`, each under the 400-line limit with functions
under 40 lines: `v2.go` (tags, lengths, `KeyID`, errors), `v2_keys.go`,
`v2_seal.go`, `v2_sign.go`. The names carry a `V2` suffix: greppable, and
the deprecation of the unsuffixed names later is a plain search.

```go
const (
	VersionV2 byte = 0x02
	SuiteSeal byte = 0x01 // HPKE base, MLKEM1024-P384, HKDF-SHA256, AES-256-GCM
	SuiteSign byte = 0x02 // ML-DSA-65, pure, hedged

	SeedLenV2         = 32
	BoxPublicKeyLenV2  = 2 + 1665
	SignPublicKeyLenV2 = 2 + 1952
	SignatureLenV2     = 2 + 3309
	SealOverheadV2     = 2 + 1665 + 16
)

var ErrUnsupportedV2 = errors.New("rastrillo/crypto: unsupported version or suite")
var ErrTooLargeV2 = errors.New("rastrillo/crypto: plaintext over 16 MiB")

type SignKey struct{ /* *mldsa.PrivateKey */ }
func NewSignKey() (*SignKey, error)
func SignKeyFromSeed(seed []byte) (*SignKey, error)
func (k *SignKey) Seed() []byte      // a copy
func (k *SignKey) Public() []byte    // tagged, 1,954 bytes

type BoxKey struct{ /* hpke.PrivateKey and its tagged public key */ }
func NewBoxKey() (*BoxKey, error)
func BoxKeyFromSeed(seed []byte) (*BoxKey, error)
func (k *BoxKey) Seed() []byte
func (k *BoxKey) Public() []byte     // tagged, 1,667 bytes

type KeypairV2 struct {
	Sign *SignKey
	Box  *BoxKey
}
func GenerateV2() (*KeypairV2, error)
func MarshalKeypairV2(kp *KeypairV2) ([]byte, error)
func UnmarshalKeypairV2(b []byte) (*KeypairV2, error)

func KeyID(pub []byte) ([32]byte, error) // either tagged public key

func SealV2(recipientBoxPub []byte, context string, aad, plaintext []byte) ([]byte, error)
func OpenV2(key *BoxKey, context string, aad, sealed []byte) ([]byte, error)

func SignV2(key *SignKey, context string, msg []byte) ([]byte, error)
func VerifyV2(signPub []byte, context string, msg, sig []byte) bool
```

Unchanged and not deprecated: `Derive`, `NewKey`, `SealSym`, `OpenSym`,
`DeriveInvite`, `WrapKey`, `UnwrapKey`. They are symmetric and already
256-bit.

The package doc is rewritten so the first thing an agent reads is v2; v1
moves to a "Legacy (v1)" section that keeps its byte format, the #419
note, and who still relies on it. `SKILL.md` gains the v2 lines and loses
nothing load-bearing (it is byte-budgeted; raise the ceiling if needed and
say why in its test).

**S3 as built (2026-12-05).** The API is the one above, with its
parameters spelt out as `skill/code.md` asks (`recipientPublic`,
`message`, `signature`). The package doc is in `doc.go`: `crypto.go` was 17
lines under the file limit, and the doc alone is 139. Building it settled
four things this spec left open and found four it had not seen. Each is
**[V]**: read from source or run.

Settled, and pinned by Go tests. They were not in `golden-v2.json` when
S3 landed: S4 added them to the generator (section 12; decided after
the review below; "S4 as built", under section 5):

1. **A stored keypair has one spelling.** `UnmarshalKeypairV2` reads no
   JSON. It matches the 164 bytes `MarshalKeypairV2` writes and refuses
   everything else: white space anywhere, a final newline included, the
   members in another order, a lone member in another case, an escape.
   That answers section 3's open cases and section 7's "not exactly
   canonical", and it leaves no JSON reader's view of duplicate members
   between a file and a private key. A twin compares bytes. An app that
   loads the document from where a person can touch it trims it first.
   The parser's errors never quote the document.
2. **Fewer than two bytes are refused, not unsupported.** 1.5 has the
   tag check before the length check, and the replay in discussion 551
   called an empty input unsupported. `OpenV2` gives `ErrUnsupportedV2`
   only when two tag bytes are there and are not `02 01`: no bytes are
   not a newer version's envelope. A v1 envelope begins `04` and so gets
   it, and `Open` (v1) refuses a v2 envelope.
3. **The 16 MiB ceiling holds on opening.** An envelope over
   2 + 1665 + 16 + 16 MiB is `ErrTooLargeV2`, after the tag check and
   before any key work, so that every twin agrees on what an envelope is.
4. **The caller's own mistakes come first.** A context that breaks 1.4's
   rule, or an AAD over 65,536 bytes, is refused by `SealV2` and `OpenV2`
   alike before the envelope is looked at, each with an error that says
   so. The one opaque error is for the envelope, the key and what they
   were bound to.

Found:

5. **Half of section 6's mutations for Go are not in rastrillo's code.**
   The combiner, the order SHAKE256 is read in and the modulus check are
   inside `crypto/hpke` and `crypto/mlkem`, and `v2_seal.go` only chooses
   them. So the done-gate mutates the standard library as well.
   `make crypto-v2-mutants` (`hack/crypto-v2-mutants.sh`) puts each mutant
   into the build with `go test -overlay`, and the standard library's in a
   copy of GOROOT, because go refuses an overlay over the module cache,
   where a fetched toolchain lives. It is 1.2's promise run for real:
   change a byte of what Go computes for the suite, and the gate fails.
   The tests fail on all 17 mutants of the list and on 17 more
   (discussions 579 and 581). The mutant of Go's own modulus check is
   caught by one test only, through the file's keys with a coefficient of
   q and above: a fuzz target that asks the same library what a key is
   cannot see it.
6. **`hpke.PrivateKey.Bytes` hands back the key's own slice** (`pq.go`:
   `return k.seed, nil`), where `mldsa.PrivateKey.Bytes` copies.
   `BoxKey.Seed` clones it, and both keys hand out copies of their public
   keys. Go also takes the steps of 1.5 in another order, ML-KEM first and
   the point after, which nothing a caller sees depends on.
7. **Section 7's property is close to a million operations.** Every
   single-bit flip, cut and added byte of the seven envelopes and of the
   five signatures, their messages and their keys is 977,974 opens and
   verifications, three and a half minutes of one core, more than half of
   it the 64 KiB message. A plain `go test` takes an even spread of 17,508
   and `RASTRILLO_CRYPTO_EXHAUSTIVE=1` takes all. All were refused, each
   with the error it is owed (discussion 579).
8. **The docs gate does not wait for S5.** Section 12 gives S3 no docs,
   but `internal/docsite` fails any exported symbol that its package's
   reference page does not name, and hub CI failed S3's first push on
   v2's 29. So S3 put v2 on `docs/site/reference/crypto.md`, v2 first and
   v1 as the legacy version; that page is prose for people and waits on
   its copy review. S4 must add `crypto.JSV2` there in the change that
   exports it, and take out the line saying the twin has no v2 yet.

The tests go beyond S3's row in one way. `kem` and `scalar_rejection` are
run in Go too, against `crypto/hpke`, `crypto/mlkem` and `crypto/ecdh`
directly, since rastrillo adds nothing there: the exact secret of ML-KEM's
implicit rejection, and for the streams only the range rule Go's loop
rests on. Each new test has been seen failing: 42 of the first 47 against
the code before the change, the five that no stub can fail by a change
planted in the file or by a mutant (discussion 578), and the one the
review added by mutants of its own.

**The review of S3** (gpt-6-Astra, discussion 581 on the hub) found no
cryptographic defect and no fault in the mutation gate, and two things
to change. Both are done.

1. **The sealing fuzz target refused correct limits.**
   `FuzzSealV2ThenOpenV2` required every input with a valid context to
   seal. A 65,537-byte AAD, or a plaintext of 16 MiB and one byte, is
   rightly refused and would have failed it, and no seed went near
   either limit. The target now models `SealV2`'s checks in their order
   (the context, the AAD, the plaintext), and it is seeded at both
   limits, one byte to each side of them, and with inputs that break two
   rules at once.
2. **The doc comments promised one error where there are several.**
   `OpenV2`'s said every failure but two was the one opaque error, and
   the reference page called any input not beginning `02 01`
   unsupported, which is not so of no bytes or of one. Both now give the
   order of refusal: no key, the context's form, the AAD's length, fewer
   than two bytes, the tag, the envelope's length, and then the opaque
   error. They also say that `ErrUnsupportedV2` describes two bytes
   nothing authenticates, and proves nothing about who wrote them.
   `TestV2RefusesInTheOrderItsDocsGive` holds the code to that order
   with inputs wrong in more than one way, and five mutants that swap
   the order fail it.

The review also settled what discussion 580 had left open: the four
cases above become vectors in S4, with an oversized envelope the
generator seals itself. The test here only adds a byte to a sealed one.

## 5. The JS twin

### 5.1 Files and how apps serve them

| File | Job | Rough size |
|---|---|---|
| `crypto/js/crypto-v2.mjs` | The API, the tagged formats, `info`/`aad`, the HPKE key schedule over WebCrypto HMAC-SHA256, AES-256-GCM | 250 lines |
| `crypto/js/pq.mjs` | Backend choice per primitive, the known-answer self-test, adapters over WebCrypto and noble | 200 lines |
| `crypto/js/vendor/noble-pq-0.7.1.mjs` | Our reproducible bundle of the pinned noble packages (5.3) | recorded at S4 |

`crypto-v2.mjs` imports `./pq.mjs`, which imports the vendored file with a
dynamic `import()` only when a native primitive is missing or fails its
self-test. A new `crypto.JSV2() fs.FS` holds the three files; an app serves
them under one mount, the same sibling-import contract `keyring` and
`vault` already use with `crypto.JS()`. `crypto.JS()` (v1) is unchanged.

The API mirrors Go, all bytes as `Uint8Array`:

```js
generateV2()                         // {signSeed, boxSeed, signPub, boxPub}
signKeyFromSeed(seed)                // {seed, pub}
boxKeyFromSeed(seed)                 // {seed, pub}
marshalKeypairV2(kp) / unmarshalKeypairV2(json)
keyId(pub)
sealV2(recipientBoxPub, context, aad, plaintext)
openV2(boxKey, context, aad, sealed)
signV2(signKey, context, msg)
verifyV2(signPub, context, msg, sig)  // false, never throws, on bad input
backends()                            // which backend each primitive uses, for diagnostics
```

The HPKE key schedule (RFC 9180 §5.1, `mode_base`, empty PSK) is about 60
lines: `LabeledExtract` and `LabeledExpand` over WebCrypto HMAC-SHA256
(WebCrypto's HKDF cannot run Extract alone), `suite_id = "HPKE" ‖ 0x0051 ‖
0x0001 ‖ 0x0002`, then `key` (32) and `base_nonce` (12).

### 5.2 Native first, per primitive

| Primitive | Native (WebCrypto, WICG modern algorithms) | Fallback |
|---|---|---|
| Whole KEM | `"MLKEM1024-P384"`, raw-seed (32) import, `encapsulateBits`/`decapsulateBits` | the composition below |
| ML-KEM-1024 | `"ML-KEM-1024"`, raw-seed (64, `d ‖ z`) import | noble `ml_kem1024` |
| P-384 ECDH | `ECDH` P-384, every browser | none needed |
| P-384 public point from the seed's scalar (keygen and key load only) | `SubtleCrypto.getPublicKey` (WICG) where supported; else PKCS#8 import without the public half, then export as JWK (Chromium accepts this; Safari did not when `p256.js` was written) | noble's P-384 |
| SHAKE256 (seed expansion), SHA3-256 (combiner) | `cSHAKE256` with empty N and S, `SHA3-256` digest | noble's sha3 |
| ML-DSA-65 | `"ML-DSA-65"`, raw-seed (32) import, `sign`/`verify` with `context` | noble `ml_dsa65` |
| HMAC/HKDF-SHA256, SHA-256, AES-256-GCM | every browser | none needed |

The WICG draft names the hybrid `MLKEM1024-P384` with a 32-byte raw seed
and gives ML-DSA a `context` of at most 255 bytes **[V, draft text]**. It
does not say whether its ML-DSA signing is hedged; verification does not
care, and our vectors check native signing by verifying, not by bytes.

**Detection** is `SubtleCrypto.supports(operation, algorithm)` where it
exists, else an import of a known seed inside try/catch.

**Then admission, per backend, before first use.** A positive-only probe
would admit a verifier that always says yes (Astra), and hedged paths have
no known answer, so each backend must pass all of these:

| Check | Must |
|---|---|
| Keygen from a vector seed (KEM and DSA) | equal the vector's public key |
| Decapsulate the vector `enc` | equal the vector's shared secret |
| Decapsulate the vector `enc` with one bit flipped **inside its first 1,568 bytes** (the ML-KEM ciphertext) | give a *different* secret (implicit rejection, not an error and not the same) |
| Decapsulate the vector `enc` with its P-384 point made invalid (off the curve, compressed, the identity) | refuse with an error: a malformed point is a rejection case, not implicit rejection (Go: `crypto/hpke/pq.go:333-347`) |
| Encapsulate to the vector key, then decapsulate | agree (the hedged sender path) |
| Verify the vector signature | accept |
| Verify it under the wrong context, and with one bit flipped | refuse both |
| Sign a fixed message, then verify | accept (the hedged signer path) |

A native primitive that fails any row (a browser on an older draft, say)
is not used; the fallback takes over and the console gets one warning. If
the fallback also fails, or cannot load, **the module fails closed**:
every v2 call throws `BackendUnavailable` and nothing is sealed, opened,
signed or verified by an unproven path. Results are cached for the page.

The noble path signs hedged, its default. `extraEntropy: false`
(deterministic) is used only by tests, to reproduce vector bytes.

**noble's own `ml_kem1024_p384` is not used in production, but is a
test-only third opinion.** Revision 1 of this spec said its combiner hashes
the full P-384 point. That was wrong: `hybrid.ts:887-888` calls
`getSharedSecret` without its third argument, noble-curves 2.4.0 defaults
to the compressed encoding (`weierstrass.ts:1211-1214`), and dropping the
prefix leaves X alone, as in Go; the doc comment at `hybrid.ts:858` saying
`x ‖ y` is stale (both reviewers, read in source, not run). Reading source
does not prove interoperability, so the JS tests run noble's hybrid against
`golden-v2.json` as a third implementation. We still compose the hybrid
ourselves, for the rulings' reasons: P-384 ECDH must be native WebCrypto
everywhere, and noble throws when the first P-384 candidate is rejected
where Go reads the next 48 bytes.

### 5.3 The vendored file: our reproducible bundle

**There is no upstream standalone file** (both reviewers). Releases 0.5.2
to 0.7.1 carry no JS assets, only source archives and an attestation; the
last `noble-post-quantum.js` shipped with 0.5.1 (August 2025), though the
README still advertises it. The npm package is ESM modules with bare
imports of `@noble/hashes`, `@noble/curves` and `@noble/ciphers` 2.4.0, and
its root `index.ts:27` throws on import. Revision 1 assumed an unmodified
upstream file; that plan cannot ship.

**Paul's decision (2026-12-04)**: we build one single-file ESM bundle,
once, from pinned npm packages, and every app vendors that file with no
build step.

| | |
|---|---|
| Inputs | `@noble/post-quantum` 0.7.1 and the exact versions of `@noble/hashes`, `@noble/curves` (and `@noble/ciphers`, if the bundler does not drop it) that 0.7.1's `package.json` pins (2.4.0 at review). Each tarball's npm `integrity` (SHA-512) and its SHA-256 are recorded |
| Entry | `crypto/js/vendor/entry.mjs`, a few lines, exporting only what 5.2 needs: `ml_kem1024`, `ml_dsa65`, `shake256`, `sha3_256`, P-384 public-key derivation, and `ml_kem1024_p384` for tests (section 6). Nothing else is reachable |
| Bundler | esbuild at an exact version. esbuild ships one binary package per platform, so `RECORD.md` holds one tarball hash for CI's platform (linux-x64 or linux-arm64, whichever hub CI runs) and one for the Mac (darwin-arm64), besides the `esbuild` package itself; ESM output, no minification (so it can be read and diffed), no source map, `--format=esm --bundle --platform=browser --target=es2022` plus a fixed banner. S4 records the exact command |
| Output | `crypto/js/vendor/noble-pq-0.7.1.mjs` and `crypto/js/vendor/RECORD.md` (inputs, hashes, licences, command, bundler, output SHA-256, provenance checks) |
| Reproduction | `make -C crypto/js/vendor bundle` fetches the tarballs by URL, refuses any whose integrity differs, runs the pinned bundler and compares the output byte for byte with the checked-in file. A CI step (`ci.d`, beside the gate) runs it, and so **needs network access to the npm registry** on the runner (pinned by integrity, so the registry can refuse but not substitute); the Go test pins the output's SHA-256 against the embedded bytes |
| Licences | MIT for all four noble packages and for esbuild (build tool only, not shipped); the bundle keeps each package's licence header, and `RECORD.md` lists them |
| Provenance | Release tags signed by the maintainer's key 697079DA6878B89B; npm Trusted Publishing provenance **[V, release page]**. S4 verifies both for every input and records the commands |
| Audit | **Not independently audited.** Self-audited at 0.6.1 (April 2026). An ACVP reproducibility study against 0.7.0 exists, which its authors call "not an audit" **[V, README]** |
| Constant time | Not claimed, for ML-DSA signing in particular **[V, README]** |
| Checked by | `golden-v2.json` (OpenSSL), with every JS test also run with the backend forced to noble; the Wycheproof ML-KEM-1024 decapsulation and ML-DSA-65 verification files, test-only |

Upgrading noble is a rastrillo change that re-runs this table: new pins,
new output hash, the vectors again.

### 5.4 Caveats, said in the package doc

- Pure JS is not constant-time: BigInt and typed-array arithmetic, and a
  JIT that can change timing. noble's own caveat names hostile co-tenancy
  and shared hardware, not only hostile script in the same page (Astra):
  another tab, process or VM on the same machine that can measure timing
  or cache effects may learn secret-dependent bits. We do not claim
  resistance to that on the fallback path. Native paths are preferred for
  this reason.
- On browsers without native ML-KEM or `getPublicKey` (Safari and Firefox
  today), the long-term box key's P-384 scalar goes through noble's BigInt
  scalar multiplication at every key load, and ML-DSA signing runs in
  noble every time. Those are the exposed operations.
- Seeds held as `Uint8Array` can be zeroed by the caller; seeds that ever
  became hex strings cannot be.
- The server serves this JS. SRI does not apply to a dynamic `import()`
  in any shipping browser **[B]**, so the vendored file has exactly the
  trust of every other script the app serves. (As designed. S4 as
  built, note 25, replaces the conclusion: the twin does not import the
  vendored file, and holds its bytes to a hash itself. The twin's own
  files still have that trust.)

**S4 as built (2026-12-05).** The twin is `crypto.JSV2`: four files, not
three, because the known answers of the admission test are a file of
their own, `pq-kat.mjs`, which a test holds to `golden-v2.json` value
for value. `crypto-v2.mjs` is some 600 lines and `pq.mjs` 750, against
the 250 and 200 guessed above; the bundle is 151,925 bytes. The API is
5.1's, with `backends()` returning a promise, and with `openV2` and
`signV2` taking either a key from a `FromSeed` function or a whole
keypair. Building it settled five things this spec left open and found
ten it had wrong or had not seen. Each is **[V]**: run, or read from
source.

Settled:

1. **The four cases S3 settled are vectors, and the 16 MiB ones are
   recipes.** `golden-v2.json` gained 21 spellings of the keypair
   document, the inputs of no bytes and of one, and three sections:
   `limits` (an AAD of 65,536 bytes and a plaintext of 16 MiB, which
   seal and open), `refusal_order` (7 cases of sealing and 15 of
   opening, each wrong in one way or in several, with the error of the
   first refusal that applies) and `large`. A value too long to carry
   whole is in `large` as a length, a SHA-256 and one of three recipes:
   a fixture; `02 01 ‖ enc ‖ AES-256-GCM(key, base_nonce, aead_aad,
   plaintext)` from values the file gives; or another large value with
   another tag. A twin builds it and checks the hash before using it,
   so one built wrong is found out, which was the reason for carrying
   negatives whole. A member ending `_large` names one. The envelope
   over the ceiling is sealed by the generator and opened by it with
   the ceiling left out, and by `crypto/hpke` in Go's test, so nothing
   but its length is wrong with it. Every value that was in the file is
   unchanged and in place (only two sentences of its guide differ); it
   is 1,105,850 bytes, SHA-256
   `13f03cc6a10f0d9ddfc01b4a38090f52e701d3bcc64997e383d98f286e89cbfd`.
2. **The file names six refusals**, and a twin has an error for each:
   `context`, `aad`, `too_large`, `unsupported`, `refused`, and
   `recipient` for what `SealV2` is given in place of a box key. Each
   case of `refusal_order` names the faults it means to have, and the
   generator stops unless it has exactly those, so a case cannot show
   less about the order than it says.
3. **Admission is per backend, and its positive known answers are per
   part.** Each part of the composed KEM (SHAKE256, SHA3-256, ML-KEM,
   the P-384 point of a scalar) is native where the browser has it and
   it gives its own positive answer, else noble's. The whole KEM those
   parts make must then pass 5.2's table, negatives included. If it
   fails with any native part, every native part is dropped together
   and the all-noble KEM is held to the same table. The table gained
   one row: two encapsulations must differ.
4. **A key is loaded once.** 5.4 has the P-384 scalar multiplied "at
   every key load". The twin keeps what a seed loads to against the key
   object for as long as the object is reachable, so that is once for
   each key a page loads. A key's kind is known by the object, not by
   its `pub`, which a caller may write over.
5. **The twin makes FIPS 203's modulus check itself**, whatever a
   backend does with such a key, so every backend refuses the same
   keys, and `keyId` needs no backend.

Found:

6. **Chromium has no SHA-3.** Chromium 159 has ML-KEM-1024, ML-DSA-65,
   `getPublicKey` and `SubtleCrypto.supports`, and neither `SHA3-256`
   nor `cSHAKE256`. So sealing loads the fallback file in every browser
   tested, in Chromium 159 for its SHAKE256 and SHA3-256 alone, and
   section 9's "loads only on fallback" is true of signing only. Node
   24.18 has all of them. No runtime tested has `MLKEM1024-P384`
   itself: Chromium 159 has the X25519 hybrid and not ours. That
   adapter is run by a simulated browser only.
7. **WebCrypto reads a compressed point.** Chromium's raw import of a
   P-384 key takes the 49-byte form, as OpenSSL's does the hybrid one.
   The twin checks the length and the `04` itself, in `enc` and in a
   public key.
8. **A positive row already refuses "decapsulation ignores its
   input".** Section 6's backend negative is refused by the round trip
   as well as by the changed ciphertext, so it could not show that the
   negative rows are needed. The mutant that reduces admission to its
   positive rows survived until the tests gained two KEMs that are
   right in every honest use and have no implicit rejection: one
   answers a changed ciphertext with the same secret, one with an
   error.
9. **`@noble/ciphers` is not an input, and `@noble/hashes` has no
   licence header.** Only Falcon imports the first, and none of it is
   in the bundle. The built files of the second carry no licence
   comment for a bundler to keep, so the banner holds the MIT text and
   the build stops unless it has every line of each package's
   `LICENSE`. The ACVP study that 5.3 cites is not in the README the
   0.7.1 package carries.
10. **The build runs the platform's esbuild binary itself**, so the
    `esbuild` package is recorded and not fetched. Hub CI is
    linux/arm64, and builds the same bytes as a Mac.
11. **cSHAKE's length is `outputLength`** in the draft now, and was
    `length`. The twin passes both: a dictionary ignores the member it
    does not know, and the known answer decides.
12. **Safari is as 5.2 said, by Playwright's WebKit 27.2**: no native
    primitive, no `getPublicKey`, and a PKCS#8 key with no public half
    refused, so the scalar is multiplied in noble. Chromium 151, before
    its native ML-KEM, takes that PKCS#8 key. Firefox 154 would not
    start from the building session, and Safari itself has no headless
    mode: neither was run.
13. **Section 9 gives the budget to the CHANGELOG, and section 12 the
    CHANGELOG to S5.** The numbers are here for S5 to use. No phone was
    to hand: a throttled laptop stands in for one, as in `pow`'s
    measurement.
14. **A page that is no secure context has no `crypto.subtle`.** The
    twin says so with `BackendUnavailable`, where it would otherwise
    fail with a `TypeError` from somewhere inside.
15. **The fallback file can be pinned.** (History: this was the first
    answer, and 25 replaced it.) 5.4 believed that SRI does not
    apply to a dynamic `import()`. The import takes no `integrity`
    attribute, but an import map's `integrity` gives a URL a hash, and
    Chromium 159 and WebKit 27.2 hold this import to it: with a wrong
    hash the file does not load and the twin fails closed, and with the
    right one it loads. `RECORD.md` and the reference page give the
    hash in that form. It is the page that carries the hash, so this
    pins the file to the page, not the page to anything.

Found by the cross-provider review (gpt-6-Astra, 2026-12-06, discussion
596), and one more while answering it:

16. **Every function takes its arguments at the call.** A `Buffer`'s
    `slice` is a view of the same memory, so a seed zeroed before
    `signKeyFromSeed`'s promise settled made the key of the all-zero
    seed. The twin now copies every byte argument, seeds, keys,
    messages and envelopes alike, into an array of its own before it
    first waits for anything, as WebCrypto does.
17. **A browser may keep a failed import.** (History: true of the twin
    that imported the file from its address. Since 25 it fetches the
    file, and 26 says what keeps a fetch.) The twin does not keep a
    fallback file's failure to load, and asks for the file again at
    the next call. Chromium 159 and WebKit 27.2 then fetch it again.
    Chromium 151 keeps the failed import for the life of the page and
    asks nobody. Every way round that imports another URL, which a
    page's import map does not hold to its hash, so the twin takes
    none: the error's `reload` is true, the docs say that such a
    browser needs the page reloaded, and a browser test holds a real
    import to it.
18. **The rebuild's check of what the bundle reaches is a tripwire.**
    It looks for names, now as whole words, so `globalThis["fetch"]`
    stops it. A name put together as the code runs does not.
    `RECORD.md` says so, and that raising a version still means
    reading what changed.
19. **The provenance commands as first recorded stop with
    `EBADPLATFORM`**, since two of the three esbuild binaries are for
    another platform than any one machine. `RECORD.md` has the
    manifest and the flags that work.
20. **The pin of 15 needs the policy's leave.** The framework's
    default CSP refuses an inline import map, and the file then loads
    unpinned, in both browsers. The map needs its own hash in
    `script-src`.

Found by the same reviewer's second look, at the answers to those:

21. **A check of the pin changes two hashes.** The docs of 20 said to
    give the map a wrong hash once and see the twin throw. The
    policy's hash is of the map's text, so a map changed that way is
    refused, the file loads unpinned and nothing throws. The check now
    changes the policy's hash with the map's, makes the twin use the
    fallback, and asks for the browser's word that the integrity check
    failed: a file that is missing throws the same error, and in
    Chromium with the same `cause`. Tried in Chromium 159 and WebKit
    27.2, with a missing file beside it. No test in the repository
    held this, or 20, until 22.

Ruled on discussion 594 after that, and built:

22. **The package makes the pin, and the twin holds a page to it.**
    (History: 24 found it unsound, and 25 removed all of it.)
    `crypto.PinJSV2(mount)` gave an app the import map, with the hash
    of the embedded file at the URL the twin imports it from, the
    map's script element, the source that allows that text in
    `script-src` through `Options.CSPAllow`, and a handler for the
    mount: one value, so none of them can disagree, and no hash is
    copied from `RECORD.md`. The map carries two more entries. One
    gives a bare name an address, which only a map in force resolves:
    the twin reads the page's maps and, where one names the fallback
    and is not in force or names it at another URL, loads no fallback
    and throws. So 20's silent loading is now a refusal. The other
    gives a fifth file, `pin-canary.mjs`, a hash that is not its own:
    `fallbackPin()` imports it and reports `pinned` only if the
    browser refused it and a plain fetch shows it is there.
23. **No browser says whether it holds an import to a map's hash.**
    (History: still true of browsers, and nothing in the twin turns on
    it since 25.) A browser with import maps and without their `integrity` takes the
    map and checks nothing, and nothing in the page can tell, short of
    watching it refuse a file. That costs a line in the console at
    every asking, so the twin does it only when asked. Unasked, it
    shows that the map is in force and no more, and the docs say so.
    Browser tests under `rastrillo.Handler`'s own headers hold 20, 21
    and 22 in Chromium, in the `browser.crypto` role; WebKit 27.2 was
    tried by hand.

Found by the same reviewer's look at 22 and 23 (discussion 594), and
ruled there on 2026-12-06:

24. **The pin of 22 said it held when it did not.** Five ways, each
    with altered fallback code running in Chromium 159 while
    `fallbackPin()` said `pinned`: an import map that sent the file's
    address elsewhere; a marker borrowed from one map while the map
    with the file's hash was refused, or lost to an earlier entry; an
    `integrity` value that was empty or `null`; a `modulepreload` of
    the address before the map; and a canary refused for any reason at
    all. They have one cause. The twin asked the browser to hold an
    address to a hash, and then tried to work out from the page
    whether it had, and a page can be arranged so that the answer is
    wrong.
25. **The twin holds the fallback to its hash itself.** 22's map,
    marker, canary, `fallbackPin` and `PinJSV2` are gone, and 15, 20
    and 21 with them. `pq.mjs` fetches the file, takes the SHA-256 of
    what arrived, compares it with a hash it carries, and runs those
    bytes from a `blob:` address, which it then revokes. A Go test
    holds the carried hash to the embedded file. So what runs is the
    file this rastrillo was built with, whatever the address gives:
    none of 24's five reaches bytes that are fetched and hashed. An
    import map cannot name the `blob:` address either: `blob:` is not
    a special scheme, so a map matches it only whole, and it does not
    exist until the bytes are verified. The vendored file imports
    nothing and reads no `import.meta`, so it runs from there
    unchanged. A page's policy has to allow it:
    `crypto.JSV2CSPAllow` adds `blob:` to `script-src-elem`, which is
    the directive Chromium 151 and 159 and WebKit 27.2 hold `import()`
    to, in a page and in a module worker, and is narrower than
    `script-src`, which a worker's own source falls back to. A file
    that did not arrive, one that is not the file, and an import that
    failed, as under a policy that refuses, are each
    `BackendUnavailable` with its reason, and none of the three is
    kept (26 says what is). Under Node, whose fetch
    reads no `file:` address and whose import takes no `blob:` one,
    the twin reads the file from its own disk and runs it from a
    `data:` address, after the same check: hub CI's Node needs the
    fallback, and the module's own exports must work there. 17's kept
    import no longer applies, since the module map has no part in a
    fetch. What this does not show is
    what 15 did not: the page and the twin's other files are trusted
    as served. Browser tests under `rastrillo.Handler`'s own headers
    hold all of it in Chromium, 24's map and preload among them.

Found by the same reviewer's look at 25 (discussion 594, 2026-12-06),
which found no way to run bytes that were not held to the hash:

26. **A fetch is kept too, by the browser's HTTP cache.** 25 first
    said that a fetch is kept by nobody. A server that sent other
    bytes with a freshness lifetime had them given again from the
    cache at every retry, in Chromium 159, after the server was
    mended: nothing ran, and nothing recovered short of clearing the
    cache. Three things keep what was sent, and they are told apart
    now. The module map keeps a module by its address, and the twin
    never asks it for the file's. The twin keeps a fallback that
    loaded, and none of 25's three failures. The HTTP cache keeps the
    server's answer: the twin's first request leaves it to answer,
    since a file that never changes is what it is for, and after a
    request that brought no file or another file every later one by
    that selector is made with `cache: "reload"`, which passes the
    cache's lookup by. The answer can then take the cached one's place
    where the rules of caching let it be kept, and a `no-store` answer
    is not. The first call can still fail on a bad answer the cache
    already had; the next call retries, and a new selector begins
    with the cache again. `no-store` at every request was
    the other way, and would fetch 152 KB at every page load in every
    browser that needs the fallback. A service worker or a proxy can
    still send other bytes, and they are refused each time.
27. **What 25 claimed too widely.** Three corrections, none to what
    runs. A failed import is not proof that nothing ran: a policy
    refuses before anything does, a module that throws as it runs has
    begun, and the twin cannot tell them apart, so it says that the
    import failed and that there is no fallback, and no more. A hash
    that could not be worked out at all is a `BackendUnavailable`
    that is kept, with `reload` false: only 25's three are asked for
    again. And `blob:` in `script-src-elem` allows every script at a
    `blob:` address, not the twin's alone: an app that makes such
    addresses from what it was sent must keep them from anything that
    loads a script. The hash in `pq.mjs` is typed by whoever raises
    the bundle's version and checked by two tests and the rebuild; it
    is not generated. `file:` as the mark of 25's Node path says how
    `pq.mjs` was loaded, not what runs it: a browser given the module
    from a `file:` address takes that path, finds no
    `node:fs/promises`, and has no fallback.

Changed on 2026-12-14, after S4 and before S5 (discussion 666, for an
app that makes `blob:` addresses of the attachments it is sent):

28. **The policy allows the file and not `blob:`.** 25 and 27 had
    `JSV2CSPAllow` add `blob:`, which lets a page run every script at
    such an address. It adds the file's own hash now, worked out from
    the embedded file. A browser holds a script to a hash in the policy
    only where its element carries the hash in `integrity`, and
    `import()` carries none. So in a page `pq.mjs` first loads its
    `blob:` address through a module script element with that
    `integrity`, waits for its load event, and then imports the same
    address, which gives it the module the browser already has. The
    check of 25 comes first as before, and the browser now makes the
    same check again. The element and the address are taken away whether
    it loads or fails, and an element that fails is 25's third failure.
    If other code moves the element to another document first, neither
    event comes and the call waits. Everything else in 25 and 26 holds
    as it was.
29. **What 28 does not reach.** A module worker has no elements, so a
    worker that uses the twin still needs `blob:` in
    `script-src-elem`, in the policy its own script is served with and
    not in the page's. A directive with a hash makes browsers ignore
    `'unsafe-inline'` in it. Under `require-trusted-types-for 'script'`
    the element's `src` is refused unless the app's default policy
    passes it, where `import()` was not; the twin makes no policy of
    its own. Hashes for external scripts came in Chrome 59, Firefox 116
    and Safari 15.6, by MDN's compatibility data, so an older Firefox or
    Safari refuses the fallback. Those dates are the feature's alone,
    and not what the twin as a whole runs in.
30. **Tried on 2026-12-14** with Playwright's builds on Linux x86-64:
    Chromium 151.0.7922.34, Firefox 155.0 and WebKit 26.6. In each, in a
    page with 28's policy, the fallback loaded and no other `blob:`
    script ran, by `import()` or by an element with no hash, its own,
    the file's, or both. The CSP specification leaves `blob:` addresses
    out of `'self'`, and all three browsers do. In each a worker ran it
    with `blob:` and was refused without. Sealing and signing with it
    were checked in Chromium and Firefox. Safari was not run.

What ran where, with `backends()`' answer:

| Runtime | ML-KEM-1024 | ML-DSA-65 | SHAKE256, SHA3-256 | P-384 point |
|---|---|---|---|---|
| Node 24.18.0 (OpenSSL 3.5.7) | native | native | native | `getPublicKey` |
| Chromium 159.0.8154.6 | native | native | noble | `getPublicKey` |
| Chromium 151.0.7922.34 | noble | noble | noble | PKCS#8, then JWK |
| WebKit 27.2 (Playwright's build) | noble | noble | noble | noble |

Every section of `golden-v2.json` passes in each, with these backends
and with the fallback alone, and no native primitive failed its known
answers. Hub CI runs the Node tests and, as the suite's
`browser.crypto` role, the same checks in its Chromium.

The budget of section 9, in Chromium 159 on an Apple M-series laptop
that was not idle, median and 95th percentile of forty calls in
milliseconds. "First seal" is everything a first seal waits for on a
page that has loaded nothing: the four files from the same machine, the
KEM's admission, a key loaded from its seed, and the seal. "First sign"
is the signer's admission, a key and a signature after that.

| CPU | Path | First seal | First sign | Seal | Open | Sign | Verify |
|---|---|---|---|---|---|---|---|
| 1× | fallback | 70 | 28 | 1.6, 1.7 | 1.3, 1.6 | 4.6, 16.1 | 1.4, 1.5 |
| 4× slower | fallback | 154 | 114 | 6.7, 7.2 | 5.8, 6.5 | 19.0, 39.9 | 6.0, 6.7 |
| 6× slower | fallback | 225 | 168 | 10.6, 11.6 | 9.1, 10.1 | 35.4, 121.8 | 9.4, 10.5 |
| 4× slower | native | 58 | 4 | 3.7, 4.4 | 2.2, 2.9 | 1.0, 3.7 | 0.2, 1.0 |
| 6× slower | native | 84 | 5 | 5.5, 7.2 | 3.2, 4.1 | 1.3, 3.0 | 0.4, 1.5 |

At four times slower the fallback is inside the budget everywhere. At
six it is at the limit for sealing, and ML-DSA's rejection loop takes
signing's 95th percentile past 50 ms. A page that seals and signs at
once waits for both first costs. `CRYPTO_V2_MEASURE=1 go test -tags
browser -run Measure -v ./crypto/` measures again.

The done-gate is `make crypto-v2-js-mutants`
(`hack/crypto-v2-js-mutants.sh`): 74 mutants, of the twin, of its
admission and of the bundle, and a test of its own fails on each. The
JS twins of section 6's list are among them, with two differences.
WebCrypto never hands out Y, so "X and Y both hashed" is "more than X
hashed". And a twin that composes the KEM wrongly gives none of its
known answers, so it admits no backend and every call throws: for the
four mutants of the combiner, the seed's expansion and the point's
prefix, what is watched failing is the module failing closed.

## 6. Golden vectors

`crypto/testdata/golden-v2.json`, generated by a C program against OpenSSL,
in `crypto/testdata/gen/` (Makefile target `golden-v2`; not on the Go
build path; scratch binaries in `$TMPDIR`, removed by a trap). OpenSSL ≥ 3.5
is required; 4.0.3 is installed here **[V]**.

**Why C and composition.** OpenSSL's HPKE has no post-quantum KEMs as of
4.0.3 (`hpke.h` lists 0x0010-0x0021 only) **[V]**, and `SecP384r1MLKEM1024`
in `openssl list -kem-algorithms` is the TLS hybrid group, a different
construction. So the generator composes the suite from OpenSSL primitives:
ML-KEM-1024 (keygen from a 64-byte seed, deterministic encapsulation with
`ikme`), EC P-384, SHAKE256, SHA3-256, HMAC-SHA256, AES-256-GCM and
ML-DSA-65 (keygen from seed, deterministic signing with a context).

**Before it writes a byte**, the generator recomputes published vectors and
aborts on any difference, so "independent" means "agrees with the
standards", not only "differs from our code":

- draft-ietf-hpke-pq's MLKEM1024-P384 vector (the copy in Go's
  `crypto/hpke/testdata/hpke-pq.json`): `pkRm` from the seed, `enc` and
  `shared_secret` from `ikmE`, and its encryptions with its own KDF 0x0002
  and AEAD 0x0002, which also exercises the generator's key schedule.
  `ikmE` is 80 bytes: 32 for ML-KEM's `m`, then a raw 48-byte P-384
  ephemeral scalar, as Go's `setupDerandomizedEncap` reads it (Fable);
- the CFRG companion dataset to RFC 9180 (Go's `testdata/rfc9180.json`),
  in full, and in particular its DHKEM(P-256, HKDF-SHA256), AES-256-GCM
  base-mode vector, for the SHA-256 key schedule we actually use;
- FIPS 203 ML-KEM-1024 and FIPS 204 ML-DSA-65 ACVP samples (keygen from
  seed; deterministic signing with a context).

**Pinned revisions.** `golden-v2.json` records what it was checked
against, and the generator refuses inputs whose hash differs: the draft
revisions (draft-ietf-hpke-pq at the revision Go 1.27.3 implements, and
draft-irtf-cfrg-concrete-hybrid-kems-04, both by name and revision);
`hpke-pq.json` from go1.27.3, SHA-256
`963d5c3130d42d150ab0c70379c37b025effe0fa16efc9a15a9b5600a4981c95`;
`rfc9180.json` from go1.27.3, SHA-256
`908a08888ba7406f18a00dcfe13f4e068a892c3ed2ec1312cbf43945596741e7`
**[V, hashed here]**; the ACVP and Wycheproof files by URL, revision and
SHA-256, recorded at S2; and the OpenSSL version that ran it.

**Fixtures** come from labels: `fixture(label, n)` = the first n bytes of
`SHAKE256("rastrillo/crypto/v2/vectors/" ‖ label)`. Nothing in the file is,
or may be reused as, a real secret.

**Contents**

- Keys: sign and box seeds → tagged public keys and key ids.
- Seal, positive: each case records the recipient seed, context, caller
  AAD, plaintext, the ephemeral randomness, and the intermediates
  (`shared_secret`, `key`, `base_nonce`) as well as the sealed bytes, so a
  failing twin can bisect. Cases: empty plaintext; one byte; 4,096 bytes;
  empty and non-empty AAD; a 255-byte context.
- Sign, positive: deterministic signatures (for twins that can reproduce
  them) over an empty message, a short one and 64 KiB, with several
  contexts.
- Negative, each with a `why`: every header byte changed; truncated by
  one; one byte appended; a bit flipped in each part of `enc`, in the
  ciphertext and in the tag; the ephemeral P-384 point negated (the #419
  case, which must now fail); the point compressed, off the curve and the
  identity; the wrong context; the wrong AAD; a different recipient;
  signature with the wrong context, the empty context against a non-empty
  one, a changed message, a flipped bit, a sign-suite tag on a box key, a
  truncated signature, an extra byte; a box public key whose ML-KEM half
  has a coefficient ≥ q (FIPS 203's modulus check) and other invalid
  ML-KEM encodings; a sign key passed where `SealV2` wants a box key, and a
  box key passed to `VerifyV2`; a keypair JSON with a duplicate member.
- **Scalar rejection, synthetically.** No real seed rejects a P-384
  candidate (probability below 2^-190). The JS expansion function (and
  Contra's Swift twin) is tested with an injected SHAKE stream whose first
  two 48-byte candidates are out of range (0, then n), and must take the
  third candidate from the same stream; the generator writes those streams
  and the expected scalars. Go cannot be tested this way: the expansion is
  inside stdlib `crypto/hpke`, which takes no injected stream, and rastrillo
  adds no seam around it. Go's behaviour is established by reading
  `pq.go`'s `NewPrivateKey` loop (it reads the next 48 bytes on rejection)
  and is the reference the other twins match.
- **Backend negatives** for the JS admission test (5.2): a fake native
  backend whose verifier always accepts, one whose decapsulation ignores
  its input, one that signs under an empty context; each must be refused
  and the fallback used, and with the fallback also broken, every call
  must throw.

**What every twin proves against it**: keys from seeds match; every
positive opens or verifies; every negative is refused; Go's
`SignDeterministic` and noble's deterministic mode reproduce the signature
bytes; the JS key schedule reproduces `key` and `base_nonce` from
`shared_secret`. Seal bytes are not reproduced (Go has no hook to inject
the ephemeral randomness, and should not grow one); instead the existing
Go-runs-Node harness (`crypto/js_test.go`) adds a cross round trip: Go
seals, JS opens; JS seals, Go opens; for each JS backend.

`golden.json` (v1) does not change and keeps passing. It is the contract
with keymail, amadan and seapointish.

**Mutations the suite must catch** (each watched failing once in S3/S4):
`info` without the key id; AAD without `enc` or without the header; the
P-384 X and Y both hashed; the combiner's label dropped; SHAKE output read
in the wrong order; an empty ML-DSA context passed instead of the
caller's; the signature's tag trusted over the key's; HKDF-SHA384 in the
key schedule; a non-uniform `be32` (little-endian) in `info`; the ML-KEM
modulus check skipped; a rejected P-384 candidate treated as an error; the
JS admission test reduced to its positive rows; a fail-open path when both
JS backends fail; the bundle's hash check removed or the bundle changed by
a byte; the 16 MiB plaintext ceiling removed.

**S2 as built (2026-12-05).** The generator is `crypto/testdata/gen`.
`make golden-v2` runs it, `make golden-v2-check` is the step of hub CI
that writes the file again and compares it with the committed one, and
`make golden-v2-selftest` shows the slice's done-criterion. Building it
found six things this section had wrong or had not seen. Each is **[V]**:
hashed, read from source or run.

1. **The pins hold on go1.27.4.** `hpke-pq.json` and `rfc9180.json` have
   the SHA-256 given above in go1.27.4, the gate's toolchain since S1, as
   in go1.27.3 and in go1.26.11. All of `crypto/hpke` and `crypto/mldsa`
   is byte for byte the same in 1.27.3 and 1.27.4. The generator pins the
   go1.27.4 copies, at the tag's commit.
2. **Go's `hpke-pq.json` is no revision of the draft.** It is
   hpkewg/hpke-pq's `test-vectors.json` at commit 143cd50 (2025-11-12),
   seven commits after the tag of revision 03 and before revision 04.
   Revision 03's own file pairs MLKEM1024-P384 with the SHAKE256 KDF, and
   04 and 05 made their vector again from other inputs. So "the revision
   Go implements" has no one answer. The generator reproduces Go's copy
   and revision 05's own file, and the suite agrees with both.
3. **draft-irtf-cfrg-concrete-hybrid-kems-04 has vectors of its own**: ten
   for MLKEM1024-P384, with both halves of the expanded seed. The
   generator reproduces them, so the seed expansion and the combiner are
   checked against the draft that defines them, not only through HPKE.
4. **Go's `rfc9180.json` is not the companion dataset.** It keeps the keys
   and `enc` of 24 base-mode vectors (X25519, P-256 and P-521; HKDF-SHA256
   and HKDF-SHA512; the three AEADs and export-only), which are the
   dataset's. It drops their intermediates, and where the dataset lists
   encryptions and exports it has two digests of Go's own: SHAKE128 over
   1,000 ciphertexts and over 1,000 exports, their inputs drawn from
   SHAKE128 of the empty string. Reproducing those shows agreement with
   Go, not with the RFC. So the generator pins the dataset itself as well
   (cfrg/draft-irtf-cfrg-hpke, 128 vectors) and reproduces from it, whole,
   the one vector that has our key schedule and AEAD: base-mode
   DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM, with its `key`,
   `base_nonce`, 257 encryptions and 3 exports. Go's 24 are reproduced
   too, digests included.
5. **`crypto/hpke` is in Go 1.26**, `MLKEM1024P384` included: go1.26.11
   has it, with the same two vector files. Only `crypto/mldsa` is new in
   1.27, so the first sentence of section 10 is half right. v2 still
   needs 1.27.
6. **OpenSSL reads more encodings of a point than Go does.**
   `EC_POINT_oct2point` takes the compressed and hybrid forms as well, so
   the generator refuses everything but the 0x04 form itself. The file
   carries a hybrid-form point (06 or 07, then X ‖ Y) among its
   negatives, in an envelope, in `enc` and in a public key: it is where a
   twin built on a laxer library would differ. OpenSSL does make FIPS
   203's modulus check when it takes an encapsulation key: ACVP's
   encapsulation-key-check group reproduces.

The inputs, each pinned in `crypto/testdata/gen/inputs.c` by URL, revision
and SHA-256, and recorded in the file with how many of its values were
reproduced, 941 in all:

| Input | Revision | Reproduced |
|---|---|---|
| Go's `hpke-pq.json` | go1.27.4 | the MLKEM1024-P384 vector whole: `skRm` from `ikmR`, `pkRm`, `enc` and `shared_secret` from the 80-byte `ikmE`, the key schedule, ten encryptions, five exports (33 values) |
| Go's `rfc9180.json` | go1.27.4 | all 24 vectors: `skRm`, `pkRm`, `enc` and both digests (114) |
| RFC 9180's companion dataset, `test-vectors.json` | cfrg/draft-irtf-cfrg-hpke b1f7cb0 | the base-mode DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM vector whole: both key pairs, `enc`, `shared_secret`, `key`, `base_nonce`, the exporter secret, 257 encryptions, 3 exports (526) |
| draft-ietf-hpke-pq, `test-vectors.json` | tag of revision 05 | its MLKEM1024-P384 vector, as for Go's copy (33) |
| draft-irtf-cfrg-concrete-hybrid-kems, `test-vectors.json` | tag of revision 04 | the ten MLKEM1024-P384 vectors (50) |
| ACVP ML-KEM-keyGen-FIPS203 | ACVP-Server v1.1.0.44 | the 25 ML-KEM-1024 key generations (50) |
| ACVP ML-KEM-encapDecap-FIPS203 | v1.1.0.44 | ML-KEM-1024: 25 encapsulations, 10 decapsulations (five of a modified ciphertext, so implicit rejection), 10 encapsulation-key checks (70) |
| ACVP ML-DSA-keyGen-FIPS204 | v1.1.0.44 | the 25 ML-DSA-65 key generations (50) |
| ACVP ML-DSA-sigGen-FIPS204 | v1.1.0.44 | the 15 ML-DSA-65 signatures of the deterministic, external, pure group, each with a context (15) |
| Wycheproof `mlkem_1024_test.json`, `mlkem_1024_semi_expanded_decaps_test.json`, `mldsa_65_verify_test.json` | C2SP/wycheproof ee7b4f7, the revision Go 1.27.4's own tests pin | none: pinned and hashed for S4's tests of the fallback, not read by the generator |

The file holds the contents listed above, and four things more:

- `kem`: MLKEM1024-P384 with no tags, with both partial secrets, and for a
  changed `enc` either the exact other secret or an error. They are the
  known answers of 5.2's admission test. "A different secret" could be
  met by a constant; the recorded one cannot.
- The hybrid-form point of finding 6.
- A box key whose first ML-KEM coefficient is q − 1, which must be
  accepted, beside the ones at q and above.
- Contexts that must be refused.

It leaves two cases to S3, because this spec does not settle them: which
error an input shorter than two bytes gets (1.5), and whether a keypair
document may carry whitespace, or its members in another order (section
3). Byte strings are lower-case hex. The file is 1 MB, most of it
negatives carried whole, so that no twin builds a negative of its own and
passes because it built it wrong.

**How the done-criterion was shown.** `gen -plant N` flips one bit of the
N-th published value as it is read, and the run must stop at comparison N.
`selftest.sh` does that for all 941, then gives each of the twelve inputs
one more byte and one changed byte, and each run must stop at that file's
hash. The mismatch is planted in memory because a file changed on disk can
only show the hash check, which comes first. A planted run cannot write.
Three mutants of the generator (one ignores a mismatch, one skips the
hash, one skips a file) each fail the self-test (discussion 550 on the
hub).

No Go code reads the file until S3. Before it was committed it was
replayed once against Go 1.27.4's `crypto/hpke` and `crypto/mldsa`, with
the framing written a second time in Go: every positive opened or
verified, `SignDeterministic` gave the same signature bytes, and every
negative envelope, signature, public key and context was refused
(discussion 551). The 23 refused keypair documents were not in that
replay: Go has no parser for them until S3.

**The review of S2** (gpt-6-Astra, discussion 560 on the hub) found no
fault in the composition and two things to change. Both are done.

1. **A pinned hash of the file does not show where the file came from.**
   As first pushed, S2 left hub CI out, because the generator needs an
   OpenSSL no runner has, and the plan was for S3's test to pin the
   file's SHA-256. That pin stays green when the generator changes and
   the file does not, and when the file and the hash are edited together.
   So `make golden-v2-check` is now part of `make ci` and a step of hub
   CI. On every push it builds the generator, writes the file again from
   the hash-verified inputs and compares it with the committed one, byte
   for byte.

   The file names the OpenSSL that wrote it, so that OpenSSL is pinned as
   the inputs are. `run.sh` fetches the source of OpenSSL 4.0.3 by
   SHA-256, builds its static `libcrypto`, half a minute on four cores,
   and keeps the build. The hash is the one the release publishes, and
   the release's signature was checked under OpenSSL's release-signing
   key when it was pinned. No machine's own OpenSSL would do: Homebrew's
   formula is already at 4.1.1, and Ubuntu 24.04, which hub CI runs on,
   has 3.0, with no ML-KEM. Under `make` the scratch directory is
   `.build/tmp` rather than `$TMPDIR`, because a runner's `/tmp` can be
   in RAM.

   On hub CI the build is kept inside `GOCACHE`, the directory hosted
   CI's build cache is meant to carry from one machine to the next. Today
   that cache carries nothing for this repository: every run downloads
   Go's toolchain and some two hundred modules again, on main as on a
   branch (discussion 563). So the step fetches and builds on every push,
   which is under a minute of a run of eight and a half, and will be
   seconds once the cache holds.

   S3's test pins the file's SHA-256 as well, as a second guard: with it,
   changing the suite's reviewed bytes means changing a Go test too.
2. **"Every negative was refused" was not true of the keypair
   documents.** The generator wrote them without reading them, so a
   document that loads could have been listed as refused and become a
   wrong requirement on every twin. The generator now refuses each one
   itself before writing it, and loads the valid one. Its rule is section
   3's read at its loosest: the three members and no other, in any order,
   with any whitespace and with their names in any case that
   `encoding/json` would fold together, `v` the number 2, each seed 64
   lower-case hex digits. What that refuses, every reading of section 3
   refuses. It is still not the Go parser, so S3 runs every one of these
   documents through `UnmarshalKeypairV2` (section 12).

## 7. Fuzzing

Beside the v1 targets in `crypto_fuzz_test.go`, which keep their #419
allowance because v1's bytes do not change:

Rejection oracles assert only about **specified corruptions of a fixed
valid object**. A fuzzer that may edit freely can produce another
legitimately sealed envelope (anybody can seal to a public key) or a
valid (message, key, signature) tuple (hedged signing makes many), so
"any edit that still opens or verifies is a failure" would be a false
oracle (Astra, both rounds; compare v1's message-focused oracle at
`crypto/crypto_fuzz_test.go:136`). So:

- **Corruption properties** (table-driven and fuzz-seeded, not free
  edits): for each fixed valid envelope from `golden-v2.json`, every
  single-bit flip at every position, each truncation and each appended
  byte must be refused by `OpenV2` with the fixed key; that is #419's fix,
  stated as a property. For each fixed valid signature, every single-bit
  flip of the signature, of the message and of the key's encoding, and
  the wrong context, must be refused by `VerifyV2`. A flip that leaves the
  bytes unchanged cannot occur (a flip always changes one bit).
- **Arbitrary input** (`FuzzOpenV2`, `FuzzVerifyV2`,
  `FuzzUnmarshalKeypairV2`, `FuzzPublicKeyV2`): never panics; the key
  parsers refuse anything not exactly canonical. No assertion that
  arbitrary input fails to open or verify.
- **Differential, accepting what is valid**: envelopes sealed afresh to
  the fixed key, and signatures made afresh with the fixed key over the
  corpus messages (hedged, so new bytes each time), must open and verify
  in Go and, through the Node harness, in each JS backend. Independently
  generated valid objects are explicitly accepted, never counted as
  failures.

The fixed keys and envelopes come from `golden-v2.json`, so every fuzz
worker starts from the same known-good objects.

## 8. Sizes and what they cost

| Thing | v1 | v2 |
|---|---|---|
| Sealed overhead | 93 | 1,683 |
| A sealed 32-byte key | 125 | 1,715 |
| Signature | 64 | 3,311 |
| Sign public key | 65 | 1,954 |
| Box public key | 65 | 1,667 |
| Keypair JSON | ~150 | ~150 |

Storage and bandwidth grow by kilobytes per object, which no current user
notices. The two places it bites are headers and fixed caps: a signature
in an HTTP header is 4,415 characters as unpadded base64url (6,622 as hex),
and every app with a body or field cap sized for 64-byte signatures must
re-derive it. Contra's spec lists its own.

## 9. Performance in the browser

Published noble figures on an Apple M4 **[V, README]**: ML-DSA-65 keygen
1.4 ms, sign 3.4 ms, verify 1.6 ms; ML-KEM-768 keygen 0.2 ms and a shared
secret about 0.25 ms. ML-KEM-1024 is not listed; expect roughly 1.5 times
the 768 figures **[B]**. Phones run pure JS five to ten times slower
**[B]**, so the fallback's worst case is about 35 ms to sign and a few
milliseconds to seal. Native WebCrypto is faster still. Against a sign-in
that already spends about a second in Argon2id, none of this is visible.

The vendored file loads only on fallback, once per page, from the app's
own origin with an immutable cache (its name carries the version). S4
records its size; it is expected in the low hundreds of kilobytes
unminified **[B]**.

The budget S4 measures on a mid-range phone, fallback path, and records in
the CHANGELOG: seal and open under 10 ms, sign under 50 ms, verify under
15 ms, first fallback load under 300 ms on a cold cache.

## 10. Go 1.27, here and in every app

`crypto/mldsa` and `crypto/hpke` with `MLKEM1024P384` are new in Go 1.27
**[V, `go doc` on go1.27.3]**. Moving rastrillo:

- `GOTOOLCHAIN` go1.26.11 → the current go1.27 patch (go1.27.3 today), and
  `go.mod`'s `go 1.26.0` → `go 1.27.0`. The "held on 1.26" comment goes:
  x/tools is already v0.53.0.
- `NEXT_GO` moves to go1.28 once a release candidate exists; until then
  the `next-go` lane has nothing newer to check and is skipped with a note.
- Go 1.27's jsonv2 default was already handled by the `next-go` lane.
- `mldsa` is unavailable under the FIPS 140-3 Go module v1.0.0 **[V]**. No
  app sets `GOFIPS140` that we know of **[B]**; S1 greps for it.

**For apps**: nothing changes until an app takes the rastrillo release
that carries v2. Then its `go` directive must be at least 1.27 (`go mod
tidy` raises it) and its Makefile's `GOTOOLCHAIN` pin must move to a 1.27
patch, or its build stops with "requires go >= 1.27". Runners fetch the
toolchain through the module proxy; on hub CI a cold cache can hit the
per-IP burst limit, so the first run after the bump should prime with a
retried, serial `go mod download` rather than re-runs.

Today, from local checkouts (which may lag their origins):

| App | `go` | rastrillo | Makefile pin |
|---|---|---|---|
| alta | 1.26 | v0.29.1 pseudo | go1.26.5 |
| base | 1.26.0 | v0.38.0 | go1.26.11 |
| calendar | 1.25.0 | v0.26.1 pseudo | go1.26.5 |
| docs | 1.26.5 | v0.45.0 | none |
| equipo | 1.26.0 | v0.43.0 | go1.26.11 |
| fichas | 1.26.0 | v0.43.0 | none |
| home | 1.25.0 | v0.26.1 pseudo | go1.26.5 |
| mapa | 1.26.0 | v0.45.0 | go1.26.11 |
| meet (Calls) | 1.26.0 | v0.26.1 pseudo | none |
| memoria | 1.26 | v0.26.1 pseudo | go1.26.5 |
| portero | 1.26.0 | v0.35.1 pseudo | go1.26.11 |
| sheets | 1.25.0 | v0.26.1 pseudo | none |
| slides | 1.25.0 | v0.27.1 pseudo | go1.26.5 |
| contra | 1.26.5 | v0.55.0 | go1.26.11 |

Apps still on `github.com/carlosframework/rastrillo` v0.23.0 are unaffected
by this module's directive.

**S1 as built (2026-12-05).** Building S1 found seven things this section
had wrong or had not seen. Each is **[V]**: read from source, the hub or
a run.

1. The current go1.27 patch was go1.27.4, not go1.27.3. It came out on
   2026-11-10 with security fixes, as go1.26.11, the gate's pin until S1,
   did for 1.26. On go1.27.3 `govulncheck` reports GO-2026-6859 in
   `net/http` and the gate fails. The gate and the scaffold pin go1.27.4.
2. A new minor is more than the pin. `TestForkMatchesToolchain` in
   `internal/tmplescape` fails until the `html/template` fork is re-synced
   from the new release, and the fork's version is part of every compiled
   template's fingerprint. Between go1.26.10 and go1.27.4 upstream changed
   one line of `transition.go` and its stringer output, and neither
   changes what is escaped. S1 re-synced the fork and generated the
   corpus's and the examples' compiled templates again; only their
   fingerprints differ. An app with compiled templates must generate
   them again when it takes the release, with the `rastrillo` its
   upgraded `go.mod` requires (`go tool rastrillo generate`): one
   installed earlier escapes as go1.26.10 does, prints
   `templates not compiled` and compiles none. No Oficina app has any
   today.
3. With `go 1.27.0` nothing builds the module on Go 1.26, so
   `op/decode_pass_go126.go` went. While there is no next Go, `next-go`
   keeps one command: the json tests under `GOEXPERIMENT=nojsonv2`. From
   1.27 the root's run uses the standard library's json v2, and nothing
   else would run go-json-experiment's own code.
4. "Nothing changes until an app takes the release that carries v2" is
   too narrow. The directive is on main from S1, so it reaches apps with
   the first release cut after S1, whatever else that release carries.
   The CHANGELOG has the upgrade step from S1 on.
5. Nothing sets `GOFIPS140`. A grep of the fourteen apps' hub mains, of
   CARLOS's platform and of this repository for `GOFIPS140`, `fips140`
   and a fips `GODEBUG` finds no setting.
6. Go 1.27 rewrote `compress/flate`. At its default level gzip now
   writes the shipped CSS up to 7% larger than Go 1.26's did, and
   `perftest` weighed first loads at that level: the framework's own
   console list page went 23 bytes over its budget. `perftest` now weighs
   at level 8, which on 1.27 is within 1% of Go 1.26's default for every
   shipped file, and the ninety framework pages weigh 0.05% to 0.36% less
   than they did on go1.26.11. Level 8 is a calibrated baseline, not an
   edge's setting. CARLOS's edge compresses with Go's own gzip at the
   default level (`internal/edge/compress.go` on carlos/platform) and its
   releases are built on go1.26.10, so today a file it compresses weighs
   what `perftest` reports. When the platform moves to Go 1.27 its
   default writes more: the platform then has to choose a level, and
   `perftest` has to be compared with what the edge sends. An app that
   pins the bytes or the size of its own gzip, zip or PDF output will see
   them move.
7. Go 1.27's `go fix` has new rules. One rewrites a loop in the
   `signin_test.go` a new app with sign-in is given, so the scaffold's
   copy is rewritten. No Oficina app has that file or a `go fix` lane.

The review of S1 (gpt-6-Astra, discussion 529 on the hub) corrected two
of these and added to the table below. Finding 2 did not say which
`rastrillo` must generate. Finding 6 called level 8 the level an edge
compresses at, which was a guess, and wrong for CARLOS's. And the table
had no Staticcheck pins.

The table above was read from local branches that lagged. On the hub's
mains on 2026-12-05:

| App | `go` | `toolchain` | rastrillo | Makefile pin | Staticcheck |
|---|---|---|---|---|---|
| alta | 1.26 | go1.26.5 | v0.29.1 pseudo; `homecompat/` v0.38.0 | go1.26.5 | none |
| base | 1.26.0 | none | v0.38.0 | go1.26.11 | v0.7.0 |
| calendar | 1.26.0 | go1.26.5 | v0.45.0 | go1.26.5 | none |
| docs | 1.26.5 | none | v0.45.0 | none | none |
| equipo | 1.26.0 | none | v0.45.1 | go1.26.11 | v0.7.0 |
| fichas | 1.26.0 | go1.26.11 | v0.45.0 | none | none |
| home | 1.26.0 | go1.26.5 | v0.38.0, and in five nested modules | go1.26.5 | none |
| mapa | 1.26.0 | go1.26.11 | v0.45.0 | go1.26.11 | none |
| meet (Calls) | 1.26.0 | none | v0.45.0 | go1.26.5 | none |
| memoria | 1.26.0 | go1.26.5 | v0.45.0 | go1.26.5 | none |
| portero | 1.26.0 | go1.26.11 | v0.35.1 pseudo | go1.26.11 | none |
| sheets | 1.26.0 | none | v0.45.0 | none | none |
| slides | 1.26.0 | go1.26.5 | v0.45.0 | go1.26.5 | none |
| contra | 1.26.5 | none | v0.55.0 | go1.26.11 | v0.8.2 |

A `toolchain` line moves with the `go` line. Two apps also name the Go
release in code: Equipo's runner sandbox (`GoVersion` in
`internal/runner/checks/sandbox.go`) and Contra's five
`scripts/mutate-*.py`.

An app's own tool pins move too. Base and Equipo run Staticcheck v0.7.0
from their Makefiles, which cannot read Go 1.27's export data. On
go1.27.4 it fails on every package with
`export data version 5 is greater than maximum supported version 2`.
Both move to v0.8.2, the scaffold's pin, with the toolchain. Contra is
there already, and no other app runs Staticcheck. The three that run
`govulncheck` pin v1.8.0, the version this gate runs on go1.27.4.

**Rejected: v2 behind `//go:build go1.27`** so apps on 1.26 could take the
release without the toolchain. The gate itself must build and test v2, and
a package whose API depends on the toolchain is a trap for every reader.

## 11. v1: who uses it, and how it is retired

v1's bytes never change. Retirement is about new code, not old data.

**Inside rastrillo** (non-test uses at origin/main af4027ef **[V]**):

| Package | Uses | Harvest exposure |
|---|---|---|
| `keyring` (`grant.go`) | `Seal`/`Open`, context `<ns>/grant/v1` | **Stored**: content keys sealed to members. Highest priority |
| `vault` (`handoff.go`) | `Generate`, `Seal`/`Open` | Transit only: a one-round-trip ephemeral key |
| `assertion`, `granttoken`, `rootcall`, `roster`, `sessions` (`signed.go`), `internal/wire`, `handoff/handofftest` | `Sign`/`Verify`, `Keypair` | Live-only forgery |

**In Oficina apps** (main checkouts **[V]**): home's provisioner journal
seals records to its own box key (`internal/provisioner/journal_linux.go`,
stored, so harvestable) and signs operator messages; alta and home's
roster and operator protocols sign with family keys; base loads a family
keypair (`internal/config`, `tools/keygen`). Contra's grants and requests
are the subject of Contra's spec. Outside Oficina, keymail, amadan and
seapointish share v1's format (the package doc says so).

**Plan**

1. **This release**: v2 lands; v1 is "Legacy" in the package doc, not yet
   `// Deprecated:` — that marker would make `staticcheck` (SA1019) fail
   every app's gate, and rastrillo's own, before anything has moved.
2. **Sealing first**, as both advisors ranked it: `keyring` grants, then
   home's journal, each with its own short spec, because each is a format
   shared with other apps and stored data. Then `vault` handoff.
3. **Signing next**: the token and protocol packages, each a coordinated
   release with the apps that verify them.
4. When no rastrillo package calls v1's asymmetric functions, mark them
   `// Deprecated:` with the replacement named.
5. `Open` and `Verify` (v1) are never removed: stored data and harvested
   history must stay readable for migration. Removing v1 `Seal`/`Sign` is a
   separate ruling for Paul, not part of this plan.

## 12. Slices

Each lands through CONTRIBUTING.md: the strongest model, a cross-provider
review posted in full, each new test shown failing before and passing
after, `make ci` green, squash-merged.

| Slice | What | Done when |
|---|---|---|
| S1 | Go 1.27 gate: toolchain, `go` directive, stale comment, `next-go`, `GOFIPS140` grep | `make ci` green on 1.27; no crypto change |
| S2 | Vector generator and `golden-v2.json`, with the published-vector self-checks and pinned revisions and hashes | the generator aborts on a planted mismatch in each published vector and on a changed input hash, then writes the file |
| S3 | Go v2: keys, seal, sign, marshal, fuzz targets, package doc | every vector passes in Go, and every section 6 mutation that targets Go code (`info`, AAD, combiner and key-schedule choices, contexts, tag handling, ML-KEM modulus check, the plaintext ceiling) has been watched failing. The scalar-rejection mutation is JS-only (section 6) and belongs to S4. Every refused keypair document in `golden-v2.json` is run through `UnmarshalKeypairV2` and refused: the generator holds them only to section 3's rule, not to this parser. The test also pins the file's SHA-256, a second guard beside hub CI's `golden-v2-check` (section 6, the review of S2) |
| S4 | JS v2: `crypto-v2.mjs`, `pq.mjs` with the admission test, the bundle with `RECORD.md`, its reproduction target and CI step, the hash test, forced-backend tests (noble's hybrid as a third opinion), the Go/JS cross round trip, a browser test of the native path, the phone budget measured. Before any of it, the four cases S3 settled go into the generator, so that the twins are held to vectors and not to Go's tables (decided after the review of S3, discussion 581 on the hub): the spellings of a keypair document that are refused; an input of no bytes and of one; both sides of the ceiling on opening, with a valid envelope over it that the generator seals itself; and inputs wrong in more than one way (context, AAD, tag, length), which fix the order of refusal. The known answers already in the file do not change | the new `golden-v2.json` has been reviewed and its SHA-256 pinned in Go's test, and Go passes it; the same vectors pass on every backend; the bundle reproduces byte for byte; every backend negative is refused; the remaining section 6 mutations (the JS admission test reduced to positive rows, fail-open when both backends fail, the bundle hash check removed or the bundle changed, and each JS-side twin of the S3 mutations) have been watched failing |
| S5 | `SKILL.md`, CHANGELOG, the three-model security review (`crypto` is area a1, so CONTRIBUTING requires it for this release), then the release | review summary in `docs/security-reviews/` |

The machine rule applies throughout: targeted tests locally, the full suite
on hub CI.

## Not in this spec

Migrating any app (Contra has its own spec); changing v1's bytes; hybrid
signatures; X25519 in any form; HPKE auth or PSK modes; multi-message
contexts and `Export`; a Swift twin (rastrillo has none; Contra's spec
covers its own).

## Decided (Paul, 2026-12-04)

Revision 1 ended with five open questions; Paul decided all five as
recommended, with the reviewers' qualifiers, and added one decision.

1. **KDF: HKDF-SHA256 (0x0001).** The KEM secret is 32 bytes, so SHA-384
   adds no strength (Fable); each half is checked against published
   vectors pinned by revision and hash (section 6).
2. **The browser fallback is a reproducible single-file ESM bundle** that
   we build once from pinned npm packages (`@noble/post-quantum` 0.7.1 and
   its `@noble/curves`, `@noble/hashes` dependencies), with the bundler and
   its version, the exact command, every input hash, the licences and the
   output hash recorded, checked in CI and verified against the OpenSSL
   vectors; apps vendor it with no build step (section 5.3). Upstream ships
   no standalone file (both reviewers).
3. **rastrillo's `go` directive goes to 1.27 in the v2 release** (section 10).
4. **`V2`-suffixed names in `crypto`**, not a new package.
5. **The in-repo v1 users next**: a spec for `keyring` grants, then one
   for home's provisioner journal (both store sealed data); signatures
   after.

## Review record (revisions 2 and 3)

| Finding | Where it is answered |
|---|---|
| Fable R1, Astra R2: no upstream standalone file | Ruling 4 refined; 5.3 rewritten; decision 2 |
| Fable R2, Astra R1: noble's combiner hashes X only | 5.2 corrected; noble's hybrid kept as a test-only third opinion |
| Fable R3, Astra R4: admission self-test | 5.2's admission table, fail closed, hedged noble signing; backend negatives in 6 |
| Astra R4: timing boundary | 5.4 |
| Fable R4, Astra: suite rests on drafts; pin revisions | 1.2, section 6's pinned revisions |
| Astra R3: no key commitment; signatures not unique; fuzz oracle | 1.6, section 2, section 7 |
| Round 2, Astra R2-1: free edits are not a rejection oracle | Section 7: specified corruptions only; arbitrary input no-panic; valid objects accepted |
| Round 2, Astra R2-2: S3 gate depended on S4 | Section 12: mutations split by slice |
| Round 2, Astra R2-3, Fable P3 (a): where the probe's bit flips | 5.2's admission table |
| Round 2, Fable P3 (b): Go's stdlib takes no injected stream | Section 6 |
| Round 2, Fable P3 (c): esbuild per platform; CI network | 5.3 |
| Fable P3 (a) companion JSON, (b) `ikmE` split | 1.2, section 6 |
| Fable P3 (c), Astra: more negatives (ML-KEM ≥ q, key type confusion, duplicate JSON, scalar rejection) | section 3, section 6 |
| Fable P3 (d): plaintext ceiling | 1.4, `ErrTooLargeV2` |
| Fable P3 (e): `getPublicKey` | 5.2 |
| Fable P3 (f): BigInt multiply at key load on Safari and Firefox | 5.4 |
