/* Hashes, HKDF and the AEADs. The key types are in prim_keys.c. */
#include "prim.h"
#include "prim_lib.h"

#include <string.h>

#include <openssl/core_names.h>
#include <openssl/crypto.h>
#include <openssl/err.h>
#include <openssl/evp.h>
#include <openssl/opensslv.h>
#include <openssl/params.h>
#include <openssl/provider.h>

/* ML-KEM, ML-DSA and the "ikme" and "seed" parameters arrived in 3.5. */
#if OPENSSL_VERSION_NUMBER < 0x30500000L
#error "the generator needs OpenSSL 3.5 or later"
#endif

OSSL_LIB_CTX *lib;

void prim_init(void) {
    lib = OSSL_LIB_CTX_new();
    if (lib == NULL || OSSL_PROVIDER_load(lib, "default") == NULL)
        die("cannot load OpenSSL's default provider");
    if (OPENSSL_version_major() < 3 ||
        (OPENSSL_version_major() == 3 && OPENSSL_version_minor() < 5))
        die("linked against %s; OpenSSL 3.5 or later is needed",
            prim_version());
}

const char *prim_version(void) { return OpenSSL_version(OPENSSL_VERSION); }

static EVP_MD *md_of(const char *name) {
    EVP_MD *md = EVP_MD_fetch(lib, name, NULL);
    if (md == NULL)
        die("OpenSSL has no digest %s", name);
    return md;
}

bytes digest(const char *name, bytes in) {
    EVP_MD *md = md_of(name);
    EVP_MD_CTX *ctx = EVP_MD_CTX_new();
    bytes out = b_new((size_t)EVP_MD_get_size(md));
    unsigned int n = 0;
    if (ctx == NULL || EVP_DigestInit_ex2(ctx, md, NULL) != 1 ||
        EVP_DigestUpdate(ctx, in.p, in.n) != 1 ||
        EVP_DigestFinal_ex(ctx, out.p, &n) != 1 || n != out.n)
        die("%s failed", name);
    EVP_MD_CTX_free(ctx);
    EVP_MD_free(md);
    return out;
}

bytes xof(const char *name, bytes in, size_t length) {
    EVP_MD *md = md_of(name);
    EVP_MD_CTX *ctx = EVP_MD_CTX_new();
    bytes out = b_new(length);
    if (ctx == NULL || EVP_DigestInit_ex2(ctx, md, NULL) != 1 ||
        EVP_DigestUpdate(ctx, in.p, in.n) != 1 ||
        (length > 0 && EVP_DigestFinalXOF(ctx, out.p, length) != 1))
        die("%s failed", name);
    EVP_MD_CTX_free(ctx);
    EVP_MD_free(md);
    return out;
}

static bytes hmac(const char *md, bytes key, bytes data) {
    EVP_MAC *mac = EVP_MAC_fetch(lib, "HMAC", NULL);
    EVP_MAC_CTX *ctx = mac == NULL ? NULL : EVP_MAC_CTX_new(mac);
    OSSL_PARAM params[] = {
        OSSL_PARAM_construct_utf8_string(OSSL_MAC_PARAM_DIGEST, (char *)md, 0),
        OSSL_PARAM_construct_end()};
    uint8_t out[EVP_MAX_MD_SIZE];
    size_t n = 0;
    if (ctx == NULL || EVP_MAC_init(ctx, key.p, key.n, params) != 1 ||
        EVP_MAC_update(ctx, data.p, data.n) != 1 ||
        EVP_MAC_final(ctx, out, &n, sizeof out) != 1)
        die("HMAC-%s failed", md);
    EVP_MAC_CTX_free(ctx);
    EVP_MAC_free(mac);
    return b_of(out, n);
}

/* RFC 5869. An absent salt is HashLen zero bytes, written out here so
 * that HMAC is never asked to take an empty key. */
bytes hkdf_extract(const char *md, bytes salt, bytes ikm) {
    if (salt.n == 0) {
        EVP_MD *hash = md_of(md);
        salt = b_new((size_t)EVP_MD_get_size(hash));
        EVP_MD_free(hash);
    }
    return hmac(md, salt, ikm);
}

bytes hkdf_expand(const char *md, bytes prk, bytes info, size_t length) {
    bytes out = b_new(length), block = b_new(0);
    size_t at = 0;
    for (uint8_t counter = 1; at < length; counter++) {
        if (counter == 0)
            die("HKDF-Expand: %zu bytes is more than 255 blocks", length);
        block = hmac(md, prk, b_cat(3, block, info, b_of(&counter, 1)));
        size_t take = length - at < block.n ? length - at : block.n;
        memcpy(out.p + at, block.p, take);
        at += take;
    }
    return out;
}

enum { TAG = 16 };

static EVP_CIPHER_CTX *aead_start(const char *name, bytes key, bytes nonce,
                                  bytes aad, int sealing) {
    EVP_CIPHER *cipher = EVP_CIPHER_fetch(lib, name, NULL);
    EVP_CIPHER_CTX *ctx = EVP_CIPHER_CTX_new();
    int n = 0;
    if (cipher == NULL || ctx == NULL)
        die("OpenSSL has no cipher %s", name);
    if ((size_t)EVP_CIPHER_get_key_length(cipher) != key.n)
        die("%s: a key of %zu bytes", name, key.n);
    if (EVP_CipherInit_ex2(ctx, cipher, NULL, NULL, sealing, NULL) != 1 ||
        EVP_CIPHER_CTX_ctrl(ctx, EVP_CTRL_AEAD_SET_IVLEN, (int)nonce.n,
                            NULL) != 1 ||
        EVP_CipherInit_ex2(ctx, NULL, key.p, nonce.p, sealing, NULL) != 1)
        die("%s: cannot start", name);
    if (aad.n > 0 && EVP_CipherUpdate(ctx, NULL, &n, aad.p, (int)aad.n) != 1)
        die("%s: cannot take the AAD", name);
    EVP_CIPHER_free(cipher);
    return ctx;
}

bytes aead_seal(const char *cipher, bytes key, bytes nonce, bytes aad,
                bytes plaintext) {
    EVP_CIPHER_CTX *ctx = aead_start(cipher, key, nonce, aad, 1);
    bytes out = b_new(plaintext.n + TAG);
    int n = 0, last = 0;
    if (plaintext.n > 0 && EVP_CipherUpdate(ctx, out.p, &n, plaintext.p,
                                            (int)plaintext.n) != 1)
        die("%s: cannot encrypt", cipher);
    if (EVP_CipherFinal_ex(ctx, out.p + n, &last) != 1 ||
        (size_t)(n + last) != plaintext.n ||
        EVP_CIPHER_CTX_ctrl(ctx, EVP_CTRL_AEAD_GET_TAG, TAG,
                            out.p + plaintext.n) != 1)
        die("%s: cannot finish", cipher);
    EVP_CIPHER_CTX_free(ctx);
    return out;
}

int aead_open(const char *cipher, bytes key, bytes nonce, bytes aad,
              bytes sealed, bytes *plaintext) {
    if (sealed.n < TAG)
        return 0;
    EVP_CIPHER_CTX *ctx = aead_start(cipher, key, nonce, aad, 0);
    bytes out = b_new(sealed.n - TAG);
    int n = 0, last = 0;
    if (out.n > 0 &&
        EVP_CipherUpdate(ctx, out.p, &n, sealed.p, (int)out.n) != 1)
        die("%s: cannot decrypt", cipher);
    if (EVP_CIPHER_CTX_ctrl(ctx, EVP_CTRL_AEAD_SET_TAG, TAG,
                            sealed.p + out.n) != 1)
        die("%s: cannot set the tag", cipher);
    int ok = EVP_CipherFinal_ex(ctx, out.p + n, &last) == 1;
    EVP_CIPHER_CTX_free(ctx);
    ERR_clear_error();
    if (ok && plaintext != NULL)
        *plaintext = out;
    return ok;
}
