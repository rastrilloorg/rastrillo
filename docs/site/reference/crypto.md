# 🤖 crypto

`amadan.net/rastrillo/rastrillo/crypto`

This package seals data to a public key, signs data, and provides
symmetric encryption. Every operation takes a context string that says
what it is for.

There are two versions. Use v2 for anything new. Its sealing and signing
functions end in `V2`. v1 stays so that data it sealed and signed can
still be read.

Both are compatibility contracts. `testdata/golden-v2.json` defines v2
and `testdata/golden.json` defines v1. Every implementation has to pass
the vectors in both files.

If you change anything here, the vectors are the specification.

## v2

v2 uses post-quantum cryptography. `SealV2` uses HPKE (RFC 9180) with
the hybrid KEM MLKEM1024-P384, HKDF-SHA256, and AES-256-GCM. An envelope
stays secret unless ML-KEM-1024 and ECDH P-384 are both broken. `SignV2`
uses ML-DSA-65. Both use Go's standard library.

```text
SealV2/OpenV2    02 01 ‖ enc(1665) ‖ AES-256-GCM ciphertext
SignV2/VerifyV2  02 02 ‖ ML-DSA-65 signature(3309)
box public key   02 01 ‖ ML-KEM-1024 key(1568) ‖ P-384 point(97)
sign public key  02 02 ‖ ML-DSA-65 public key(1952)
```

The first byte is the version, `VersionV2`. The second is the suite:
`SuiteSeal` or `SuiteSign`.

```go
const (
	SeedLenV2          = 32
	BoxPublicKeyLenV2  = 2 + 1665
	SignPublicKeyLenV2 = 2 + 1952
	SignatureLenV2     = 2 + 3309
	SealOverheadV2     = 2 + 1665 + 16
)
```

v2 is much larger than v1. A sealed value is 1,683 bytes longer than its
plaintext. v1 added 93 bytes. A signature is 3,311 bytes. v1's was 64
bytes. Recheck every column, header, and body limit sized for v1.

## v2 keys

```go
func GenerateV2() (*KeypairV2, error)
func NewSignKey() (*SignKey, error)
func NewBoxKey() (*BoxKey, error)
func SignKeyFromSeed(seed []byte) (*SignKey, error)
func BoxKeyFromSeed(seed []byte) (*BoxKey, error)

func (key *SignKey) Seed() []byte
func (key *SignKey) Public() []byte
func (key *BoxKey) Seed() []byte
func (key *BoxKey) Public() []byte

func KeyID(public []byte) ([32]byte, error)
```

A `KeypairV2` holds a `SignKey` and a `BoxKey`. They are separate keys.
Each uses its own 32-byte seed. The seed is the whole private key.

`Public` returns a public key to give to other people. Give a box key to
`SealV2` and a sign key to `VerifyV2`. `KeyID` returns a 32-byte name
for either key.

If you already hold a secret, derive a seed from it and call
`SignKeyFromSeed` or `BoxKeyFromSeed`. The same seed always gives the
same key. Never use one seed for both.

```go
func MarshalKeypairV2(keypair *KeypairV2) ([]byte, error)
func UnmarshalKeypairV2(document []byte) (*KeypairV2, error)
```

`MarshalKeypairV2` writes the two seeds as
`{"v":2,"sign_seed":"…","box_seed":"…"}`. Store it as you would any
private key.

`UnmarshalKeypairV2` reads exactly those bytes and nothing else: no
spaces, no final newline, no other order. If the document comes from a
file that somebody may have edited, trim it first.

## Sealing

```go
func SealV2(recipientPublic []byte, context string, aad, plaintext []byte) ([]byte, error)
func OpenV2(key *BoxKey, context string, aad, sealed []byte) ([]byte, error)
```

`SealV2` seals `plaintext` so that only the holder of the recipient's
box key can open it.

The `context` says what the envelope is for. Use 1 to 255 printable
ASCII characters with no space, such as `myapp/grant/v2`. Pick one per
purpose and keep it stable. Opening with another context fails.

`aad` is bound to the envelope but not sealed in it. Give `OpenV2` the
same bytes, or it refuses. Pass `nil` if you have none. It can be up to
65,536 bytes.

The plaintext can be up to 16 MiB. Above that, `SealV2` returns
`ErrTooLargeV2`. To seal something larger, seal it with `SealSym` and
seal its key with `SealV2`.

`SealV2` checks `context` first, then `aad`, then plaintext size, and
finally the recipient's key. It stops at the first problem.

`OpenV2` refuses an envelope if any byte of it has changed. It checks
in this order and stops at the first problem:

1. There is no key: `key` is nil or was not made by a constructor. You
   get an error.
2. The context is not 1 to 255 printable ASCII characters with no
   space. You get an error that says so. This is about how the context
   is written. A well-formed context that is not the one you sealed
   with is step 7.
3. `aad` is over 65,536 bytes. You get an error that says so.
4. The envelope has fewer than two bytes. You get the error of step 7.
5. Its first two bytes are not `02 01`. You get `ErrUnsupportedV2`.
6. The envelope is too short to be one: the error of step 7. An envelope
   too long to hold 16 MiB gets `ErrTooLargeV2`.
7. Anything else means the key, context, `aad`, or envelope may be
   wrong. You get one error, and it does not say which one.

`ErrUnsupportedV2` means the first two bytes are not `02 01`. It does not
say what they are. `OpenV2` reads them before anything is authenticated,
after steps 1 to 4, so anybody can change them and get this error. Use it to say that the
envelope may need a newer version. Do not take it as proof that a newer
version made the envelope. An envelope that opens has had its first two
bytes checked too, because they are part of the AAD. A v1 envelope gets
`ErrUnsupportedV2` too.

An envelope does not say who sealed it. Anybody can seal to a public
key. If the recipient must know the sender, sign the message with
`SignV2`, put the recipient's `KeyID` in what you sign, and seal the
message and the signature together.

An envelope is not tied to one key. A person who holds two box keys can
build one envelope that opens under both keys and returns different
plaintexts. If that matters, sign inside the envelope as above.

A stolen box key opens every envelope ever sealed to it, including ones
an attacker saved earlier. Rotate keys that guard data you keep for a
long time.

## Signing

```go
func SignV2(key *SignKey, context string, message []byte) ([]byte, error)
func VerifyV2(signPublic []byte, context string, message, signature []byte) bool
```

`SignV2` signs `message` under a `context`, which follows the same rule
as sealing. `VerifyV2` returns false for another context, a changed
message, or a key or signature that is not well formed.

Signing the same message twice gives two different signatures, and both
verify. Do not compare signatures or use one as an identifier.

## v1, the legacy version

v1 is P-256 throughout. Do not use it for anything new. It remains so
stored data can still be read and because keymail, amadan, and
seapointish share its bytes. It is byte-compatible with keymail's
`crypto.go`, amadan's `internal/envelope` and `internal/repokey`, and
seapointish's `internal/seal`. `testdata/golden.json` is amadan's pinned
cross-implementation fixture.

### The v1 wire formats

```text
Seal/Open    ephPub(65, uncompressed point) ‖ iv(12) ‖ AES-256-GCM ciphertext
Sign/Verify  ECDSA P-256 over SHA-256(context ‖ 0x00 ‖ msg), raw r‖s (32+32, zero-padded)
```

Signatures are raw r‖s, not ASN.1 DER. A verifier expecting DER will
reject every signature this package produces.

A sealed blob is not unique. Anyone who holds one can create a different
byte string that `Open` accepts and that produces the same plaintext,
without a key. Negating the ephemeral point's Y coordinate leaves the
ECDH shared secret unchanged, and the format does not bind the ephemeral
key to anything. The plaintext remains confidential and intact. Do not
use a sealed blob's bytes to stand for its plaintext: not as a cache or
deduplication key, and not to detect replays. Signing a blob is still
fine, because the signature covers those exact bytes. v2 fixes this:
`OpenV2` refuses any second spelling.

### v1 keys

```go
func Generate() (Keypair, error)
func MarshalKeypair(k Keypair) ([]byte, error)
func UnmarshalKeypair(b []byte) (Keypair, error)
```

A `Keypair` carries both halves. `Keypair.BoxPub` is the public key for
`Seal`, `Keypair.SignPub` the one for `Verify`. They are separate keys
with separate jobs, and using one where the other belongs fails loudly
instead of quietly weakening something.

`UnmarshalKeypair` refuses a v2 document and tells you to call
`UnmarshalKeypairV2`.

### v1 sealing

```go
func Seal(recipientBoxPub []byte, context string, msg []byte) ([]byte, error)
func Open(k Keypair, context string, sealed []byte) ([]byte, error)
```

ECDH P-256 with an ephemeral key, HKDF-SHA256 to a content key, then
AES-256-GCM.

The `context` string is domain separation. The same bytes sealed under
two contexts produce independent ciphertexts, and opening with the wrong
context fails. Pick one per purpose and keep it stable: changing it is a
format break for everything already sealed.

### v1 signing

```go
func Sign(k Keypair, context string, msg []byte) ([]byte, error)
func Verify(signPub []byte, context string, msg, sig []byte) bool
```

The signed digest is `SHA-256(context ‖ 0x00 ‖ msg)`. That `0x00` stops
the context/message boundary being ambiguous: without it, signing
`("ab", "c")` and `("a", "bc")` would produce the same digest.

## Symmetric

The symmetric functions are shared by both versions and are not legacy.

```text
SealSym/OpenSym  iv(12) ‖ AES-256-GCM ciphertext
Derive           HKDF-SHA256, salt=nil, info=context, 32 bytes
```

```go
func NewKey() ([]byte, error)
func Derive(secret []byte, context string) ([]byte, error)
func SealSym(key []byte, msg []byte) ([]byte, error)
func OpenSym(key []byte, sealed []byte) ([]byte, error)
```

`NewKey` mints raw symmetric key bytes for `SealSym`.

`Derive` is HKDF-SHA256 with the context as `info`, producing 32 bytes.
It is how one root secret becomes many purpose-specific keys that cannot
be used interchangeably.

## Invites

```go
func NewInviteSecret() ([]byte, error)
func DeriveInvite(secret []byte, context string) (Invite, error)
func WrapKey(key, secret []byte, context string) (string, error)
func UnwrapKey(wrapped string, secret []byte, context string) ([]byte, error)
```

`DeriveInvite` derives an invite's `id`, `wrapKey` and `claimSecret`
from one root secret by context suffix — `-id`, `-wrap`, `-claim` — with
`claimHash` the hex SHA-256 of the claim secret. `WrapKey` and
`UnwrapKey` are `SealSym` in base64url.

These waited until a consumer pinned their contract. Eleven's messenger
did, and `testdata/invites.json` carries its vectors verbatim — context
`"lchat-invite"` reproduces its wire format byte for byte.

## JS

```go
func JS() []byte
```

The WebCrypto twin as an embedded ES module, so a browser can open what
a server sealed. It passes the same golden vectors, which is what makes
it a twin instead of a second implementation.

The twin supports v1 and the symmetric half. It does not support v2 yet.
