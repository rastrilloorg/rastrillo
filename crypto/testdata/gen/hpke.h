/* HPKE base mode (RFC 9180) and the KEMs this program needs: the
 * MLKEM1024-P384 hybrid that suite 0x01 uses, and the DHKEMs of the
 * RFC's companion vectors, which are here only to be checked against. */
#ifndef GEN_HPKE_H
#define GEN_HPKE_H

#include "prim.h"

typedef struct {
    uint16_t id;
    const char *md;
    size_t nh;
} hpke_kdf;

/* An export-only AEAD has no cipher and no key or nonce. */
typedef struct {
    uint16_t id;
    const char *cipher;
    size_t nk, nn;
} hpke_aead;

extern const hpke_kdf HKDF_SHA256, HKDF_SHA384, HKDF_SHA512;
extern const hpke_aead AES128GCM, AES256GCM, CHACHA20POLY1305, EXPORT_ONLY;
const hpke_kdf *kdf_by_id(long id);
const hpke_aead *aead_by_id(long id);

bytes labeled_extract(const hpke_kdf *kdf, bytes suite_id, bytes salt,
                      const char *label, bytes ikm);
bytes labeled_expand(const hpke_kdf *kdf, bytes suite_id, bytes prk,
                     const char *label, bytes info, size_t length);

typedef struct {
    const hpke_kdf *kdf;
    const hpke_aead *aead;
    bytes suite_id, key, base_nonce, exporter_secret;
} hpke_context;

hpke_context hpke_schedule(uint16_t kem_id, const hpke_kdf *kdf,
                           const hpke_aead *aead, bytes shared_secret,
                           bytes info);
bytes hpke_nonce(const hpke_context *ctx, uint64_t seq);
bytes hpke_seal(const hpke_context *ctx, uint64_t seq, bytes aad,
                bytes plaintext);
int hpke_open(const hpke_context *ctx, uint64_t seq, bytes aad, bytes sealed,
              bytes *plaintext);
bytes hpke_export(const hpke_context *ctx, bytes exporter_context,
                  size_t length);

/* DHKEM, RFC 9180 sections 4.1 and 7.1.3. A NULL curve is X25519. */
typedef struct {
    uint16_t id;
    const curve *curve;
    const hpke_kdf *kdf;
    size_t nsecret, nsk;
    uint8_t first_byte_mask;
} dhkem;

const dhkem *dhkem_by_id(long id);
bytes dhkem_derive(const dhkem *kem, bytes ikm);
bytes dhkem_public(const dhkem *kem, bytes sk);
bytes dhkem_encap(const dhkem *kem, bytes sk_e, bytes pk_r, bytes *enc);
bytes dhkem_decap(const dhkem *kem, bytes sk_r, bytes enc);

/* MLKEM1024-P384, HPKE KEM 0x0051, as Go's crypto/hpke builds it. */
enum {
    HYBRID_ID = 0x0051,
    HYBRID_SEED = 32,
    HYBRID_PK = 1665,   /* ML-KEM-1024 key, then the P-384 point */
    HYBRID_ENC = 1665,  /* ML-KEM-1024 ciphertext, then the P-384 point */
    HYBRID_IKME = 80,   /* ML-KEM's m, then the ephemeral P-384 scalar */
    P384_POINT = 97,
    P384_SCALAR = 48
};

typedef struct {
    bytes seed, mlkem_seed, scalar, mlkem_dk, pub;
    int rejected; /* P-384 candidates passed over before the scalar */
} hybrid_key;

typedef struct {
    bytes enc, shared_secret, mlkem_ss, p384_ss;
} hybrid_secret;

bytes hybrid_derive_seed(bytes ikm);
hybrid_key hybrid_from_seed(bytes seed);
hybrid_key hybrid_from_stream(bytes stream);
int hybrid_pub_valid(bytes pub);
hybrid_secret hybrid_encap(bytes pub, bytes ikme);
int hybrid_decap(const hybrid_key *key, bytes enc, hybrid_secret *out);

#endif
