# 🤖 crypto

`amadan.net/rastrillo/rastrillo/crypto`

This package seals data to a public key, signs data, and provides
symmetric encryption. Sealing, signing and deriving a key each take a
context string that says what it is for.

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
`ErrUnsupportedV2` too, but do not pass whatever gets this error to
`Open`: v1 has no `aad`, so it would open a v1 envelope moved there from
another row. Record which version each value is, and go by that.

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
func Generate() (*Keypair, error)
func (kp *Keypair) BoxPub() []byte
func (kp *Keypair) SignPub() []byte
func MarshalKeypair(kp *Keypair) ([]byte, error)
func UnmarshalKeypair(b []byte) (*Keypair, error)
```

A `Keypair` holds two keys. `BoxPub` is the public key for `Seal`, and
`SignPub` is the one for `Verify`. Do not mix them up: both are plain
P-256 points, so `Seal` accepts a `SignPub`, and `Open` then cannot open
what it made. A v2 public key says what it is for, and `SealV2` and
`VerifyV2` refuse the wrong one.

`UnmarshalKeypair` refuses a v2 document and tells you to call
`UnmarshalKeypairV2`.

### v1 sealing

```go
func Seal(recipientBoxPub []byte, context string, plaintext []byte) ([]byte, error)
func Open(kp *Keypair, context string, sealed []byte) ([]byte, error)
```

ECDH P-256 with an ephemeral key, HKDF-SHA256 to a content key, then
AES-256-GCM.

The `context` string is domain separation. The same bytes sealed under
two contexts produce independent ciphertexts, and opening with the wrong
context fails. Pick one per purpose and keep it stable: changing it is a
format break for everything already sealed.

### v1 signing

```go
func Sign(kp *Keypair, context string, msg []byte) ([]byte, error)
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
func Derive(key []byte, context string) []byte
func SealSym(key, plaintext []byte) ([]byte, error)
func OpenSym(key, sealed []byte) ([]byte, error)
```

`NewKey` mints raw symmetric key bytes for `SealSym`.

`Derive` is HKDF-SHA256 with the context as `info`, producing 32 bytes.
It is how one root secret becomes many purpose-specific keys that cannot
be used interchangeably.

## Invites

```go
func NewInviteSecret() (string, error)
func DeriveInvite(context, secret string) (Invite, error)
func WrapKey(kek, key []byte) (string, error)
func UnwrapKey(kek []byte, wrapped string) ([]byte, error)
```

`DeriveInvite` derives an invite's `id`, `wrapKey` and `claimSecret`
from one root secret by context suffix — `-id`, `-wrap`, `-claim` — with
`claimHash` the hex SHA-256 of the claim secret. `WrapKey` and
`UnwrapKey` are `SealSym` and `OpenSym` in base64url. Their `kek`, the
key that the other is wrapped under, is usually the invite's `WrapKey`.

These waited until a consumer pinned their contract. Eleven's messenger
did, and `testdata/invites.json` carries its vectors verbatim — context
`"lchat-invite"` reproduces its wire format byte for byte.

## JS

```go
func JS() []byte
func JSV2() fs.FS
```

These embedded ES modules are WebCrypto twins. A browser can open what a
server sealed, and a server can verify what a browser signed. Each
passes the same golden vectors as the Go code, so each opens what the
other sealed and verifies what the other signed.

`JS` is one file. It supports v1 and the symmetric half.

`JSV2` is v2's twin. Its four files load each other by relative path, so
serve them under one path:

```go
mux.Handle("GET /crypto/", http.StripPrefix("/crypto/",
	http.FileServerFS(crypto.JSV2())))
```

```js
import { sealV2, openV2, signV2, verifyV2 } from "/crypto/crypto-v2.mjs";
```

| File | What it is |
|---|---|
| `crypto-v2.mjs` | The API. Import this file. |
| `pq.mjs` | Chooses a backend for each primitive and tests it. |
| `pq-kat.mjs` | The known answers of that test. |
| `vendor/noble-pq-0.7.1.mjs` | The fallback. The twin fetches it only if it is needed. |

There is no build step. The fallback needs one source in your
Content-Security-Policy: see
[The fallback and your policy](#the-fallback-and-your-policy).

### The v2 API

It mirrors Go's API. Every byte value is a `Uint8Array`. Every function
returns a promise except `marshalKeypairV2`. Each reads its arguments
before returning, so you can zero a seed or reuse a buffer as soon as
you make the call.

```js
generateV2()                         // {signSeed, boxSeed, signPub, boxPub}
signKeyFromSeed(seed)                // {seed, pub}
boxKeyFromSeed(seed)                 // {seed, pub}
marshalKeypairV2(keypair)            // the stored document, a string
unmarshalKeypairV2(document)         // a keypair
keyId(pub)                           // 32 bytes
sealV2(recipientPub, context, aad, plaintext)
openV2(boxKey, context, aad, sealed)
signV2(signKey, context, message)
verifyV2(signPub, context, message, signature)   // true or false
backends()                           // which backend each primitive uses
```

`openV2` and `signV2` take a key from `boxKeyFromSeed` or
`signKeyFromSeed`, or a whole keypair. Pass `null` for `aad` if you have
none.

`sealV2` and `openV2` check their inputs in the same order as `SealV2`
and `OpenV2`. For the AAD, plaintext, envelope and message to sign,
`null` and `undefined` mean no bytes. Any other value that is not a
`Uint8Array` throws a `TypeError`. A call with no working backend
throws `BackendUnavailable`, described below. Every other refusal throws
`CryptoV2Error`. Its `code` says which check failed: `context`, `aad`,
`too_large`, `unsupported`, `refused`, `public_key`, `key`, `seed` or
`keypair`. `refused` is the one error that does not say whether the key,
the context, the AAD or the envelope was wrong. `verifyV2` returns
`false` for anything malformed.

### Backends

The twin uses the browser's own ML-KEM-1024 and ML-DSA-65 where the
browser has them. Where it does not, the twin fetches the fallback file.
Sealing and opening also need SHA-3, which Chromium does not have, so
a page that seals or opens fetches the fallback file there too.
P-384 ECDH, HMAC, SHA-256 and AES-256-GCM are always the browser's.

Before the twin uses any backend, it tests it against known answers from
the golden vectors. Some of those are answers the backend must refuse to
give. If a browser's own primitive fails, the twin does not use it. It
tries the next backend, with the fallback last, and writes a warning to
the console. There is no warning when the browser does not have the
primitive, or cannot derive a P-384 public point, which some browsers
cannot do. If the fallback
fails too, or did not load, every call that needs that primitive throws
`BackendUnavailable`. Sealing and signing are checked separately, so one
can work without the other. Nothing is sealed, opened, signed or
verified by code that has not passed.

A fallback file that did not load is the one failure the twin does not
keep. The error's `reload` is `true`, and the next call fetches the
file again.
[When the fallback does not load](#when-the-fallback-does-not-load)
lists the three reasons. Every other failure is kept until the page is
reloaded.

`backends()` tells you what a page is using.

The fallback is `@noble/post-quantum` 0.7.1 with `@noble/curves` and
`@noble/hashes`, under the MIT licence, bundled into one file.
`crypto/js/vendor/RECORD.md` lists what it is built from and how to
build it again, byte for byte.

### What the fallback costs

- JavaScript is not constant-time. Another tab, process or virtual
  machine on the same hardware that can measure timing may learn bits
  of a secret. The fallback has not been independently audited. The
  twin prefers the browser's own primitives for these reasons.
- On the fallback, opening and signing run in JavaScript every time. So
  does deriving a box key's P-384 public point, once for each key the
  page loads, whenever `(await backends()).p384Point` is `"noble"`. That
  is so in a browser that cannot derive the point natively, and in one
  whose own parts fail the known answers when they are put together.
- You can zero a seed you hold as a `Uint8Array`. You cannot zero one
  that was ever a string. The twin keeps what it derived from a key for
  as long as the key object is reachable, so drop the object as well.
- Your server serves this JavaScript. The twin holds the fallback file
  to its hash, as the next section says. Nothing holds the twin or the
  page: they are trusted exactly as much as every other script you
  serve.

### The fallback and your policy

```go
func JSV2CSPAllow(allow map[string][]string) map[string][]string
```

The twin does not import the fallback file from its URL. It fetches the
file, takes the SHA-256 of what arrived, and compares it with the hash
written in `pq.mjs`. Only if they match does it run anything, and what
it runs is those bytes, from a `blob:` URL that it makes for them and
revokes afterwards.

So the fallback that runs in a page is, byte for byte, the one built
into your rastrillo. That holds whatever happened to the file's own
URL: a server or a cache that sends another file, an import map that
points the URL somewhere else, or a module the page had already loaded
from it. Your application never copies the hash: it is in `pq.mjs`,
and rastrillo's own tests and the bundle's rebuild check it against the
embedded file.

Under Node there is no server and no `blob:` import. There the twin
reads the file from the disk beside `pq.mjs`, holds it to the same
hash, and runs it from a `data:` URL. Your own tests of code that uses
the twin need nothing extra.

The page's policy has to allow that file. The default CSP does not, so
add it:

```go
return rastrillo.Serve(rastrillo.Options{
	Mux:      mux,
	CSPAllow: crypto.JSV2CSPAllow(nil),
})
```

- `JSV2CSPAllow` adds the file's SHA-256, as `'sha256-…'`, to
  `script-src-elem` and nothing else. To allow other sources too, pass
  your own `CSPAllow` map in place of `nil`.
- The hash allows that one file and no other script. `blob:` is not in the
  policy, so a `blob:` URL that your own code makes, from an attachment
  or a download, still cannot run as a script. `'self'` does not cover
  `blob:` URLs: the CSP specification excludes them, and rastrillo's
  browser tests check it in Chromium.
- If you write your own policy in `Options.CSP`, the helper adds the
  hash to its `script-src-elem`, or starts one from your `script-src`.
- The twin fetches the file from beside `pq.mjs`, so `connect-src` has
  to allow your own origin. The default CSP does.

A hash in a policy allows a script element whose `integrity` attribute
has the same hash. So in a page the twin adds a `<script>`
element for the `blob:` URL, waits for it to load, and removes it. It
then imports the same URL to reach the module, which the browser has
already loaded.

Some applications need more:

- **You use the twin in a module worker.** A worker has no script
  elements, so the hash does nothing there. Serve the worker's script
  with a policy of its own that allows `blob:`:

  ```go
  response.Header().Set("Content-Security-Policy",
      rastrillo.DefaultCSP+"; script-src-elem 'self' blob:")
  ```

  That worker can then import any `blob:` URL it is given. The page's
  policy does not change. This replaces the worker's whole policy, so add
  any other source the worker uses, such as a `connect-src` for the
  origin that serves the twin.
- **Your policy has `'unsafe-inline'` for scripts.** Browsers ignore
  `'unsafe-inline'` in a directive that also has a hash, so your inline
  scripts stop running. Allow each by its own hash.
- **Your policy has `'strict-dynamic'`.** The twin already runs if your
  page's own script loaded it, so you do not need `JSV2CSPAllow`. A
  nonce without `'strict-dynamic'` does not cover the fallback: add the
  hash.
- **Your policy has `require-trusted-types-for 'script'`.** The twin
  creates no Trusted Types policy, so the browser refuses the script
  element's URL. The fallback loads only if you have a default policy
  whose `createScriptURL` returns the twin's `blob:` URL.

Firefox before 116 and Safari before 15.6 do not apply a policy's hash to
a script loaded from a URL, so they refuse the fallback. Every Chrome
that can load `pq.mjs` applies it. That comes from MDN's compatibility
data. No browser that old was tried.

#### When the fallback does not load

Every call that needs the fallback throws `BackendUnavailable`. Its
message says which of three things happened:

| What happened | The message says |
|---|---|
| The file did not arrive. The request failed, or the server answered with an error. | `the fallback file did not arrive` |
| Something arrived, and its hash is not the file's. | `what arrived as the fallback file is not the file this rastrillo was built with, and was not run` |
| The file's hash was right, but the import of it failed. | `the import of it failed`, and that a policy which refused it has to allow the file's hash in `script-src-elem`, or `blob:` in a worker, and pass the URL if it requires Trusted Types |

In the first two, the twin ran nothing. In the third, the file was the
right one, but the twin has no fallback to use. A policy refuses an
import before any of the file runs. The twin cannot tell that from
an import that began to run and then failed, so it does not say which.

In all three the error's `reload` is `true`, and the next call fetches
the file again and checks it the same way.

A policy without the hash is the usual reason for the third, and the
browser's console says so: in Chromium, `Loading the script 'blob:…'
violates the following Content Security Policy directive`.

Three things can keep a copy of the file, and the twin treats each
differently:

- **The twin** keeps a fallback that loaded, for the life of the page.
  It does not keep one of the three failures above.
- **The browser's module map** keeps a module by its URL. The twin
  never imports the file's URL, so a module kept under that URL does
  not affect it.
- **The browser's HTTP cache** keeps what your server sent, for as long
  as the server's headers allow. The browser may answer the twin's
  first request from it. After a request that brought no file or the wrong
  one, every later request by the same twin goes past the cache. The
  response can replace the cached copy when caching rules permit: a
  `no-store` response is not stored. The first call can still fail on
  a bad answer that was already cached, and the next call retries. A
  page that is loaded afresh starts with the cache again.

A service worker or a proxy between the browser and your server can
still send the wrong bytes. The twin refuses them each time.

A call can also wait without end, in one case. If your code moves the
twin's script element into another document while it loads, the browser
sends no event and the twin keeps waiting.

One failure is not in the table. If the browser cannot compute the
SHA-256 at all, the twin throws `BackendUnavailable` with `reload`
`false`, runs nothing, and keeps that answer until the page is
reloaded.

To learn when the page loads whether it can seal and sign, and not at
the first seal, call `backends()`:

```js
const using = await backends();
// { kem: "composed", mldsa: "noble", … }                    it can
// { kem: "unavailable: …", mldsa: "unavailable: …", … }     it cannot
```

It chooses each backend the way the first seal and the first signature
would. So it fetches, checks and runs the fallback if this browser
needs it, and fetches nothing if it does not.

#### What the check does not show

The check holds the fallback file to the twin. It does not show that
the twin, or the page that imported it, are the ones you served.
Someone who can change `pq.mjs` can change the hash in it. The page and
the twin's other three files are trusted exactly as much as every other
script you serve.

Tried on 2026-12-14 in Playwright's builds of Chromium 151, Firefox 155
and WebKit 26.6 on Linux, in a page and in a module worker. The fallback
loaded in all three. Sealing and signing with it were checked in
Chromium and Firefox. rastrillo's browser tests run the Chromium cases
on every push. Safari 27.0 on a Mac was tried the same day, in a page:
it ran the fallback, and sealed, opened, signed and verified with it. No
phone was tried.
