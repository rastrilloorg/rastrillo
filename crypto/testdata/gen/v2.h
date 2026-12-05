/* rastrillo/crypto v2 itself: the tagged formats, the binding of every
 * public input, sealing, signing and the keypair document. This is the
 * spec's sections 1 to 3 written a second time, independently of the Go
 * and JS packages the vectors then hold to it. */
#ifndef GEN_V2_H
#define GEN_V2_H

#include "hpke.h"

/* Suite 01 seals: HPKE base mode, MLKEM1024-P384, HKDF-SHA256,
 * AES-256-GCM. Suite 02 signs: ML-DSA-65, pure. A tag is the version
 * byte and then the suite byte. */
enum {
    V2_VERSION = 0x02,
    V2_SUITE_SEAL = 0x01,
    V2_SUITE_SIGN = 0x02,
    V2_TAG = 2,
    V2_BOX_PUBLIC = V2_TAG + HYBRID_PK,
    V2_SIGN_PUBLIC = V2_TAG + MLDSA_PK,
    V2_SIGNATURE = V2_TAG + MLDSA_SIG,
    V2_SEAL_OVERHEAD = V2_TAG + HYBRID_ENC + 16
};

bytes v2_tagged(uint8_t suite, bytes body);
int v2_context_valid(bytes context);
int v2_box_public_valid(bytes pub);
int v2_sign_public_valid(bytes pub);
bytes v2_key_id(bytes pub);
bytes v2_info(bytes context, bytes recipient_pub);
bytes v2_aad(bytes enc, bytes caller_aad);

/* Everything a failing twin needs to find where it first differs. */
typedef struct {
    bytes enc, shared_secret, info, aead_aad, key, base_nonce, ciphertext,
        sealed;
} v2_envelope;

v2_envelope v2_seal(bytes recipient_pub, bytes context, bytes caller_aad,
                    bytes plaintext, bytes ikme);

/* V2_UNSUPPORTED is a header that is not exactly 02 01, which the spec
 * keeps apart from every other refusal (ErrUnsupportedV2). */
typedef enum { V2_OPENED, V2_UNSUPPORTED, V2_REFUSED } v2_result;

v2_result v2_open(const hybrid_key *key, bytes context, bytes caller_aad,
                  bytes sealed, bytes *plaintext);

bytes v2_sign(bytes sign_sk, bytes context, bytes message);
int v2_verify(bytes sign_pub, bytes context, bytes message, bytes signature);

/* v2_keypair_valid reads a keypair document by the loosest reading of
 * spec section 3, and gives its two seeds. What it refuses, every
 * reading of the spec refuses. It is not the Go package's parser, which
 * may refuse more. */
int v2_keypair_valid(const char *document, bytes *sign_seed, bytes *box_seed);

#endif
