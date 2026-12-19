# Encryption and signatures

Use `amadan.net/rastrillo/rastrillo/crypto`; never hand-roll a cipher or
call WebCrypto for this. Use v2, whose functions end in `V2`: it is
post-quantum (ML-KEM-1024 with P-384, ML-DSA-65). `Seal`, `Open`, `Sign`
and `Verify` are v1, on P-256: only to read data that already has them.
Full page: `docs/site/reference/crypto.md`.

| You want | Use |
|---|---|
| the server to keep a value secret at rest | `SealSym` with a key from `Derive(secret, "app/purpose/v1")` |
| only one person to read it | `SealV2` to their box public key |
| proof of who wrote it | `SignV2`, `VerifyV2` |
| many people to read one thing | seal it once with `SealSym`, then `SealV2` its key to each |

A server that holds the key can read the data. Call it end-to-end only
when keys are made and kept in the browser, and say plainly that the
server still serves the page's JavaScript.

## Go

```go
keypair, err := crypto.GenerateV2()
if err != nil {
	return err
}
boxPublic, signPublic := keypair.Box.Public(), keypair.Sign.Public()
sealed, err := crypto.SealV2(boxPublic, "app/note/v2", aad, plaintext)
if err != nil {
	return err
}
opened, err := crypto.OpenV2(keypair.Box, "app/note/v2", aad, sealed)
if err != nil {
	return err
}
signature, err := crypto.SignV2(keypair.Sign, "app/post/v2", message)
if err != nil {
	return err
}
valid := crypto.VerifyV2(signPublic, "app/post/v2", message, signature)
```

- **Context:** one fixed string per purpose, 1 to 255 printable ASCII
  characters, no space. Changing it makes stored data unreadable.
- **AAD:** bind what must not be swapped, such as the row's id and owner.
  Opening needs the same bytes.
- **Sizes:** an envelope is 1,683 bytes over its plaintext, which can be
  16 MiB at most. A signature is 3,311 bytes, a public box key 1,667, a
  public sign key 1,954, a seed 32. Size columns, headers and body limits
  for that.
- **Not a sender:** anyone can seal to a public key. To prove the sender,
  sign the message with the recipient's `KeyID` in it, then seal both.
- **Not an id:** signing twice gives two signatures. Never compare them or
  key on them.
- **Seeds are the private keys.** Store one only wrapped, never log it, and
  never use one seed for both a box and a sign key.

## Browser

```go
mux.Handle("GET /crypto/", http.StripPrefix("/crypto/",
	http.FileServerFS(crypto.JSV2())))
// and in rastrillo.Options
CSPAllow: crypto.JSV2CSPAllow(nil),
```

```js
import { sealV2, openV2, signV2, verifyV2 } from "/crypto/crypto-v2.mjs";
```

The functions mirror Go's, take `Uint8Array`s and return promises. Serve
all four files: no build step, no CDN.

- Never add `blob:` to the page's script policy for this: `JSV2CSPAllow`
  allows the one fallback file by its hash. In a module worker, allow
  `blob:` in the worker script's own policy only.
- An inline script allowed by `'unsafe-inline'` stops running beside a
  hash. Move it to a file.
- Handle `BackendUnavailable`: say that this browser cannot do it, and
  never send or store the plaintext instead. If its `reload` is true, a
  retry may work.

## Moving from v1

Record the version beside each value, and call `Open` only for a row
your own records say is v1. Never fall back to it because `OpenV2` gave
`ErrUnsupportedV2`: anybody can change the bytes that decide that, and v1
has no AAD, so a v1 envelope moved from another row would open.

Make new keys rather than deriving them from v1's, make a new content key
and encrypt the data again: a v1 grant somebody copied earlier still
gives away the old content key.
