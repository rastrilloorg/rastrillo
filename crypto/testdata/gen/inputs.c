#include "inputs.h"

#include <string.h>

#include "prim.h"

#define GO_TESTDATA                                                         \
    "https://raw.githubusercontent.com/golang/go/"                          \
    "7b2881024c95a11ddb86663a616340aa3a88b67f/src/crypto/hpke/testdata/"
#define GO_REVISION                                                         \
    "go1.27.4 (7b28810); go1.26.11 and go1.27.3 carry the same bytes"
#define ACVP                                                                \
    "https://raw.githubusercontent.com/usnistgov/ACVP-Server/"              \
    "c719d09ba78c58c8a2083f0967c23fafb2e088bc/gen-val/json-files/"
#define ACVP_REVISION "usnistgov/ACVP-Server v1.1.0.44 (c719d09)"
#define WYCHEPROOF                                                          \
    "https://raw.githubusercontent.com/C2SP/wycheproof/"                    \
    "ee7b4f7e611928cbe163dc6f5e54527bfd166f34/testvectors_v1/"
#define WYCHEPROOF_REVISION                                                 \
    "C2SP/wycheproof ee7b4f7, the revision Go 1.27.4's own tests pin"

const input inputs[] = {
    {"go-hpke-pq.json",
     "Go's crypto/hpke/testdata/hpke-pq.json: draft-ietf-hpke-pq's vectors "
     "as hpkewg/hpke-pq had them at 143cd50, after revision 03 of the draft "
     "and before 04",
     GO_REVISION, GO_TESTDATA "hpke-pq.json",
     "963d5c3130d42d150ab0c70379c37b025effe0fa16efc9a15a9b5600a4981c95",
     "the MLKEM1024-P384, HKDF-SHA384, AES-256-GCM vector: skRm from ikmR, "
     "pkRm from skRm, enc and shared_secret from the 80-byte ikmE, the key "
     "schedule, its ten encryptions and its five exports"},
    {"go-rfc9180.json",
     "Go's crypto/hpke/testdata/rfc9180.json: the base-mode vectors of RFC "
     "9180's companion dataset for X25519, P-256 and P-521, where Go keeps "
     "a digest of 1,000 encryptions and one of 1,000 exports in place of "
     "the dataset's lists",
     GO_REVISION, GO_TESTDATA "rfc9180.json",
     "908a08888ba7406f18a00dcfe13f4e068a892c3ed2ec1312cbf43945596741e7",
     "all 24 vectors: skRm and pkRm from ikmR, enc from ikmE, and both "
     "digests"},
    {"rfc9180-test-vectors.json",
     "RFC 9180's companion dataset itself, test-vectors.json of "
     "cfrg/draft-irtf-cfrg-hpke: 128 vectors with their intermediates",
     "cfrg/draft-irtf-cfrg-hpke b1f7cb0; the file last changed at 5f503c5, "
     "2021-05-24",
     "https://raw.githubusercontent.com/cfrg/draft-irtf-cfrg-hpke/"
     "b1f7cb0cdeab6906c61b3d6574e8bdfdbe1cd3fb/test-vectors.json",
     "61fc662f01996cd06d713dacf5e133167bd309a1f329442d53f1e21a47b3ede6",
     "the one vector with suite 0x01's key schedule and AEAD, base-mode "
     "DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM, whole: both "
     "key pairs, enc, shared_secret, key, base_nonce, exporter_secret, "
     "its 257 encryptions and its 3 exports"},
    {"hpke-pq-05.json", "draft-ietf-hpke-pq-05, test-vectors.json",
     "hpkewg/hpke-pq tag draft-ietf-hpke-pq-05 (6433c8f)",
     "https://raw.githubusercontent.com/hpkewg/hpke-pq/"
     "6433c8fce0b8b749dfc86c1095081a88698ccfab/test-vectors.json",
     "35c59f4a0132e5631e50ac039d8ca3a72e99f5e92dfd94d45338d6ae243f613c",
     "its MLKEM1024-P384, HKDF-SHA384, AES-256-GCM vector (appendix A.6), "
     "value for value as from Go's copy"},
    {"concrete-hybrid-kems-04.json",
     "draft-irtf-cfrg-concrete-hybrid-kems-04, test-vectors.json",
     "cfrg/draft-irtf-cfrg-concrete-hybrid-kems tag "
     "draft-irtf-cfrg-concrete-hybrid-kems-04 (e76e193)",
     "https://raw.githubusercontent.com/cfrg/"
     "draft-irtf-cfrg-concrete-hybrid-kems/"
     "e76e1939fb5bec71d3d6c206de20ca2c008f1f80/test-vectors.json",
     "08b47d9fe5c827f7ceb20dd10a59bc853a949d6eaf0ad835405e86d833f92bad",
     "the ten MLKEM1024-P384 vectors (appendix B.3): both halves of the "
     "expanded seed, the encapsulation key, the ciphertext and the shared "
     "secret"},
    {"acvp-ml-kem-keygen.json",
     "NIST ACVP, ML-KEM-keyGen-FIPS203, internalProjection.json",
     ACVP_REVISION, ACVP "ML-KEM-keyGen-FIPS203/internalProjection.json",
     "1708c2d54d17a53577cd56694c002ef7a6687baaf05d567a077fee770a56d713",
     "the 25 ML-KEM-1024 key generations: ek and dk from d and z"},
    {"acvp-ml-kem-encapdecap.json",
     "NIST ACVP, ML-KEM-encapDecap-FIPS203, internalProjection.json",
     ACVP_REVISION, ACVP "ML-KEM-encapDecap-FIPS203/internalProjection.json",
     "42d4cf0816c9998fd43259ffd28773944be096a94dff2140346fa3f6de75f055",
     "the ML-KEM-1024 groups but one: 25 encapsulations (c and k from ek "
     "and m), 10 decapsulations, five of them of a modified ciphertext, "
     "and the 10 encapsulation-key checks. The decapsulation-key checks "
     "are left out: suite 0x01 only ever expands a seed"},
    {"acvp-ml-dsa-keygen.json",
     "NIST ACVP, ML-DSA-keyGen-FIPS204, internalProjection.json",
     ACVP_REVISION, ACVP "ML-DSA-keyGen-FIPS204/internalProjection.json",
     "d4f2771fcb883f8cb77503b6e10416b0e2d4f7c20f5cd4998fa387a3b8ac9c8c",
     "the 25 ML-DSA-65 key generations: pk and sk from the seed"},
    {"acvp-ml-dsa-siggen.json",
     "NIST ACVP, ML-DSA-sigGen-FIPS204, internalProjection.json",
     ACVP_REVISION, ACVP "ML-DSA-sigGen-FIPS204/internalProjection.json",
     "ba88872cab864233a00a440bd8702fc6592ab28c46f556d608c82e36a6b0d3b6",
     "the 15 ML-DSA-65 signatures of the deterministic, external, pure "
     "group, each made with a context"},
    {"wycheproof-mlkem-1024.json", "Wycheproof, mlkem_1024_test.json",
     WYCHEPROOF_REVISION, WYCHEPROOF "mlkem_1024_test.json",
     "394c997a67ab86a5e7eae9d96007931cc594126b27b3a4f47b8ab7c4f0826bf9",
     NULL},
    {"wycheproof-mlkem-1024-semi-expanded-decaps.json",
     "Wycheproof, mlkem_1024_semi_expanded_decaps_test.json",
     WYCHEPROOF_REVISION,
     WYCHEPROOF "mlkem_1024_semi_expanded_decaps_test.json",
     "a4a7c88152df3d8d4b3f33aad584167dfaff67195cfde08aac4b981030b4d05c",
     NULL},
    {"wycheproof-mldsa-65-verify.json",
     "Wycheproof, mldsa_65_verify_test.json", WYCHEPROOF_REVISION,
     WYCHEPROOF "mldsa_65_verify_test.json",
     "5b3ac930c9a38cbfc672cb85eed5ff0db8fcc2c0ac0541821b7d3247bb3956c0",
     NULL},
};

const size_t inputs_count = sizeof inputs / sizeof *inputs;

static bytes contents[sizeof inputs / sizeof *inputs];

void inputs_verify(const char *dir) {
    for (size_t i = 0; i < inputs_count; i++) {
        const input *in = &inputs[i];
        bytes data = read_file(xprintf("%s/%s", dir, in->name));
        const char *sum = hex_of(digest("SHA256", data));
        if (strcmp(sum, in->sha256) != 0)
            die("input %s: its SHA-256 is\n  %s, and the pinned one is\n"
                "  %s.\n  Nothing is checked or written against a changed "
                "input.",
                in->name, sum, in->sha256);
        contents[i] = data;
    }
}

jval *input_json(const char *name) {
    for (size_t i = 0; i < inputs_count; i++)
        if (strcmp(inputs[i].name, name) == 0) {
            if (contents[i].p == NULL)
                die("input %s was read before it was verified", name);
            return json_parse(contents[i], name);
        }
    die("no pinned input is called %s", name);
}
