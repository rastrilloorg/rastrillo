#!/bin/sh
# crypto-v2-mutants.sh is the done-gate of crypto v2's Go slice, made
# repeatable (docs/superpowers/specs/2026-12-04-crypto-v2-design.md,
# sections 6 and 12). Each mutant below is one way the package, or the
# standard library under it, could be wrong. The crypto package's tests
# must fail on every one, by a test of their own and not by a build
# error, and the test named beside the mutant must be among them.
#
# Nothing in the checkout changes. A mutant is a changed copy of one
# file, put into the build with go test -overlay. The standard library
# is mutated the same way, in a copy of GOROOT: go refuses an overlay
# over the module cache, which is where a fetched toolchain lives.
#
#   crypto-v2-mutants.sh         every mutant
#   crypto-v2-mutants.sh NAME    the mutants whose name holds NAME
#
# It needs perl. It is not in make ci: some thirty runs of one
# package's tests, a minute or two.
set -eu

only=${1:-}
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

fail() {
    echo "crypto-v2-mutants: FAIL: $*" >&2
    exit 1
}

scratch=$(mktemp -d "${TMPDIR:-/tmp}/crypto-v2-mutants.XXXXXX")
# The toolchain's files are read-only, and so is a copy of them.
cleanup() {
    chmod -R u+w "$scratch" 2>/dev/null || true
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# cp -c clones on APFS and costs no space; elsewhere it is a plain copy
# of some 250 MB, gone again when the script ends.
goroot=$(go env GOROOT)
cp -Rc "$goroot" "$scratch/goroot" 2>/dev/null || {
    cleanup
    mkdir -p "$scratch"
    cp -R "$goroot" "$scratch/goroot"
}

# tests OVERLAY runs the crypto package's tests with that overlay, on
# the copied GOROOT. Its output is left in $scratch/out.
tests() {
    GOROOT="$scratch/goroot" GOTOOLCHAIN=local \
        PATH="$scratch/goroot/bin:$PATH" \
        go test -p 4 -count=1 -timeout 10m -overlay "$1" ./crypto \
        >"$scratch/out" 2>&1
}

echo '{"Replace":{}}' >"$scratch/overlay.json"
tests "$scratch/overlay.json" || {
    cat "$scratch/out" >&2
    fail "the tests fail before anything is mutated"
}
echo "ok   unmutated: $(tail -n 1 "$scratch/out")"

count=0

# mutant NAME FILE TEST PROGRAM: FILE, with the perl PROGRAM run over
# the whole of it, must make TEST fail. A FILE beginning GOROOT/ is the
# standard library's. PROGRAM dies if one of its substitutions no
# longer finds its text, so a mutant can never quietly become a no-op.
mutant() {
    name=$1 file=$2 want=$3 program=$4
    case "$name" in
    *"$only"*) ;;
    *) return 0 ;;
    esac
    case "$file" in
    GOROOT/*) path=$scratch/goroot/${file#GOROOT/} ;;
    *) path=$root/$file ;;
    esac
    perl -0pe "$program" "$path" >"$scratch/mutated.go" ||
        fail "$name: the mutation no longer applies to $file"
    ! cmp -s "$path" "$scratch/mutated.go" ||
        fail "$name: the mutation changes nothing in $file"
    printf '{"Replace":{"%s":"%s"}}\n' "$path" "$scratch/mutated.go" \
        >"$scratch/overlay.json"
    if tests "$scratch/overlay.json"; then
        fail "$name: the tests pass"
    fi
    if grep -Eq '\[(build|setup) failed\]' "$scratch/out"; then
        cat "$scratch/out" >&2
        fail "$name: the mutant does not build, which shows nothing"
    fi
    grep -q "^--- FAIL: $want " "$scratch/out" || {
        cat "$scratch/out" >&2
        fail "$name: $want did not fail"
    }
    failed=$(sed -n 's/^--- FAIL: \([A-Za-z0-9_]*\) .*/\1/p' \
        "$scratch/out" | tr '\n' ' ')
    echo "ok   $name: $failed"
    count=$((count + 1))
}

seal=crypto/v2_seal.go
sign=crypto/v2_sign.go
pq=GOROOT/src/crypto/hpke/pq.go

echo "== the mutations the spec's section 6 lists for Go"

mutant info-without-the-key-id $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qreturn appendFramedV2(info, id[:])\E#_ = id\n\treturn info# or die'

mutant info-with-a-little-endian-length $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qinfo = appendFramedV2(info, []byte(context))\E#info = binary.LittleEndian.AppendUint32(info,\n\t\tuint32(len(context)))\n\tinfo = append(info, context...)# or die'

mutant aad-without-enc $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qframed = appendFramedV2(framed, enc)\E## or die'

mutant aad-without-the-header $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qframed = appendFramedV2(framed, []byte{VersionV2, SuiteSeal})\E## or die'

# X and Y both hashed: the combiner is given the whole shared point
# where the draft, and Go, give it the X coordinate alone.
mutant combiner-hashes-x-and-y $pq \
    TestGoldenKEMVectorsAreWhatCryptoHPKEDecapsulates \
    's#\Q"crypto/internal/fips140/drbg"\E#"crypto/internal/fips140/drbg"\n\t"crypto/internal/fips140/nistec"# or die;
     s#\Qpk.kem.sharedSecret(ssPQ, ssT, ctT, pk.t.Bytes())\E#pk.kem.sharedSecret(ssPQ, bothCoordinates(ssT, skE.Bytes(), pk.t.Bytes()), ctT, pk.t.Bytes())# or die;
     s#\Qk.kem.sharedSecret(ssPQ, ssT, ctT, k.t.PublicKey().Bytes())\E#k.kem.sharedSecret(ssPQ, bothCoordinates(ssT, k.t.(*ecdh.PrivateKey).Bytes(), ctT), ctT, k.t.PublicKey().Bytes())# or die;
     s#\z#\nfunc bothCoordinates(x, scalar, point []byte) []byte {\n\tshared, err := nistec.NewP384Point().SetBytes(point)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\tif _, err := shared.ScalarMult(shared, scalar); err != nil {\n\t\tpanic(err)\n\t}\n\tboth := shared.Bytes()[1:]\n\tif !bytes.Equal(both[:len(x)], x) {\n\t\tpanic("the shared point is not the one ECDH reached")\n\t}\n\treturn both\n}\n# or die'

mutant combiner-without-its-label $pq \
    TestGoldenKEMVectorsAreWhatCryptoHPKEDecapsulates \
    's#\Qh.Write([]byte(kem.label))\E## or die'

# SHAKE256(seed) read in the wrong order: the P-384 scalar first, then
# the ML-KEM seed.
mutant seed-expansion-in-the-wrong-order $pq \
    TestV2SeedsGiveTheGoldenPublicKeysAndKeyIDs \
    's#\QseedPQ := make([]byte, mlkem.SeedSize)\E\n\t\Qs.Read(seedPQ)\E#seedT := make([]byte, kem.curveSeedSize)\n\ts.Read(seedT)\n\tseedPQ := make([]byte, mlkem.SeedSize)\n\ts.Read(seedPQ)# or die;
     s#\QseedT := make([]byte, kem.curveSeedSize)\E\n\tfor \{\n\t\t\Qs.Read(seedT)\E#for first := true; ; first = false {\n\t\tif !first {\n\t\t\ts.Read(seedT)\n\t\t}# or die'

mutant sign-with-an-empty-context $sign \
    TestSignV2SignsUnderTheCallersContext \
    's#\Q&mldsa.Options{Context: context})\E#&mldsa.Options{})# or die'

mutant verify-with-an-empty-context $sign \
    TestVerifyV2TakesEveryGoldenSignature \
    's#\Qoptions := &mldsa.Options{Context: context}\E#options := &mldsa.Options{}# or die'

# Both at once agree with each other, so only the vectors, signed by
# OpenSSL under the real context, can tell.
mutant sign-and-verify-with-an-empty-context $sign \
    TestVerifyV2TakesEveryGoldenSignature \
    's#\Q&mldsa.Options{Context: context})\E#&mldsa.Options{})# or die;
     s#\Qoptions := &mldsa.Options{Context: context}\E#options := &mldsa.Options{}# or die'

# The signature's tag trusted over the key's: a signature tagged 02 02
# is checked as ML-DSA-65 whatever tag the key carries.
mutant verify-trusts-the-signatures-tag $sign \
    TestVerifyV2RefusesEveryGoldenRefusal \
    's#\Qpublic, err := signPublicKeyV2(signPublic)\E#if len(signPublic) != SignPublicKeyLenV2 {\n\t\treturn false\n\t}\n\tpublic, err := mldsa.NewPublicKey(mldsa.MLDSA65(), signPublic[2:])# or die;
     s#\Qsignature[0] != signPublic[0] || signature[1] != signPublic[1] {\E#!hasTagV2(signature, SuiteSign) {# or die'

mutant verify-ignores-the-signatures-tag $sign \
    TestVerifyV2RefusesEveryGoldenRefusal \
    's# \|\|\n\t\t\Qsignature[0] != signPublic[0] || signature[1] != signPublic[1] {\E# {# or die'

mutant key-schedule-on-hkdf-sha384 $seal \
    TestOpenV2OpensEveryGoldenEnvelope \
    's#\Qhpke.HKDFSHA256()\E#hpke.HKDFSHA384()#g or die'

# FIPS 203's modulus check, where the standard library makes it and
# where this package asks for it.
mutant mlkem-without-the-modulus-check \
    GOROOT/src/crypto/internal/fips140/mlkem/field.go \
    TestNoGoldenRefusedPublicKeyIsUsable \
    's#\Qif a >= q {\E#if false {# or die'

mutant key-id-without-reading-the-box-key crypto/v2.go \
    TestNoGoldenRefusedPublicKeyIsUsable \
    's#\Q_, err = boxPublicKeyV2(public)\E#if len(public) != BoxPublicKeyLenV2 {\n\t\t\terr = errors.New("length")\n\t\t}# or die'

mutant seal-without-the-plaintext-ceiling $seal \
    TestV2HoldsThePlaintextCeiling \
    's#\Qif len(plaintext) > maxPlaintextV2 {\E#if false {# or die'

mutant open-without-the-plaintext-ceiling $seal \
    TestV2HoldsThePlaintextCeiling \
    's#\Qif len(sealed) > SealOverheadV2+maxPlaintextV2 {\E#if false {# or die'

echo "== others, each of which a vector or a test here must also catch"

mutant aad-without-the-callers-aad $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qreturn appendFramedV2(framed, aad)\E#return framed# or die'

mutant every-length-little-endian $seal \
    TestSealV2FramesWhatTheGoldenVectorsFrame \
    's#\Qbinary.BigEndian.AppendUint32(framed\E#binary.LittleEndian.AppendUint32(framed# or die'

mutant aead-chacha20-poly1305 $seal \
    TestOpenV2OpensEveryGoldenEnvelope \
    's#\Qhpke.AES256GCM()\E#hpke.ChaCha20Poly1305()#g or die'

mutant key-id-without-its-label crypto/v2.go \
    TestV2SeedsGiveTheGoldenPublicKeysAndKeyIDs \
    's#\Qhash.Write([]byte(keyIDLabelV2))\E## or die'

mutant any-context-taken crypto/v2.go \
    TestV2RefusesEveryGoldenRefusedContext \
    's#\Qfunc checkContextV2(context string) error {\E#func checkContextV2(context string) error {\n\treturn nil\n}\n\nfunc checkedContextV2(context string) error {# or die'

mutant another-tag-refused-as-tampering $seal \
    TestOpenV2RefusesEveryGoldenRefusal \
    's#\Qreturn nil, nil, ErrUnsupportedV2\E#return nil, nil, errOpenV2# or die'

mutant no-bytes-called-unsupported $seal \
    TestOpenV2CallsOnlyAnotherTagUnsupported \
    's#\Qif len(sealed) < 2 {\E#if false {# or die'

mutant sign-without-hedging $sign \
    TestSignV2IsHedged \
    's#\Qbody, err := key.private.Sign(rand.Reader, message,\E#_ = rand.Reader\n\tbody, err := key.private.SignDeterministic(message,# or die'

mutant keypair-in-upper-case-hex crypto/v2_keys.go \
    TestUnmarshalKeypairV2RefusesEveryGoldenRefusedDocument \
    's#if \(digit < #if false \&\& (digit < # or die'

mutant key-hands-out-its-own-slice crypto/v2_keys.go \
    TestAV2KeyHandsOutCopies \
    's#\Qreturn bytes.Clone(key.public)\E#return key.public#g or die'

mutant keypair-error-quotes-the-document crypto/v2_keys.go \
    TestUnmarshalKeypairV2NeverQuotesTheDocument \
    's#\Qreturn errors.New(`rastrillo/crypto: not a v2 keypair: want exactly ` +\E#return errors.New(string(document) + `: want exactly ` +# or die'

mutant v1-reader-takes-a-v2-document crypto/crypto.go \
    TestEachKeypairReaderNamesTheOtherVersionsDocument \
    's#\Qif string(in.Version) == "2" {\E#if false {# or die'

echo "== the order of refusal that the doc comments give"

mutant seal-checks-the-plaintext-before-the-aad $seal \
    TestV2RefusesInTheOrderItsDocsGive \
    's#(\tif err := checkSealInputsV2\(context, aad\); err != nil \{\n\t\treturn nil, err\n\t\}\n)(\tif len\(plaintext\) > maxPlaintextV2 \{\n\t\treturn nil, ErrTooLargeV2\n\t\}\n)#$2$1# or die'

mutant aad-checked-before-the-context $seal \
    TestV2RefusesInTheOrderItsDocsGive \
    's#(\tif err := checkContextV2\(context\); err != nil \{\n\t\treturn err\n\t\}\n)(\tif len\(aad\) > maxAADV2 \{\n\t\treturn errAADV2\n\t\}\n)#$2$1# or die'

mutant open-checks-the-context-before-the-key $seal \
    TestV2RefusesInTheOrderItsDocsGive \
    's#(\tif !key.whole\(\) \{\n\t\treturn nil, errNoBoxKeyV2\n\t\}\n)(\tif err := checkSealInputsV2\(context, aad\); err != nil \{\n\t\treturn nil, err\n\t\}\n)#$2$1# or die'

mutant open-reads-the-envelope-before-its-arguments $seal \
    TestV2RefusesInTheOrderItsDocsGive \
    's#(\tif err := checkSealInputsV2\(context, aad\); err != nil \{\n\t\treturn nil, err\n\t\}\n)(\tenc, ciphertext, err := splitSealedV2\(sealed\)\n\tif err != nil \{\n\t\treturn nil, err\n\t\}\n)#$2$1# or die'

mutant open-checks-the-length-before-the-tag $seal \
    TestV2RefusesInTheOrderItsDocsGive \
    's#(\tif !hasTagV2\(sealed, SuiteSeal\) \{\n\t\treturn nil, nil, ErrUnsupportedV2\n\t\}\n)(\tif len\(sealed\) < SealOverheadV2 \{\n\t\treturn nil, nil, errOpenV2\n\t\}\n)#$2$1# or die'

[ "$count" -gt 0 ] || fail "no mutant is named *$only*"
echo "mutants tried: $count, and the tests failed on each"
