/* ML-KEM-1024, the NIST curves, X25519 and ML-DSA-65 over OpenSSL. */
#include "prim.h"
#include "prim_lib.h"

#include <openssl/bn.h>
#include <openssl/core_names.h>
#include <openssl/ec.h>
#include <openssl/err.h>
#include <openssl/evp.h>
#include <openssl/obj_mac.h>
#include <openssl/params.h>

const curve P256 = {"P-256", NID_X9_62_prime256v1, 32, 65};
const curve P384 = {"P-384", NID_secp384r1, 48, 97};
const curve P521 = {"P-521", NID_secp521r1, 66, 133};

/* import returns NULL when OpenSSL refuses the encoding, which for a
 * public key is an answer the caller wants rather than a failure. */
static EVP_PKEY *import(const char *alg, int selection, const char *param,
                        bytes value) {
    EVP_PKEY_CTX *ctx = EVP_PKEY_CTX_new_from_name(lib, alg, NULL);
    EVP_PKEY *key = NULL;
    OSSL_PARAM params[] = {
        OSSL_PARAM_construct_octet_string(param, value.p, value.n),
        OSSL_PARAM_construct_end()};
    if (ctx == NULL || EVP_PKEY_fromdata_init(ctx) != 1)
        die("OpenSSL has no %s keys", alg);
    if (EVP_PKEY_fromdata(ctx, &key, selection, params) != 1) {
        ERR_clear_error();
        key = NULL;
    }
    EVP_PKEY_CTX_free(ctx);
    return key;
}

static EVP_PKEY *must_import(const char *alg, int selection,
                             const char *param, bytes value) {
    EVP_PKEY *key = import(alg, selection, param, value);
    if (key == NULL)
        die("%s: OpenSSL refuses this \"%s\" (%zu bytes)", alg, param,
            value.n);
    return key;
}

static bytes exported(EVP_PKEY *key, const char *param, size_t length) {
    bytes out = b_new(length);
    size_t n = 0;
    if (EVP_PKEY_get_octet_string_param(key, param, out.p, out.n, &n) != 1 ||
        n != length)
        die("cannot read \"%s\" as %zu bytes", param, length);
    return out;
}

static EVP_PKEY_CTX *ctx_for(EVP_PKEY *key) {
    EVP_PKEY_CTX *ctx = EVP_PKEY_CTX_new_from_pkey(lib, key, NULL);
    if (ctx == NULL)
        die("cannot make a key context");
    return ctx;
}

static void sized(const char *what, bytes b, size_t want) {
    if (b.n != want)
        die("%s is %zu bytes, not %zu", what, b.n, want);
}

void mlkem_keygen(bytes seed, bytes *ek, bytes *dk) {
    sized("ML-KEM-1024 seed", seed, MLKEM_SEED);
    EVP_PKEY *key = must_import("ML-KEM-1024", EVP_PKEY_KEYPAIR,
                                OSSL_PKEY_PARAM_ML_KEM_SEED, seed);
    *ek = exported(key, OSSL_PKEY_PARAM_PUB_KEY, MLKEM_EK);
    *dk = exported(key, OSSL_PKEY_PARAM_PRIV_KEY, MLKEM_DK);
    EVP_PKEY_free(key);
}

/* OpenSSL runs FIPS 203's modulus check when it takes the key, so a
 * refused import is the check failing. */
int mlkem_ek_valid(bytes ek) {
    if (ek.n != MLKEM_EK)
        return 0;
    EVP_PKEY *key = import("ML-KEM-1024", EVP_PKEY_PUBLIC_KEY,
                           OSSL_PKEY_PARAM_PUB_KEY, ek);
    EVP_PKEY_free(key);
    return key != NULL;
}

void mlkem_encap(bytes ek, bytes m, bytes *ct, bytes *ss) {
    sized("ML-KEM-1024 encapsulation randomness", m, 32);
    EVP_PKEY *key = must_import("ML-KEM-1024", EVP_PKEY_PUBLIC_KEY,
                                OSSL_PKEY_PARAM_PUB_KEY, ek);
    EVP_PKEY_CTX *ctx = ctx_for(key);
    OSSL_PARAM params[] = {
        OSSL_PARAM_construct_octet_string(OSSL_KEM_PARAM_IKME, m.p, m.n),
        OSSL_PARAM_construct_end()};
    size_t ctlen = MLKEM_CT, sslen = MLKEM_SS;
    *ct = b_new(ctlen);
    *ss = b_new(sslen);
    if (EVP_PKEY_encapsulate_init(ctx, params) != 1 ||
        EVP_PKEY_encapsulate(ctx, ct->p, &ctlen, ss->p, &sslen) != 1 ||
        ctlen != MLKEM_CT || sslen != MLKEM_SS)
        die("ML-KEM-1024 encapsulation failed");
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(key);
}

bytes mlkem_decap(bytes dk, bytes ct) {
    sized("ML-KEM-1024 decapsulation key", dk, MLKEM_DK);
    sized("ML-KEM-1024 ciphertext", ct, MLKEM_CT);
    EVP_PKEY *key = must_import("ML-KEM-1024", EVP_PKEY_KEYPAIR,
                                OSSL_PKEY_PARAM_PRIV_KEY, dk);
    EVP_PKEY_CTX *ctx = ctx_for(key);
    bytes ss = b_new(MLKEM_SS);
    size_t sslen = ss.n;
    if (EVP_PKEY_decapsulate_init(ctx, NULL) != 1 ||
        EVP_PKEY_decapsulate(ctx, ss.p, &sslen, ct.p, ct.n) != 1 ||
        sslen != MLKEM_SS)
        die("ML-KEM-1024 decapsulation failed");
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(key);
    return ss;
}

/* Everything a curve operation needs, made once per call. */
typedef struct {
    EC_GROUP *group;
    BN_CTX *bn;
} ec;

static ec ec_of(const curve *c) {
    ec e = {EC_GROUP_new_by_curve_name_ex(lib, NULL, c->nid),
            BN_CTX_new_ex(lib)};
    if (e.group == NULL || e.bn == NULL)
        die("OpenSSL has no curve %s", c->name);
    return e;
}

bytes ec_order(const curve *c) {
    ec e = ec_of(c);
    bytes out = b_new(c->scalar);
    if (BN_bn2binpad(EC_GROUP_get0_order(e.group), out.p, (int)out.n) < 0)
        die("%s: cannot write the order", c->name);
    return out;
}

/* A private scalar is in [1, n-1]: RFC 9180's DeriveKeyPair and the
 * hybrid KEM's seed expansion both reject on exactly this test. */
int ec_scalar_valid(const curve *c, bytes scalar) {
    if (scalar.n != c->scalar)
        return 0;
    ec e = ec_of(c);
    BIGNUM *k = BN_bin2bn(scalar.p, (int)scalar.n, NULL);
    if (k == NULL)
        die("out of memory");
    return !BN_is_zero(k) && BN_cmp(k, EC_GROUP_get0_order(e.group)) < 0;
}

static bytes encoded(const curve *c, ec e, const EC_POINT *point,
                     point_conversion_form_t form, size_t length) {
    bytes out = b_new(length);
    if (EC_POINT_point2oct(e.group, point, form, out.p, out.n, e.bn) !=
        length)
        die("%s: cannot encode a point", c->name);
    return out;
}

/* decoded takes only what Go's crypto/ecdh takes: the uncompressed form
 * of a point on the curve that is not the identity. OpenSSL alone would
 * also read the compressed and hybrid forms, hence the first test. */
static EC_POINT *decoded(const curve *c, ec e, bytes point) {
    if (point.n != c->point || point.p[0] != POINT_CONVERSION_UNCOMPRESSED)
        return NULL;
    EC_POINT *p = EC_POINT_new(e.group);
    if (p == NULL)
        die("out of memory");
    if (EC_POINT_oct2point(e.group, p, point.p, point.n, e.bn) != 1 ||
        EC_POINT_is_at_infinity(e.group, p) ||
        EC_POINT_is_on_curve(e.group, p, e.bn) != 1) {
        ERR_clear_error();
        return NULL;
    }
    return p;
}

static EC_POINT *must_decode(const curve *c, ec e, bytes point) {
    EC_POINT *p = decoded(c, e, point);
    if (p == NULL)
        die("%s: not a valid uncompressed point", c->name);
    return p;
}

int ec_point_valid(const curve *c, bytes point) {
    return decoded(c, ec_of(c), point) != NULL;
}

static BIGNUM *scalar_of(const curve *c, bytes scalar) {
    if (!ec_scalar_valid(c, scalar))
        die("%s: a scalar outside [1, n-1]", c->name);
    return BN_bin2bn(scalar.p, (int)scalar.n, NULL);
}

bytes ec_public(const curve *c, bytes scalar) {
    ec e = ec_of(c);
    EC_POINT *p = EC_POINT_new(e.group);
    if (p == NULL ||
        EC_POINT_mul(e.group, p, scalar_of(c, scalar), NULL, NULL, e.bn) != 1)
        die("%s: cannot multiply the base point", c->name);
    return encoded(c, e, p, POINT_CONVERSION_UNCOMPRESSED, c->point);
}

/* ECDH as SEC 1 has it for a cofactor-1 curve: the X coordinate alone. */
bytes ec_dh(const curve *c, bytes scalar, bytes point) {
    ec e = ec_of(c);
    EC_POINT *peer = must_decode(c, e, point), *r = EC_POINT_new(e.group);
    BIGNUM *x = BN_new();
    bytes out = b_new(c->scalar);
    if (r == NULL || x == NULL ||
        EC_POINT_mul(e.group, r, NULL, peer, scalar_of(c, scalar), e.bn) !=
            1 ||
        EC_POINT_is_at_infinity(e.group, r) ||
        EC_POINT_get_affine_coordinates(e.group, r, x, NULL, e.bn) != 1 ||
        BN_bn2binpad(x, out.p, (int)out.n) < 0)
        die("%s: ECDH failed", c->name);
    return out;
}

bytes ec_negate(const curve *c, bytes point) {
    ec e = ec_of(c);
    EC_POINT *p = must_decode(c, e, point);
    if (EC_POINT_invert(e.group, p, e.bn) != 1)
        die("%s: cannot negate a point", c->name);
    return encoded(c, e, p, POINT_CONVERSION_UNCOMPRESSED, c->point);
}

bytes ec_hybrid_form(const curve *c, bytes point) {
    ec e = ec_of(c);
    return encoded(c, e, must_decode(c, e, point), POINT_CONVERSION_HYBRID,
                   c->point);
}

bytes ec_compressed(const curve *c, bytes point) {
    ec e = ec_of(c);
    return encoded(c, e, must_decode(c, e, point),
                   POINT_CONVERSION_COMPRESSED, c->scalar + 1);
}

static EVP_PKEY *x25519_private(bytes scalar) {
    sized("X25519 scalar", scalar, 32);
    EVP_PKEY *key = EVP_PKEY_new_raw_private_key_ex(lib, "X25519", NULL,
                                                    scalar.p, scalar.n);
    if (key == NULL)
        die("X25519: cannot load a private key");
    return key;
}

bytes x25519_public(bytes scalar) {
    EVP_PKEY *key = x25519_private(scalar);
    bytes out = b_new(32);
    size_t n = out.n;
    if (EVP_PKEY_get_raw_public_key(key, out.p, &n) != 1 || n != 32)
        die("X25519: cannot read a public key");
    EVP_PKEY_free(key);
    return out;
}

bytes x25519_dh(bytes scalar, bytes point) {
    sized("X25519 point", point, 32);
    EVP_PKEY *key = x25519_private(scalar);
    EVP_PKEY *peer = EVP_PKEY_new_raw_public_key_ex(lib, "X25519", NULL,
                                                   point.p, point.n);
    EVP_PKEY_CTX *ctx = ctx_for(key);
    bytes out = b_new(32);
    size_t n = out.n;
    if (peer == NULL || EVP_PKEY_derive_init(ctx) != 1 ||
        EVP_PKEY_derive_set_peer(ctx, peer) != 1 ||
        EVP_PKEY_derive(ctx, out.p, &n) != 1 || n != 32)
        die("X25519 failed");
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(peer);
    EVP_PKEY_free(key);
    return out;
}

void mldsa_keygen(bytes seed, bytes *pk, bytes *sk) {
    sized("ML-DSA-65 seed", seed, MLDSA_SEED);
    EVP_PKEY *key = must_import("ML-DSA-65", EVP_PKEY_KEYPAIR,
                                OSSL_PKEY_PARAM_ML_DSA_SEED, seed);
    *pk = exported(key, OSSL_PKEY_PARAM_PUB_KEY, MLDSA_PK);
    *sk = exported(key, OSSL_PKEY_PARAM_PRIV_KEY, MLDSA_SK);
    EVP_PKEY_free(key);
}

/* Both directions take the context the same way; "message-encoding" 1
 * is FIPS 204's pure ML-DSA, said aloud rather than left to a default. */
static EVP_PKEY_CTX *mldsa_ctx(EVP_PKEY *key, bytes context, int signing) {
    EVP_PKEY_CTX *ctx = ctx_for(key);
    EVP_SIGNATURE *alg = EVP_SIGNATURE_fetch(lib, "ML-DSA-65", NULL);
    int yes = 1;
    OSSL_PARAM params[] = {
        OSSL_PARAM_construct_octet_string(OSSL_SIGNATURE_PARAM_CONTEXT_STRING,
                                          context.p, context.n),
        OSSL_PARAM_construct_int(OSSL_SIGNATURE_PARAM_MESSAGE_ENCODING, &yes),
        OSSL_PARAM_construct_int(OSSL_SIGNATURE_PARAM_DETERMINISTIC, &yes),
        OSSL_PARAM_construct_end()};
    if (!signing)
        params[2] = OSSL_PARAM_construct_end();
    int ok = alg != NULL &&
             (signing ? EVP_PKEY_sign_message_init(ctx, alg, params)
                      : EVP_PKEY_verify_message_init(ctx, alg, params)) == 1;
    if (!ok)
        die("ML-DSA-65: cannot start with a %zu-byte context", context.n);
    EVP_SIGNATURE_free(alg);
    return ctx;
}

bytes mldsa_sign(bytes sk, bytes context, bytes message) {
    sized("ML-DSA-65 private key", sk, MLDSA_SK);
    EVP_PKEY *key = must_import("ML-DSA-65", EVP_PKEY_KEYPAIR,
                                OSSL_PKEY_PARAM_PRIV_KEY, sk);
    EVP_PKEY_CTX *ctx = mldsa_ctx(key, context, 1);
    bytes sig = b_new(MLDSA_SIG);
    size_t n = sig.n;
    if (EVP_PKEY_sign(ctx, sig.p, &n, message.p, message.n) != 1 ||
        n != MLDSA_SIG)
        die("ML-DSA-65 signing failed");
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(key);
    return sig;
}

/* Anything but a clean 1 is "not valid", whether OpenSSL answers a
 * malformed signature with 0 or with an error. */
int mldsa_verify(bytes pk, bytes context, bytes message, bytes signature) {
    if (pk.n != MLDSA_PK || context.n > 255)
        return 0;
    EVP_PKEY *key = must_import("ML-DSA-65", EVP_PKEY_PUBLIC_KEY,
                                OSSL_PKEY_PARAM_PUB_KEY, pk);
    EVP_PKEY_CTX *ctx = mldsa_ctx(key, context, 0);
    int ok = EVP_PKEY_verify(ctx, signature.p, signature.n, message.p,
                             message.n) == 1;
    ERR_clear_error();
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(key);
    return ok;
}
