/* The OpenSSL primitives the suite is composed from, and nothing else:
 * no function here knows about HPKE or about rastrillo's formats. */
#ifndef GEN_PRIM_H
#define GEN_PRIM_H

#include "util.h"

/* prim_init gives the program a library context of its own with the
 * default provider and no configuration file, so an openssl.cnf on the
 * machine cannot change which implementation answers. */
void prim_init(void);
const char *prim_version(void);

bytes digest(const char *name, bytes in);
bytes xof(const char *name, bytes in, size_t length);
bytes hkdf_extract(const char *md, bytes salt, bytes ikm);
bytes hkdf_expand(const char *md, bytes prk, bytes info, size_t length);

/* AEAD output is ciphertext then the 16-byte tag, as HPKE carries it. */
bytes aead_seal(const char *cipher, bytes key, bytes nonce, bytes aad,
                bytes plaintext);
int aead_open(const char *cipher, bytes key, bytes nonce, bytes aad,
              bytes sealed, bytes *plaintext);

/* ML-KEM-1024, FIPS 203. The seed is d then z. */
enum {
    MLKEM_SEED = 64,
    MLKEM_EK = 1568,
    MLKEM_DK = 3168,
    MLKEM_CT = 1568,
    MLKEM_SS = 32
};
void mlkem_keygen(bytes seed, bytes *ek, bytes *dk);
int mlkem_ek_valid(bytes ek);
void mlkem_encap(bytes ek, bytes m, bytes *ct, bytes *ss);
bytes mlkem_decap(bytes dk, bytes ct);

/* The NIST curves, with scalars and coordinates big-endian and points
 * in the uncompressed SEC 1 form, the only one any of this accepts. */
typedef struct {
    const char *name;
    int nid;
    size_t scalar, point;
} curve;
extern const curve P256, P384, P521;
bytes ec_order(const curve *c);
int ec_scalar_valid(const curve *c, bytes scalar);
bytes ec_public(const curve *c, bytes scalar);
int ec_point_valid(const curve *c, bytes point);
bytes ec_dh(const curve *c, bytes scalar, bytes point);
bytes ec_negate(const curve *c, bytes point);
bytes ec_hybrid_form(const curve *c, bytes point);
bytes ec_compressed(const curve *c, bytes point);

bytes x25519_public(bytes scalar);
bytes x25519_dh(bytes scalar, bytes point);

/* ML-DSA-65, FIPS 204, pure, with a context. Signing is deterministic:
 * the vectors must be reproducible, and the library under test signs
 * hedged. */
enum { MLDSA_SEED = 32, MLDSA_PK = 1952, MLDSA_SK = 4032, MLDSA_SIG = 3309 };
void mldsa_keygen(bytes seed, bytes *pk, bytes *sk);
bytes mldsa_sign(bytes sk, bytes context, bytes message);
int mldsa_verify(bytes pk, bytes context, bytes message, bytes signature);

#endif
