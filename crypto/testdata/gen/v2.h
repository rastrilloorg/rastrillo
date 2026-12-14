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

/* The limits of spec 1.4: a caller's AAD, and the plaintext an envelope
 * may hold. */
enum { V2_MAX_AAD = 65536, V2_MAX_PLAINTEXT = 16 * 1024 * 1024 };

bytes v2_tagged(uint8_t suite, bytes body);
int v2_context_valid(bytes context);
int v2_box_public_valid(bytes pub);
int v2_sign_public_valid(bytes pub);
bytes v2_key_id(bytes pub);
bytes v2_info(bytes context, bytes recipient_pub);
bytes v2_aad(bytes enc, bytes caller_aad);

/* What sealing and opening answer. Everything but V2_OK is a refusal,
 * and each has the name golden-v2.json gives it (v2_error_name).
 * V2_UNSUPPORTED is two tag bytes that are not 02 01, which the spec
 * keeps apart from every other refusal (ErrUnsupportedV2); V2_REFUSED
 * is the one refusal that does not say what was wrong. */
typedef enum {
    V2_OK,
    V2_BAD_CONTEXT,
    V2_BAD_AAD,
    V2_UNSUPPORTED,
    V2_TOO_LARGE,
    V2_BAD_RECIPIENT,
    V2_REFUSED
} v2_result;

const char *v2_error_name(v2_result result);

/* Everything a failing twin needs to find where it first differs. */
typedef struct {
    bytes enc, shared_secret, info, aead_aad, key, base_nonce, ciphertext,
        sealed;
} v2_envelope;

/* v2_seal_refusal is the first reason sealing refuses these inputs, in
 * the order the Go package settled: the context's form, the AAD's
 * length, the plaintext's length, and last the recipient's key. */
v2_result v2_seal_refusal(bytes recipient_pub, bytes context,
                          size_t aad_length, size_t plaintext_length);

v2_envelope v2_seal(bytes recipient_pub, bytes context, bytes caller_aad,
                    bytes plaintext, bytes ikme);

/* v2_seal_over_ceiling seals a plaintext that v2_seal refuses for its
 * length and for nothing else: the one envelope a twin's ceiling on
 * opening has to refuse although nothing in it is wrong. */
v2_envelope v2_seal_over_ceiling(bytes recipient_pub, bytes context,
                                 bytes caller_aad, bytes plaintext,
                                 bytes ikme);

v2_result v2_open(const hybrid_key *key, bytes context, bytes caller_aad,
                  bytes sealed, bytes *plaintext);

/* v2_open_over_ceiling is v2_open with no ceiling. It is here to show
 * that an envelope v2_open calls too large would otherwise open. */
v2_result v2_open_over_ceiling(const hybrid_key *key, bytes context,
                               bytes caller_aad, bytes sealed,
                               bytes *plaintext);

bytes v2_sign(bytes sign_sk, bytes context, bytes message);
int v2_verify(bytes sign_pub, bytes context, bytes message, bytes signature);

/* v2_keypair_valid reads a keypair document as the Go package settled
 * it (spec, "S3 as built"): the 164 bytes that marshalling writes, and
 * nothing else. It reads no JSON, and gives the document's two seeds. */
int v2_keypair_valid(bytes document, bytes *sign_seed, bytes *box_seed);

/* v2_keypair_loose reads one by the loosest reading of spec section 3,
 * as a reader of JSON might. It tells the documents that every reading
 * refuses from the ones that are another spelling of a valid document,
 * which only v2_keypair_valid's rule refuses. */
int v2_keypair_loose(bytes document, bytes *sign_seed, bytes *box_seed);

#endif
