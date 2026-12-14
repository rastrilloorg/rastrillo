# noble-pq-0.7.1.mjs: what it is made from

`noble-pq-0.7.1.mjs` is the fallback that `pq.mjs` loads when a browser
has no native ML-KEM-1024, ML-DSA-65, SHA-3 or P-384 key derivation, or
has one that fails its known answers. It is other people's code: three
`@noble` packages by Paul Miller, bundled into one ES module so that an
app can serve it with no build step.

Upstream ships no such file. Releases 0.5.2 to 0.7.1 of
`@noble/post-quantum` carry source archives only, and the npm package is
separate modules that import each other by package name. So this file
is built here, once, from pinned inputs, and anybody can build it again
and get the same bytes.

Do not edit the file. To change it, change the pins or `entry.mjs`,
build it again, and update this record.

## The file

| | |
|---|---|
| File | `crypto/js/vendor/noble-pq-0.7.1.mjs` |
| Size | 151,925 bytes, not minified |
| SHA-256 | `193e9cdeee232b30dd78fad65682c61253e2c10299483069a2224847a89e2f82` |
| Exports | `ml_kem1024`, `ml_dsa65`, `sha3_256`, `shake256`, `p384PublicKey`, and `ml_kem1024_p384` for tests |

The Go test `TestJSV2BundleIsTheRecordedOne` holds the embedded file to
that SHA-256, and to this record.

The same hash is written in `pq.mjs`, as `NOBLE_SHA256`. In a page,
`pq.mjs` fetches this file, runs it only if what arrived has that hash,
and runs those bytes from a `blob:` URL, through a script element that
carries the hash. So the file that runs in a browser is this one, byte
for byte. The hash in `pq.mjs` is typed by whoever raises the version,
as below, and checked three times:
`TestJSV2TwinHoldsTheFallbackToTheFileServed` holds it to the embedded
file, `pq.test.mjs` to the file beside it, and `build.mjs` to the bundle
it rebuilds. The reference page says what a page's
Content-Security-Policy has to allow for that, and what the check does
not show.

The file imports nothing and does not ask where it was loaded from, so
it runs from a `blob:` URL as it does from its own (tried on 2026-12-06
in Chromium 151 and 159 and in WebKit 27.2, and on 2026-12-14 in
Firefox 155).

## Build it again

```
make -C crypto/js/vendor bundle
```

This fetches each input below from the npm registry, rejects any input
whose hashes differ from the pins, runs the pinned esbuild, and compares
the result with the checked-in file, byte for byte. Hub CI runs it on
every push as `make noble-bundle-check`. It needs Node 20 or later,
`tar`, and the network for inputs it has not kept. The registry can
refuse to serve an input. It cannot substitute one.

`make -C crypto/js/vendor bundle-write` writes the file instead of
comparing it.

## Inputs

| Package | Version | Tarball | npm integrity (SHA-512) | SHA-256 |
|---|---|---|---|---|
| `@noble/post-quantum` | 0.7.1 | `https://registry.npmjs.org/@noble/post-quantum/-/post-quantum-0.7.1.tgz` | `sha512-+P9981IiAnVh+rmcubozzVwrEy3XsN/tMhTnvsjV9VDaYpOnNCqWqKo2FLWxbu92YHfjGIlE5XnW175UK+ln+Q==` | `e98947485ff33c322ce75f8ae32cf7041a510dca9b8135f10475c8c10c956bab` |
| `@noble/curves` | 2.4.0 | `https://registry.npmjs.org/@noble/curves/-/curves-2.4.0.tgz` | `sha512-P4/62zrgfH33CneE3Dn4WhJVA22YUU0eR51wKIan4NVRvwsA0YnPTwWGpNbpuacSujmSFLvyzpyuR30+fbq2Ew==` | `55279c71b0201d6c0e58d0206d15825359e02a3932f326ba7b7909ac2d334aa9` |
| `@noble/hashes` | 2.4.0 | `https://registry.npmjs.org/@noble/hashes/-/hashes-2.4.0.tgz` | `sha512-X5XaVWZIBCT7HHZGm5I7ZQXDwLG+bGXuSrMQAW+7Zvl87h1kmc1ZB1VSRJcpUfoUrGQp4Fkoxm5kZ+Ms+aW+eA==` | `e1946149b780017b2564fcc092cb01c04e1d7f20627d0296c17da8868f4436dc` |

`@noble/post-quantum` 0.7.1 pins its dependencies at exactly these
versions of `@noble/curves` and `@noble/hashes`. It also pins
`@noble/ciphers` 2.4.0, which only its Falcon code imports. `entry.mjs`
does not reach Falcon, so `@noble/ciphers` is not fetched and none of it
is in the file.

This directory has two more inputs:

- `entry.mjs` names the bundle's exports. Nothing else is reachable from
  it.
- `banner.txt` supplies the comment at the top of the file. It holds the
  MIT licence text.

The bundler's report of what the file is made of, in bytes:

| Source | Bytes |
|---|---|
| `@noble/curves`: `abstract/weierstrass.js`, `abstract/curve.js`, `abstract/modular.js`, `utils.js`, `abstract/der.js`, `abstract/fft.js`, `nist.js` | 71,796 |
| `@noble/post-quantum`: `ml-dsa.js`, `ml-kem.js`, `hybrid.js`, `utils.js`, `_crystals.js` | 49,826 |
| `@noble/hashes`: `sha3.js`, `sha2.js`, `utils.js`, `_md.js`, `hmac.js`, `_u64.js` | 27,542 |

## Bundler

esbuild 0.28.2. esbuild ships one binary package for each platform, and
the build runs that binary itself, not the `esbuild` package's wrapper.

| Package | Version | For | npm integrity (SHA-512) | SHA-256 |
|---|---|---|---|---|
| `@esbuild/darwin-arm64` | 0.28.2 | a Mac | `sha512-n4KqkOQrraxHJcgjM1RvwbigfQKIKJVpM7xp+KsxiyUSrRdIXnt73VhrPAx0fV44hgfmIVKjxMN9J1t5jySVkw==` | `1980cde09749094452b20d36ff267585ccb3f72749c7bc97291cd9996ccf5a2a` |
| `@esbuild/linux-x64` | 0.28.2 | Linux on x86-64 | `sha512-4xTZr1FUmSoQW4XIWmit3tzQrUTZM+N3P0XV8xROKYF50XfI7xeO90+1bZvNwxIufQ9hDQVRJH5YhgPVF8A/HQ==` | `9573bb2233aab0f9ea7647d5cca9726113cc1768de61d66b17267f4db84488f6` |
| `@esbuild/linux-arm64` | 0.28.2 | Linux on ARM, which hub CI is | `sha512-pW4AC0P3it8c7do9MVM4p51FzHzdM/TZrerurgRcHJ2WTa1VQ1CIq18xncfpBJw4ojkiZZrKW2yIBWBP92j6Ug==` | `a96dbfa41d3ef5dbd1ef22b1c10d5187be9267e86093a870f06402a7ec931596` |

A Mac and hub CI have each built the file, and to the same bytes. The
x86-64 binary is pinned and has not been run: if it built other bytes,
the comparison would stop there.

The `esbuild` package itself, which the build does not run, is
`sha512-HKVLS8dvII+xoKW9kmqxbRKrnWEXfJJr/FZhhJmiqIB0e053QNYFqOBouTMO/k5sID4MvCiUCvv8b9M4h32wIA==`
(SHA-256 `e045f94c235c7adc50e77ba2a579c7bec41b496b6b47c3a7845f7c1e19959a88`).

The command, run in a scratch directory that holds `entry.mjs` and the
three packages unpacked under `node_modules/@noble/`:

```
esbuild entry.mjs --bundle --format=esm --platform=browser \
  --target=es2022 --legal-comments=inline --log-level=warning \
  --banner:js="$(cat banner.txt)" --outfile=noble-pq-0.7.1.mjs
```

It is not minified, so the file can be read and compared with the
packages. It has no source map. `build.mjs` holds the same command and
is what runs it.

## Licences

All three `@noble` packages are under the MIT licence: `@noble/curves`
and `@noble/hashes` with "Copyright (c) 2022 Paul Miller", and
`@noble/post-quantum` with "Copyright (c) 2024 Paul Miller". The files
of `@noble/curves` and `@noble/post-quantum` carry a licence comment,
which the bundle keeps. The built files of `@noble/hashes` carry none,
so the banner holds the whole licence text, with both copyright lines,
and `build.mjs` stops unless the banner has every line of each
package's `LICENSE`.

esbuild is under the MIT licence too. It builds the file and is not in
it.

## Where the inputs come from

These checks were run on 2026-12-05 for every input.

**npm's signatures and provenance.** In an empty directory, with this
as its `package.json`:

```json
{
  "name": "noble-bundle-provenance",
  "version": "0.0.0",
  "private": true,
  "dependencies": {
    "@noble/post-quantum": "0.7.1",
    "@noble/curves": "2.4.0",
    "@noble/hashes": "2.4.0",
    "@noble/ciphers": "2.4.0",
    "esbuild": "0.28.2",
    "@esbuild/darwin-arm64": "0.28.2",
    "@esbuild/linux-arm64": "0.28.2",
    "@esbuild/linux-x64": "0.28.2"
  }
}
```

these two commands, with npm 11.16.0 on Node 24.18.0:

```
npm install --force --ignore-scripts --omit=optional
npm audit signatures
```

answered `8 packages have verified registry signatures` and `8 packages
have verified attestations`. `--force` is there because two of the
three esbuild binaries are for another platform than the one this runs
on, and without it npm stops with `EBADPLATFORM` before it checks
anything. `--omit=optional` keeps out the other 23 platform packages
that `esbuild` names as optional, so that the eight are what is
installed and checked. `--ignore-scripts` runs nothing of theirs.

The `integrity` values in the lock file are the ones above.

```
npm audit signatures --json --include-attestations
```

gives each package's provenance statement, in `attestationBundles`, as
base64 under `dsseEnvelope.payload`: the workflow is its
`predicate.buildDefinition.externalParameters.workflow`, and the commit
the `gitCommit` of its first resolved dependency. Each `@noble` package
names its repository's `release.yml` workflow, run at the release's tag:

| Package | Tag | Commit |
|---|---|---|
| `@noble/post-quantum` | `0.7.1` | `a23736036d4d5b34dd3a9e0ee312fd43d00154ac` |
| `@noble/curves` | `2.4.0` | `656c4364dffa44c64aa0c49914b8000b278b67a9` |
| `@noble/hashes` | `2.4.0` | `663c2aeeffc308ac0cded59bd32f7c212adacfc2` |

esbuild's provenance names `evanw/esbuild`'s `publish.yml`, at commit
`609683d892977362a0f99026cb74b96263d728a9`.

**The maintainer's signature on each tag.** With Paul Miller's keys from
`https://github.com/paulmillr.gpg` in a keyring of their own:

```
git clone --depth 1 --branch 0.7.1 https://github.com/paulmillr/noble-post-quantum.git
git -C noble-post-quantum verify-tag 0.7.1
```

and the same for `noble-curves` and `noble-hashes` at `2.4.0`. Each tag
has a good signature by key
`78A8 9CD1 0959 782E 23FF 8447 6970 79DA 6878 B89B`, and each tag's
commit is the one its package's provenance names.

**The source in each tarball.** The `src/` directory in each `@noble`
tarball is the `src/` directory at its signed tag, file for file. The
JavaScript in the tarball is what the release workflow compiled from
it. That was not compiled again here: npm's provenance is what ties it
to the tag.

## What it reaches

A reading of the 0.7.1 file found none of these. The file computes: it
has no `fetch`, no `import()`, no `eval`, no timer and nothing of the
page's document. The only thing it takes from the browser is
`crypto.getRandomValues`, which it finds through `globalThis`.

`build.mjs` has a tripwire for that, and it is no more than one. It
stops a rebuild whose output has one of a list of names in it as a
whole word, anywhere, in comments and strings too: `fetch`, `import`,
`eval`, `Function`, `document`, `setTimeout` and the like. It also
stops one that uses `globalThis` for anything but that one lookup, or
that reaches a `constructor` through a `constructor`. So
`globalThis["fetch"]` stops it as `fetch(` does.

It cannot see a name that is put together as the code runs, or one that
is not on its list, and it confines nothing. A file that passes it has
not been shown to be harmless. It is there so that a version which grows
one of these in the ordinary way is read before it is vendored. The
tripwire is not a substitute for reading what changed. Read the changed
file when raising a version.

## What is not claimed

- **It is not independently audited.** The README in the 0.7.1 package
  says so and says that its authors audited version 0.6.1 themselves in
  April 2026.
- **It is not constant-time.** The README says this about ML-DSA
  signing in particular. That is why `pq.mjs` prefers a browser's
  native primitive wherever one passes its known answers.

The vectors check the file: every section of
`crypto/testdata/golden-v2.json`, which OpenSSL wrote, also runs against
the JavaScript twin with the backend forced to this file.

## Raising a version

1. Change the pins in `build.mjs`: the version, the URL, npm's
   integrity and the SHA-256, for each package that moves.
   `@noble/post-quantum` pins its own dependencies, so move them
   together.
2. Name the file for the new version, in `build.mjs`, in `pq.mjs` and
   in `crypto/js_v2.go`. Its name is how a browser's cache tells one
   version from the next.
3. `make -C crypto/js/vendor bundle-write`.
4. Read what changed: compare the old file with the new one, which is
   not minified so that this can be done. The tripwire under "What it
   reaches" catches the ordinary names and nothing that hides.
5. Put the new size and SHA-256 here, in `crypto/js_v2_test.go` and in
   `pq.mjs`, where it is `NOBLE_SHA256`. Check the provenance again as
   above, and update this record.
6. Run the crypto package's tests. The vectors decide whether the new
   file is right.
