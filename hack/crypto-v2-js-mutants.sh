#!/bin/sh
# crypto-v2-js-mutants.sh is the done-gate of crypto v2's JavaScript
# slice, made repeatable (docs/superpowers/specs/
# 2026-12-04-crypto-v2-design.md, sections 6 and 12). Each mutant below
# is one way the twin could be wrong. The twin's own tests must fail on
# every one, by a test of their own and not because the file no longer
# loads, and the test named beside the mutant must be among them.
# hack/crypto-v2-mutants.sh does the same for the Go package.
#
# Nothing in the checkout changes. A mutant is a changed copy of one
# file in a scratch copy of crypto/js, with the vectors beside it.
#
#   crypto-v2-js-mutants.sh         every mutant
#   crypto-v2-js-mutants.sh NAME    the mutants whose name holds NAME
#
# It needs node, perl and go, for one section a Chromium, and for the
# last section the bundle's inputs, which are fetched if they are not
# kept. It is not in make ci: some hundred and ten runs of one of the
# twin's test files, of a few Go tests or of a few browser tests, five
# or six minutes.
set -eu

only=${1:-}
root=$(cd "$(dirname "$0")/.." && pwd)

fail() {
    echo "crypto-v2-js-mutants: FAIL: $*" >&2
    exit 1
}

scratch=$(mktemp -d "${TMPDIR:-/tmp}/crypto-v2-js-mutants.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
trap 'exit 130' INT TERM

# copy lays the twin out afresh, as the checkout has it: crypto/js with
# the vectors one directory up.
copy() {
    rm -rf "$scratch/crypto"
    mkdir -p "$scratch/crypto/testdata"
    cp -R "$root/crypto/js" "$scratch/crypto/js"
    cp "$root/crypto/testdata/golden-v2.json" "$scratch/crypto/testdata/"
}

# tests FILE runs one of the twin's test files in the scratch copy. Its
# output is left in $scratch/out.
tests() {
    (cd "$scratch/crypto/js" &&
        node --test --test-reporter=spec "$1") >"$scratch/out" 2>&1
}

copy
for file in golden-v2.test.mjs pq.test.mjs crypto-v2.test.mjs; do
    tests "$file" || {
        cat "$scratch/out" >&2
        fail "$file fails before anything is mutated"
    }
done
echo "ok   unmutated: the three test files pass"

count=0

# mutant NAME FILE TESTS WANT PROGRAM: FILE of crypto/js, with the perl
# PROGRAM run over the whole of it, must make the test whose name
# begins WANT fail when TESTS is run. PROGRAM dies if a substitution
# no longer finds its text, so a mutant can never quietly become a
# no-op.
mutant() {
    name=$1 file=$2 run=$3 want=$4 program=$5
    case "$name" in
    *"$only"*) ;;
    *) return 0 ;;
    esac
    copy
    perl -0pi -e "$program" "$scratch/crypto/js/$file" ||
        fail "$name: the mutation no longer applies to $file"
    ! cmp -s "$root/crypto/js/$file" "$scratch/crypto/js/$file" ||
        fail "$name: the mutation changes nothing in $file"
    node --check "$scratch/crypto/js/$file" 2>/dev/null ||
        fail "$name: the mutant does not parse, which shows nothing"
    if tests "$run"; then
        fail "$name: $run passes"
    fi
    if grep -Eq 'SyntaxError|ERR_MODULE_NOT_FOUND|does not provide an export' \
        "$scratch/out"; then
        cat "$scratch/out" >&2
        fail "$name: the mutant does not load, which shows nothing"
    fi
    grep -Fq "✖ $want" "$scratch/out" || {
        cat "$scratch/out" >&2
        fail "$name: \"$want\" did not fail"
    }
    failed=$(grep -c '^ *✖ ' "$scratch/out" || true)
    echo "ok   $name: $want (with it, $failed lines of failure)"
    count=$((count + 1))
}

v2=crypto-v2.mjs
pq=pq.mjs
vectors=golden-v2.test.mjs
backends=pq.test.mjs
api=crypto-v2.test.mjs

# A twin that composes the KEM wrongly gives none of its known answers,
# so it admits no backend and nothing runs: what fails then is the
# whole run, at its first key.
closed='with the fallback alone'

echo "== the mutations the spec's section 6 lists, in the twin"

mutant info-without-the-key-id $v2 $vectors seal \
    's#\Qconcat(INFO_LABEL, framed(context), framed(keyId));\E#concat(INFO_LABEL, framed(context));# or die'

mutant info-with-a-little-endian-length $v2 $vectors seal \
    's#\Qconcat(INFO_LABEL, framed(context), framed(keyId));\E#concat(INFO_LABEL, framed(context).subarray(0, 4).reverse(), context, framed(keyId));# or die'

mutant aad-without-enc $v2 $vectors seal \
    's#\Qconcat(AAD_LABEL, framed(TAG_SEAL), framed(enc), framed(aad));\E#concat(AAD_LABEL, framed(TAG_SEAL), framed(aad));# or die'

mutant aad-without-the-header $v2 $vectors seal \
    's#\Qconcat(AAD_LABEL, framed(TAG_SEAL), framed(enc), framed(aad));\E#concat(AAD_LABEL, framed(enc), framed(aad));# or die'

# WebCrypto hands out the X coordinate of an ECDH secret and never Y,
# so the twin cannot hash both as the Go mutant does. This is the
# nearest it can come: more than X alone goes into the combiner.
mutant combiner-hashes-more-than-x $pq $vectors "$closed" \
    's#\Qparts.sha3_256(concat(mlkemSecret, p384Secret, sentPoint, keyPoint,\E#parts.sha3_256(concat(mlkemSecret, p384Secret, p384Secret, sentPoint, keyPoint,# or die'

mutant combiner-without-its-label $pq $vectors "$closed" \
    's#\Qparts.sha3_256(concat(mlkemSecret, p384Secret, sentPoint, keyPoint,\E\n\s*\QLABEL));\E#parts.sha3_256(concat(mlkemSecret, p384Secret, sentPoint, keyPoint));# or die'

# SHAKE256(seed) read in the wrong order: the P-384 scalar first, then
# the ML-KEM seed.
mutant seed-expansion-in-the-wrong-order $pq $vectors "$closed" \
    's#\Qfor (let at = 64; at + SCALAR <= stream.length; at += SCALAR) {\E#for (let at = 0; at + SCALAR <= stream.length; at += SCALAR) {# or die;
     s#\QmlkemSeed: stream.subarray(0, 64),\E#mlkemSeed: stream.subarray(at + SCALAR, at + SCALAR + 64),# or die'

mutant sign-with-an-empty-context $v2 $vectors sign \
    's#\Qawait signer.dsa.sign(signer.key, contextIs,\E#await signer.dsa.sign(signer.key, NONE,# or die'

mutant verify-with-an-empty-context $v2 $vectors sign \
    's#\Qawait dsa.verify(pub.subarray(2), contextIs, kept,\E#await dsa.verify(pub.subarray(2), NONE, kept,# or die'

# Both at once agree with each other, so only the vectors, signed by
# OpenSSL under the real context, can tell.
mutant sign-and-verify-with-an-empty-context $v2 $vectors sign \
    's#\Qawait signer.dsa.sign(signer.key, contextIs,\E#await signer.dsa.sign(signer.key, NONE,# or die;
     s#\Qawait dsa.verify(pub.subarray(2), contextIs, kept,\E#await dsa.verify(pub.subarray(2), NONE, kept,# or die'

# The signature's tag trusted over the key's: a signature tagged 02 02
# is checked as ML-DSA-65 whatever tag the key carries.
mutant verify-trusts-the-signatures-tag $v2 $vectors verifyRefused \
    's#\Qif (!isSignPublic(signPub) || !isBytes(signature) ||\E#if (!isBytes(signPub) || signPub.length !== SIGN_PUBLIC_KEY_LENGTH || !isBytes(signature) ||# or die;
     s#\Qsignature[0] !== signPub[0] || signature[1] !== signPub[1] ||\E#!hasTag(signature, TAG_SIGN) ||# or die'

mutant verify-ignores-the-signatures-tag $v2 $vectors verifyRefused \
    's#\Qsignature[0] !== signPub[0] || signature[1] !== signPub[1] ||\E## or die'

mutant key-schedule-on-hkdf-sha384 $v2 $vectors seal \
    's#\Q{ name: "HMAC", hash: "SHA-256" }\E#{ name: "HMAC", hash: "SHA-384" }# or die'

mutant mlkem-without-the-modulus-check $v2 $vectors publicKeys \
    's#\Qif (first >= q || second >= q) return false;\E## or die'

mutant seal-without-the-plaintext-ceiling $v2 $vectors refusalOrder \
    's#\Qif (message.length > MAX_PLAINTEXT) throw refuse.tooLarge();\E## or die'

mutant open-without-the-plaintext-ceiling $v2 $vectors refusalOrder \
    's#\Qif (envelope.length > SEAL_OVERHEAD + MAX_PLAINTEXT) {\E#if (false) {# or die'

# The one the spec gives to the twin alone: Go's standard library takes
# no stream, so only a twin that expands the seed itself can be shown
# reading on past a rejected candidate.
mutant a-rejected-candidate-treated-as-an-error $pq $backends \
    'a rejected P-384 candidate is passed over' \
    's#\Qif (scalarInRange(candidate)) {\E#if (!scalarInRange(candidate)) throw new Error("rejected");\n    {# or die'

echo "== the twin's own: admission, and failing closed"

mutant kem-admission-reduced-to-its-positive-rows $pq $backends \
    'a native KEM that answers a changed ciphertext with the same secret' \
    's#\Qif (!equal(other, known.flippedSecret)) {\E#if (false) {# or die;
     s#\Qif (!await refuses(() => kem.decapsulate(key, enc))) {\E#if (false) {# or die'

mutant kem-admission-without-the-malformed-points $pq $backends \
    'a native KEM that takes a malformed P-384 point is refused' \
    's#\Qif (!await refuses(() => kem.decapsulate(key, enc))) {\E#if (false) {# or die'

mutant a-point-is-not-held-to-the-curve $pq $backends \
    'isPoint takes the points of P-384 and nothing else' \
    's#\Q && (y * y - (x * x - 3n) * x - B) % P === 0n\E## or die'

mutant x-may-be-p-or-more $pq $backends \
    'isPoint takes the points of P-384 and nothing else' \
    's#\Qreturn x < P && y < P && (\E#return y < P && (# or die'

mutant y-may-be-p-or-more $pq $backends \
    'isPoint takes the points of P-384 and nothing else' \
    's#\Qreturn x < P && y < P && (\E#return x < P && (# or die'

mutant the-check-before-importKey-is-gone $pq $backends \
    'a browser that leaves points to the twin seals' \
    's#\Qif (!isPoint(point)) throw\E#if (false) throw# or die'

mutant the-check-before-a-native-KEM-is-gone $pq $backends \
    'a browser with the whole KEM seals' \
    's#\Qreturn checked(kem);\E#return kem;# or die'

mutant a-keys-point-is-not-checked $v2 $backends \
    'a browser that leaves points to the twin seals' \
    's#\Q || !isPoint(body.subarray(1568))\E## or die'

mutant signer-admission-reduced-to-its-positive-rows $pq $backends \
    'a native signer whose verifier always accepts is refused' \
    's#\Qif (await verify(flipped(context, 0), message, signature) !== false) {\E#if (false) {# or die;
     s#\Qif (await verify(context, message, flipped(signature, 100)) !== false ||\E\n\s*\Qawait verify(context, flipped(message, 0), signature) !== false) {\E#if (false) {# or die;
     s#\Qif (await dsa.verify(flipped(key.publicKey, 100), context, message,\E\n\s*\Qsignature) !== false) {\E#if (false) {# or die'

mutant signer-admission-without-signing $pq $backends \
    'a native signer that signs under an empty context is refused' \
    's#\Qif (fresh.length !== DSA_SIGNATURE ||\E\n\s*\Qawait verify(context, message, fresh) !== true) {\E#if (false) {# or die'

mutant a-native-that-fails-is-used-all-the-same $pq $backends \
    'a native signer whose verifier always accepts is refused' \
    's#(      "backend is tried."\);\n)    return false;#$1    return true;# or die'

mutant signer-fails-open-when-the-fallback-fails-too $pq $backends \
    'with a fallback signer that fails (verifierAlwaysAccepts)' \
    's#\Qconst failed = await tried(() => admitDSA(dsa, sha256));\E\n    if \(failed !== ""\) \{#const failed = await tried(() => admitDSA(dsa, sha256));\n    if (false) {# or die'

mutant kem-fails-open-when-the-fallback-fails-too $pq $backends \
    'with a fallback KEM that fails' \
    's#\Qfailed = await tried(() => admitKEM(kem, sha256));\E\n    \}\n    if \(failed !== ""\) \{#failed = await tried(() => admitKEM(kem, sha256));\n    }\n    if (false) {# or die'

mutant verify-answers-when-no-backend-passed $v2 $backends \
    'with a fallback signer that fails (verifierAlwaysAccepts)' \
    's#\Qconst dsa = await pq.dsa();\E\n    return await dsa.verify#let dsa;\n    try {\n      dsa = await pq.dsa();\n    } catch {\n      return false;\n    }\n    return await dsa.verify# or die'

mutant the-known-answers-changed pq-kat.mjs $backends \
    "the known answers are golden-v2.json's" \
    's#(flippedSecret: ")([0-9a-f])#$1 . ($2 eq "0" ? "1" : "0")#e or die'

echo "== others, each of which a vector or a test must also catch"

mutant aad-without-the-callers-aad $v2 $vectors seal \
    's#\Qconcat(AAD_LABEL, framed(TAG_SEAL), framed(enc), framed(aad));\E#concat(AAD_LABEL, framed(TAG_SEAL), framed(enc));# or die'

mutant every-length-little-endian $v2 $vectors seal \
    's#\Qreturn concat([length >>> 24, (length >>> 16) & 0xff,\E\n\s*\Q(length >>> 8) & 0xff, length & 0xff], part);\E#return concat([length \& 0xff, (length >>> 8) \& 0xff, (length >>> 16) \& 0xff, length >>> 24], part);# or die'

# WebCrypto has no ChaCha20-Poly1305 everywhere, so the twin's other
# AEAD is AES-256-GCM with a shorter tag.
mutant aead-with-a-96-bit-tag $v2 $vectors seal \
    's#\QadditionalData: associated, tagLength: 128,\E#additionalData: associated, tagLength: 96,# or die'

mutant key-id-without-its-label $v2 $vectors keys \
    's#\Qconst keyIdOf = (pub) => sha256(concat(KEY_ID_LABEL, pub));\E#const keyIdOf = (pub) => sha256(pub);# or die'

mutant any-context-taken $v2 $vectors contextsRefused \
    's#\Qif (code < 0x21 || code > 0x7e) return null;\E## or die;
     s#\Qif (typeof context !== "string" || context.length < 1 ||\E\n\s*\Qcontext.length > MAX_CONTEXT) {\E#if (typeof context !== "string") {# or die'

mutant another-tag-refused-as-tampering $v2 $vectors openRefused \
    's#\Qif (!hasTag(envelope, TAG_SEAL)) throw refuse.unsupported();\E#if (!hasTag(envelope, TAG_SEAL)) throw refuse.open();# or die'

mutant no-bytes-called-unsupported $v2 $vectors openRefused \
    's#\Qif (envelope.length < 2) throw refuse.open();\E## or die'

mutant sign-without-hedging $pq $vectors sign \
    's#\Qconst options = deterministic === true\E\n\s*\Q? { context, extraEntropy: false } : { context };\E#const options = { context, extraEntropy: false };# or die'

mutant keypair-in-upper-case-hex $v2 $vectors keypairJSON \
    's#\Qconst SEED_HEX = /^[0-9a-f]{64}\E\$/;#const SEED_HEX = /^[0-9a-fA-F]{64}\$/;# or die'

# The whole point of one spelling: a reader of JSON takes them all.
mutant keypair-read-as-json $v2 $vectors keypairJSON \
    's#\Qconst signAt = KEYPAIR_HEAD.length;\E#try {\n    const read = JSON.parse(text);\n    if (read.v === 2 \&\& SEED_HEX.test(read.sign_seed) \&\& SEED_HEX.test(read.box_seed)) {\n      return { signSeed: unhex(read.sign_seed), boxSeed: unhex(read.box_seed) };\n    }\n  } catch {\n    throw refuse.keypair();\n  }\n  const signAt = KEYPAIR_HEAD.length;# or die'

# Firefox calls a key format it has never heard of a syntax error.
mutant a-browser-without-it-warned-about $pq $backends \
    'a browser that calls an unknown key format a syntax error is not' \
    's#\Q || error?.name === "SyntaxError";\E#;# or die'

# One that has the algorithm and then fails with such an error is at
# fault.
mutant a-fault-taken-for-absence $pq $backends \
    'a native signer that takes its key and then fails to sign is' \
    's#\Q        await first();\E#        await first();\n        return await check();# or die'

mutant a-first-fault-tried-again $pq $backends \
    'a native signer that fails the first time only is refused' \
    's#(asked = !absent\(error\);\n\s*)throw error;#$1if (!asked) throw error;# or die'

mutant signer-admission-with-one-key $pq $backends \
    "a native signer that verifies every key's signatures under its first" \
    's#\Qsignature) !== false) {\E\n    \Qreturn "refusing the known signature under another key";\E#signature) === null) {\n    return "";# or die'

mutant key-hands-out-its-own-seed $v2 $api \
    'a key holds copies of what it was given and gives' \
    's#\Qconst key = { seed: taken(checkedSeed(seed)), pub: undefined };\E\n    const state = loadBox#const key = { seed: checkedSeed(seed), pub: undefined };\n    const state = loadBox# or die'

mutant a-keys-kind-read-from-its-public-bytes $v2 $api \
    'a key holds copies of what it was given and gives' \
    's#\Qif (!mine.has(object) && (others.has(object) ||\E#if ((others.has(object) ||# or die'

mutant keypair-error-quotes-the-document $v2 $api \
    "a keypair's errors never quote the document" \
    's#\Q: refuse.keypair();\E\n  \}\n  return \{ signSeed#: new CryptoV2Error("keypair", "not a v2 keypair: " + text);\n  }\n  return { signSeed# or die'

mutant a-sign-key-opens $v2 $api \
    'a key is one kind of key, and a keypair is both' \
    's#\Qthrow refuse.otherKey(kind);\E## or die'

mutant point-prefix-left-to-webcrypto $pq $vectors "$closed" \
    's#\Qif (point.length !== POINT || point[0] !== 0x04) return false;\E## or die'

mutant public-key-point-left-to-webcrypto $v2 $vectors publicKeys \
    's#\Q || !isPoint(body.subarray(1568))\E## or die'

mutant scalar-range-takes-the-order $pq $vectors scalarRejection \
    's#\Qreturn borrow === 1 && any !== 0;\E#return any !== 0;# or die'

mutant scalar-range-takes-zero $pq $vectors scalarRejection \
    's#\Qreturn borrow === 1 && any !== 0;\E#return borrow === 1;# or die'

mutant verify-throws-on-a-malformed-key $v2 $api \
    'verifyV2 answers false to anything malformed, and never throws' \
    's#\Qif (!isSignPublic(signPub) || !isBytes(signature) ||\E#if (!isSignPublic(signPub)) throw refuse.signPublic();\n    if (!isBytes(signature) ||# or die'

echo "== arguments are taken at the call"

# Every function returns a promise, and a caller may zero a seed or
# write over a buffer before it settles. Each of these reads one
# argument from the caller's own array after waiting for something.
# The first two are the fault as it was found: a Buffer's slice is a
# view of the same memory, so a seed zeroed at once made the key of the
# all-zero seed.
taken='a seed is taken at the call, whatever holds it'
after='what is done to an argument after a call changes nothing'

mutant box-key-seed-sliced $v2 $api "$taken" \
    's#\Qconst key = { seed: taken(checkedSeed(seed)), pub: undefined };\E\n    const state = loadBox#const key = { seed: checkedSeed(seed).slice(), pub: undefined };\n    const state = loadBox# or die'

mutant sign-key-seed-sliced $v2 $api "$taken" \
    's#\Qconst key = { seed: taken(checkedSeed(seed)), pub: undefined };\E\n    const state = loadSigner#const key = { seed: checkedSeed(seed).slice(), pub: undefined };\n    const state = loadSigner# or die'

mutant a-callers-box-key-loaded-from-its-own-array $v2 $api "$taken" \
    's#\QloadBox(taken(seed))\E#loadBox(seed)# or die'

mutant a-callers-sign-key-loaded-from-its-own-array $v2 $api "$taken" \
    's#\QloadSigner(taken(seed))\E#loadSigner(seed)# or die'

mutant aad-read-after-waiting $v2 $api "$after" \
    's#\Qreturn taken(out);\E#return out;# or die'

mutant plaintext-read-after-waiting $v2 $api "$after" \
    's#\Qconst kept = taken(message);\E#const kept = message;# or die'

mutant recipient-key-read-after-waiting $v2 $api "$after" \
    's#\Qconst own = taken(pub);\E#const own = pub;# or die'

mutant envelope-read-after-waiting $v2 $api "$after" \
    's#\Qconst kept = taken(envelope);\E#const kept = envelope;# or die'

mutant signed-message-read-after-waiting $v2 $api "$after" \
    's#\Qconst kept = taken(given(message, "message"));\E#const kept = given(message, "message");# or die'

mutant verify-reads-its-arguments-after-waiting $v2 $api "$after" \
    's#\Q[signPub, body, signature].map(taken);\E#[signPub, body, signature];# or die'

echo "== a fallback file that did not load"

# The one failure that is not final has to say so, be asked for again,
# and be the only one that does either.
unloaded='with a request that failed, every call throws and says so'

mutant a-fallback-that-did-not-load-is-not-marked $pq $backends "$unloaded" \
    's#\Q{ cause, reload: true });\E#{ cause });# or die'

mutant a-fallback-that-did-not-load-is-kept-as-the-choice $pq $backends \
    "$unloaded" \
    's#\Qif (failure.reload) chosen = undefined;\E## or die'

mutant a-fallback-that-did-not-load-is-kept-by-the-loader $pq $backends \
    "$unloaded" \
    's#\Qloading = undefined;\E\n      throw error;#throw error;# or die'

mutant every-failure-says-reload $pq $backends \
    'with a fallback KEM that fails' \
    's#\Qthis.reload = options.reload === true;\E#this.reload = true;# or die'

mutant an-answer-that-is-an-error-is-read-all-the-same $pq $backends \
    'with an answer of 503, every call throws and says so' \
    's#\Qif (response.ok !== true) {\E#if (false) {# or die'

echo "== a fallback held to its hash"

# The twin runs the fallback only from bytes it has fetched and found
# to have the hash it carries. Each mutant is one way for other code to
# run in the fallback's place, or for the twin to say less than it
# knows of why nothing ran.
notfile='what arrives and is not the file is not run'
inpart="a hash that agrees with the file's only in part"
thebytes='the fallback that runs is the bytes that were fetched'
compared='if (!equal(await sha256(content), wanted)) {'
importfails='with an import that fails, every call throws'

mutant the-hash-is-not-compared $pq $backends "$notfile" \
    "s#\\Q$compared\\E#if (false) {# or die"

mutant the-hash-is-compared-by-its-first-bytes $pq $backends "$inpart" \
    "s#\\Q$compared\\E#if (!equal((await sha256(content)).subarray(0, 8), wanted.subarray(0, 8))) {# or die"

mutant the-hash-is-compared-by-its-last-bytes $pq $backends "$inpart" \
    "s#\\Q$compared\\E#if (!equal((await sha256(content)).subarray(24, 32), wanted.subarray(24))) {# or die"

mutant a-hash-that-could-not-be-had-is-taken-as-right $pq $backends \
    'a file whose hash could not be worked out is not run' \
    "s#\\Q$compared\\E#if (!equal(await sha256(content).catch(() => wanted), wanted)) {# or die"

mutant the-file-is-run-and-then-held-to-its-hash $pq $backends "$notfile" \
    "s#\\Q$compared\\E#await run(content);\n    $compared# or die"

mutant the-file-is-imported-from-its-address $pq $backends "$thebytes" \
    's#\Qreturn await run(content);\E#return await import(file);# or die'

mutant what-is-run-is-fetched-a-second-time $pq $backends "$thebytes" \
    's#\Qreturn await run(content);\E#return await run(bytes(await (await get(file)).arrayBuffer()));# or die'

mutant an-import-that-failed-says-nothing-of-the-policy $pq $backends \
    "$importfails" \
    's#\Qthrow notLoaded("the fallback file arrived whole, and the import " +\E#throw error; notLoaded("the fallback file arrived whole, and the import " +# or die'

mutant callers-that-wait-together-each-fetch $pq $backends \
    'callers that wait together are served by one request' \
    's#\Qloading ??= verified()\E#loading = verified()# or die'

mutant callers-that-wait-together-each-fetch-a-file-that-fails $pq \
    $backends 'callers that wait together share a request that fails' \
    's#\Qloading ??= verified()\E#loading = verified()# or die'

# What the browser's HTTP cache may answer: the first request, and none
# after one that brought no file or another file. An import that failed
# had the right bytes, and the cache may go on answering.
mutant the-cache-answers-again-after-another-file $pq $backends \
    'after a file that was not the one, the next call asks again' \
    's#      cache = "reload";\n(      throw notLoaded\("what arrived)#$1# or die'

mutant the-cache-answers-again-after-no-file $pq $backends "$unloaded" \
    's#      cache = "reload";\n(      throw notLoaded\("the fallback file did not arrive")#$1# or die'

mutant the-cache-is-passed-by-from-the-first $pq $backends "$thebytes" \
    's#\Qlet cache = "default";\E#let cache = "reload";# or die'

mutant the-request-does-not-say-what-the-cache-may-do $pq $backends \
    "$thebytes" \
    's#\Qawait get(file, { cache });\E#await get(file);# or die'

mutant an-import-that-failed-passes-the-cache-by $pq $backends \
    "$importfails" \
    's#(    \} catch \(error\) \{\n)(      throw notLoaded\("the fallback file arrived whole)#$1      cache = "reload";\n$2# or die'

mutant the-twin-holds-another-hash $pq $backends \
    'NOBLE_SHA256 is the hash of the fallback file' \
    's#\Q"193e9cdeee232b30\E#"093e9cdeee232b30# or die'

mutant under-node-the-file-is-asked-of-a-server $pq $backends \
    'under Node the twin holds the file on its own disk to the hash' \
    's#\Qimport.meta.url.startsWith("file:")\E#false# or die'

mutant under-node-the-file-is-run-from-its-path $pq $backends \
    'under Node what runs is the bytes that were hashed' \
    's#\Qreturn import("data:text/javascript;base64," + btoa(text));\E#return import(new URL(NOBLE, import.meta.url).href);# or die'

# The Go half: the hash the twin carries is the hash of the file the
# binary serves, and crypto.JSV2CSPAllow adds what lets the bytes run
# and no more. gomutant NAME FILE WANT PROGRAM: FILE of crypto, with
# PROGRAM run over it, must make the Go test WANT fail, through go test
# -overlay, which reaches an embedded file too. TAGS and RUN are for
# browsermutant below.
gomutant() {
    name=$1 file=$2 want=$3 program=$4
    case "$name" in
    *"$only"*) ;;
    *) return 0 ;;
    esac
    cp "$root/crypto/$file" "$scratch/mutated"
    perl -0pi -e "$program" "$scratch/mutated" ||
        fail "$name: the mutation no longer applies to crypto/$file"
    ! cmp -s "$root/crypto/$file" "$scratch/mutated" ||
        fail "$name: the mutation changes nothing in crypto/$file"
    printf '{"Replace":{"%s":"%s"}}\n' "$root/crypto/$file" \
        "$scratch/mutated" >"$scratch/overlay.json"
    if (cd "$root" && go test -p 4 -count=1 -overlay "$scratch/overlay.json" \
        ${TAGS:+-tags "$TAGS"} -run "${RUN:-^TestJSV2}" -v ./crypto) \
        >"$scratch/out" 2>&1; then
        fail "$name: the Go tests pass"
    fi
    if grep -q 'build failed' "$scratch/out"; then
        cat "$scratch/out" >&2
        fail "$name: the mutant does not build, which shows nothing"
    fi
    grep -q "^--- FAIL: $want " "$scratch/out" || {
        cat "$scratch/out" >&2
        fail "$name: $want did not fail"
    }
    echo "ok   $name: $want"
    count=$((count + 1))
}

held=TestJSV2TwinHoldsTheFallbackToTheFileServed
allowed=TestJSV2CSPAllowAddsOneSourceToOneDirective

gomutant the-twins-hash-is-not-the-served-files js/pq.mjs $held \
    's#\Q"193e9cdeee232b30\E#"093e9cdeee232b30# or die'

gomutant the-served-file-is-not-the-one-the-twin-holds \
    js/vendor/noble-pq-0.7.1.mjs $held \
    's#\z#\n# or die'

gomutant the-twin-holds-two-hashes js/pq.mjs $held \
    's#(\nexport const NOBLE_SHA256 =\n  "[0-9a-f]{64}";\n)#$1$1# or die'

gomutant the-hash-is-allowed-in-script-src js_v2.go $allowed \
    's#\QjsDirectiveV2 = "script-src-elem"\E#jsDirectiveV2 = "script-src"# or die'

gomutant every-blob-is-allowed-and-not-the-file js_v2.go $allowed \
    's#\Qsource := jsSourceV2()\E#source := "blob:"; _ = jsSourceV2# or die'

gomutant every-blob-is-allowed-beside-the-file js_v2.go $allowed \
    's#\Qslices.Clone(added[jsDirectiveV2]), source)\E#slices.Clone(added[jsDirectiveV2]), source, "blob:")# or die'

gomutant the-hash-allowed-is-of-another-file js_v2.go $allowed \
    's#\Qsha256.Sum256(bundle)\E#sha256.Sum256(bundle[1:])# or die'

gomutant the-app-allows-the-file-and-nothing-of-its-own js_v2.go $allowed \
    's#\Qadded := maps.Clone(allow)\E#added := maps.Clone(map[string][]string(nil))# or die'

gomutant the-apps-own-map-is-written-to js_v2.go $allowed \
    's#\Qadded := maps.Clone(allow)\E#added := allow; _ = maps.Clone(allow)# or die'

gomutant the-apps-own-list-is-written-to js_v2.go $allowed \
    's#\Qslices.Clone(added[jsDirectiveV2]), source)\E#added[jsDirectiveV2], source)# or die'

gomutant the-source-is-added-at-every-asking js_v2.go $allowed \
    's#\Qif !slices.Contains(added[jsDirectiveV2], source) {\E#if len(added) >= 0 {# or die'

echo "== the fallback in a browser"

# What only a browser shows: that the bytes run from a blob: address
# under the framework's own policy, that no other blob: script does,
# and that nothing a page does to the file's address reaches what runs. These run the browser tests of
# crypto/fallback_browser_test.go, so they need a Chromium, found as
# the harness finds one.
browsermutant() {
    TAGS=browser RUN='^TestJSTwinV2Fallback' gomutant "$@"
}

case "the-fallback-in-a-browser" in
*"$only"*)
    (cd "$root" && go test -p 4 -count=1 -tags browser \
        -run '^TestJSTwinV2Fallback' ./crypto) >"$scratch/out" 2>&1 || {
        cat "$scratch/out" >&2
        fail "the fallback's browser tests fail before anything is mutated"
    }
    echo "ok   unmutated: the fallback's browser tests pass"
    ;;
esac

browsermutant the-fallback-in-a-browser-is-imported-from-its-address \
    js/pq.mjs TestJSTwinV2FallbackIsNotWhatWasPreloaded \
    's#\Qreturn await run(content);\E#return await import(file);# or die'

browsermutant the-fallback-in-a-browser-is-not-held-to-its-hash \
    js/pq.mjs TestJSTwinV2FallbackThatIsNotTheFileIsNotRun \
    "s#\\Q$compared\\E#if (false) {# or die"

browsermutant the-fallback-in-a-browser-is-a-blob-of-no-type \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Q{ type: "text/javascript" }\E#{}# or die'

browsermutant the-fallback-in-a-browser-leaves-its-address-behind \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\QURL.revokeObjectURL(address);\E#void address;# or die'

# Chromium has a blob's bytes as soon as a load of it begins, so it
# runs an address that is taken back at once: what fails then is the
# test's own watch. In a page it is that the address was not taken back
# before its element had loaded. In a worker, which has no element, it
# is that the address was not taken back in the run of script that made
# it. Neither watches that the import had come to an end.
browsermutant the-fallback-in-a-browser-does-not-wait-for-its-element \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qawait loadElement(address);\E#loadElement(address).catch(() => {});# or die'

browsermutant the-fallback-in-a-worker-loses-its-address-too-soon \
    js/pq.mjs TestJSTwinV2FallbackInAWorker \
    's#\Qreturn await import(address);\E#return import(address);# or die'

browsermutant the-fallback-in-a-browser-has-no-element \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qif (globalThis.document !== undefined) await loadElement(address);\E## or die'

browsermutant the-fallback-in-a-worker-asks-for-an-element \
    js/pq.mjs TestJSTwinV2FallbackInAWorker \
    's#\Qif (globalThis.document !== undefined) await\E#await# or die'

browsermutant the-fallback-in-a-browser-carries-no-hash \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qscript.integrity = NOBLE_INTEGRITY;\E## or die'

browsermutant the-fallback-in-a-browser-leaves-its-element-behind \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qscript.remove();\E## or die'

browsermutant the-fallback-in-a-browser-empties-its-element-only \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qscript.remove();\E#script.removeAttribute("src");# or die'

browsermutant the-fallback-in-a-browser-leaves-a-refused-element \
    js/pq.mjs TestJSTwinV2FallbackIsRefusedByAPolicyWithoutItsHash \
    's#(?s)\} finally \{\n    (script\.remove\(\);)\n  \}#$1\n  } finally {\n  }# or die'

browsermutant the-fallback-in-a-browser-has-every-blob-allowed \
    js_v2.go TestJSTwinV2FallbackAllowsNoOtherBlob \
    's#\Qsource := jsSourceV2()\E#source := "blob:"; _ = jsSourceV2# or die'

browsermutant the-fallback-in-a-browser-is-asked-of-the-cache-again \
    js/pq.mjs TestJSTwinV2FallbackIsAskedForPastTheCache \
    's#\Qreturn fetch(url, init);\E#return fetch(url);# or die'

browsermutant the-fallback-in-a-browser-is-looked-for-on-a-disk \
    js/pq.mjs TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\Qimport.meta.url.startsWith("file:")\E#true# or die'

browsermutant the-fallback-in-a-browser-is-allowed-in-script-src \
    js_v2.go TestJSTwinV2FallbackRunsWhereTheAppAllowsIt \
    's#\QjsDirectiveV2 = "script-src-elem"\E#jsDirectiveV2 = "script-src"# or die'

echo "== the order of refusal"

mutant seal-checks-the-plaintext-before-the-aad $v2 $vectors refusalOrder \
    's#(    const associated = checkedAAD\(aad\);\n)(    const message = given\(plaintext, "plaintext"\);\n    if \(message.length > MAX_PLAINTEXT\) throw refuse.tooLarge\(\);\n)#$2$1# or die'

mutant aad-checked-before-the-context $v2 $vectors refusalOrder \
    's#(    const contextIs = checkedContext\(context\);\n)(    const associated = checkedAAD\(aad\);\n)(    const message)#$2$1$3# or die;
     s#(    const contextIs = checkedContext\(context\);\n)(    const associated = checkedAAD\(aad\);\n)(    const envelope)#$2$1$3# or die'

mutant open-checks-the-context-before-the-key $v2 $api \
    'no key is refused before anything else is looked at' \
    's#(    seedOf\(boxKey, "box"\);\n)(    const contextIs = checkedContext\(context\);\n)#$2$1# or die'

mutant open-reads-the-envelope-before-its-arguments $v2 $vectors refusalOrder \
    's#(    const contextIs = checkedContext\(context\);\n    const associated = checkedAAD\(aad\);\n)(    const envelope = given\(sealed, "sealed"\);\n    if \(envelope.length < 2\) throw refuse.open\(\);\n    if \(!hasTag\(envelope, TAG_SEAL\)\) throw refuse.unsupported\(\);\n)#    const envelope = given(sealed, "sealed");\n    if (envelope.length < 2) throw refuse.open();\n    if (!hasTag(envelope, TAG_SEAL)) throw refuse.unsupported();\n$1# or die'

mutant open-checks-the-length-before-the-tag $v2 $vectors refusalOrder \
    's#(    if \(!hasTag\(envelope, TAG_SEAL\)\) throw refuse.unsupported\(\);\n)(    if \(envelope.length < SEAL_OVERHEAD\) throw refuse.open\(\);\n)#$2$1# or die'

echo "== the vendored bundle"

# The fallback file has two guards, and each must catch what the other
# would if it were gone: a hash pinned in the Go test, which fails in
# any go test, and the rebuild that make noble-bundle-check runs in hub
# CI, which fails where the pins and the file do not agree. The file's
# one changed byte is in a comment, so every other test still passes.
vendor=crypto/js/vendor
bundle=$vendor/noble-pq-0.7.1.mjs
export NOBLE_BUNDLE_CACHE="${NOBLE_BUNDLE_CACHE:-$root/.build/noble-bundle}"

# changed NAME FILE PROGRAM makes the scratch copy with one file of the
# vendor directory changed.
changed() {
    copy
    perl -0pi -e "$3" "$scratch/$vendor/$2" ||
        fail "$1: the mutation no longer applies to $2"
    ! cmp -s "$root/$vendor/$2" "$scratch/$vendor/$2" ||
        fail "$1: the mutation changes nothing in $2"
}

# rebuilt NAME WANT: the rebuild of the scratch copy must stop, saying
# WANT.
rebuilt() {
    if (cd "$scratch/$vendor" && node build.mjs check) \
        >"$scratch/out" 2>&1; then
        fail "$1: the rebuild passes"
    fi
    grep -Fq "$2" "$scratch/out" || {
        cat "$scratch/out" >&2
        fail "$1: the rebuild did not stop with \"$2\""
    }
    echo "ok   $1: the rebuild stops: $2"
    count=$((count + 1))
}

one_byte='s#Do not edit it:#Do not edit iT:# or die'

case bundle-changed-by-a-byte in *"$only"*)
    changed bundle-changed-by-a-byte noble-pq-0.7.1.mjs "$one_byte"
    printf '{"Replace":{"%s":"%s"}}\n' "$root/$bundle" "$scratch/$bundle" \
        >"$scratch/overlay.json"
    if (cd "$root" && go test -p 4 -count=1 -overlay "$scratch/overlay.json" \
        -run '^TestJSV2BundleIsTheRecordedOne$' ./crypto) \
        >"$scratch/out" 2>&1; then
        fail "bundle-changed-by-a-byte: the Go test passes"
    fi
    grep -q '^--- FAIL: TestJSV2BundleIsTheRecordedOne ' "$scratch/out" || {
        cat "$scratch/out" >&2
        fail "bundle-changed-by-a-byte: the Go test did not fail"
    }
    echo "ok   bundle-changed-by-a-byte: TestJSV2BundleIsTheRecordedOne"
    count=$((count + 1))
    # The same file where the Go test's pin is gone, or was edited to
    # match: the rebuild does not have the pin to be fooled by.
    rebuilt bundle-changed-and-its-hash-check-removed \
        'does not match the pinned build'
    ;;
esac

case a-pin-changed in *"$only"*)
    changed a-pin-changed build.mjs \
        's#sha256: "e98947485ff33c32#sha256: "f98947485ff33c32# or die'
    rebuilt a-pin-changed 'not the pinned'
    ;;
esac

case the-entry-exports-another-name in *"$only"*)
    changed the-entry-exports-another-name entry.mjs \
        's#\Qexport { sha3_256, shake256 }\E#export { sha3_256, sha3_512, shake256 }# or die'
    rebuilt the-entry-exports-another-name \
        'does not match the pinned build'
    ;;
esac

# A bundle that names a way to reach outside itself is stopped before
# it is compared with anything, so that a version of an input which
# fetches or evaluates is read by somebody before a rebuild vendors it.
# It is a tripwire for the ordinary spellings and these three indirect
# ones, and confines nothing: a name put together as the code runs
# passes it.
reaches() {
    case $1 in *"$only"*)
        changed "$1" entry.mjs \
            's#\Q// p384PublicKey is\E#export const reach = () => '"$2"';\n// p384PublicKey is# or die'
        rebuilt "$1" "$3"
        ;;
    esac
}

reaches the-bundle-reaches-outside-itself 'fetch("/")' \
    'the bundle has "fetch" in it, and is meant only to compute'

reaches the-bundle-reaches-outside-itself-by-name \
    'globalThis["fetch"]("/")' \
    'the bundle has "fetch" in it, and is meant only to compute'

reaches the-bundle-takes-more-from-globalThis \
    'globalThis["na" + "me"]' \
    'the bundle uses globalThis for more than'

reaches the-bundle-reaches-the-function-constructor \
    '[].constructor.constructor("return 1")()' \
    'the bundle reaches a constructor through a constructor'

case the-record-is-behind in *"$only"*)
    changed the-record-is-behind RECORD.md \
        's#193e9cdeee232b30#093e9cdeee232b30# or die'
    rebuilt the-record-is-behind 'RECORD.md does not have'
    ;;
esac

case the-twin-is-behind in *"$only"*)
    changed the-twin-is-behind ../pq.mjs \
        's#"193e9cdeee232b30#"093e9cdeee232b30# or die'
    rebuilt the-twin-is-behind 'pq.mjs does not hold the bundle'
    ;;
esac

case the-banner-drops-a-line-of-the-licence in *"$only"*)
    changed the-banner-drops-a-line-of-the-licence banner.txt \
        's#\Q// all copies or substantial portions of the Software.\E\n## or die'
    rebuilt the-banner-drops-a-line-of-the-licence \
        "banner.txt does not hold this line"
    ;;
esac

[ "$count" -gt 0 ] || fail "no mutant is named *$only*"
echo "mutants tried: $count, and the twin's tests failed on each"
