/* RFC 9180's key schedule and single-key AEAD use, base mode only. */
#include "hpke.h"

const hpke_kdf HKDF_SHA256 = {0x0001, "SHA256", 32};
const hpke_kdf HKDF_SHA384 = {0x0002, "SHA384", 48};
const hpke_kdf HKDF_SHA512 = {0x0003, "SHA512", 64};

const hpke_aead AES128GCM = {0x0001, "AES-128-GCM", 16, 12};
const hpke_aead AES256GCM = {0x0002, "AES-256-GCM", 32, 12};
const hpke_aead CHACHA20POLY1305 = {0x0003, "ChaCha20-Poly1305", 32, 12};
const hpke_aead EXPORT_ONLY = {0xffff, NULL, 0, 0};

const hpke_kdf *kdf_by_id(long id) {
    const hpke_kdf *all[] = {&HKDF_SHA256, &HKDF_SHA384, &HKDF_SHA512};
    for (size_t i = 0; i < sizeof all / sizeof *all; i++)
        if (all[i]->id == id)
            return all[i];
    return NULL;
}

const hpke_aead *aead_by_id(long id) {
    const hpke_aead *all[] = {&AES128GCM, &AES256GCM, &CHACHA20POLY1305,
                              &EXPORT_ONLY};
    for (size_t i = 0; i < sizeof all / sizeof *all; i++)
        if (all[i]->id == id)
            return all[i];
    return NULL;
}

/* RFC 9180 section 4: every extract and expand is labelled with the
 * protocol version and the suite it belongs to. */
bytes labeled_extract(const hpke_kdf *kdf, bytes suite_id, bytes salt,
                      const char *label, bytes ikm) {
    bytes labeled =
        b_cat(4, b_str("HPKE-v1"), suite_id, b_str(label), ikm);
    return hkdf_extract(kdf->md, salt, labeled);
}

bytes labeled_expand(const hpke_kdf *kdf, bytes suite_id, bytes prk,
                     const char *label, bytes info, size_t length) {
    if (length > 0xffff)
        die("LabeledExpand: %zu bytes does not fit its length field", length);
    bytes labeled = b_cat(5, b_be16((uint16_t)length), b_str("HPKE-v1"),
                          suite_id, b_str(label), info);
    return hkdf_expand(kdf->md, prk, labeled, length);
}

/* KeySchedule, section 5.1, with mode_base (0x00) and so the default,
 * empty, psk and psk_id. */
hpke_context hpke_schedule(uint16_t kem_id, const hpke_kdf *kdf,
                           const hpke_aead *aead, bytes shared_secret,
                           bytes info) {
    bytes none = b_new(0), mode = b_new(1);
    hpke_context ctx = {kdf, aead, none, none, none, none};
    ctx.suite_id = b_cat(4, b_str("HPKE"), b_be16(kem_id), b_be16(kdf->id),
                         b_be16(aead->id));
    bytes psk_id_hash =
        labeled_extract(kdf, ctx.suite_id, none, "psk_id_hash", none);
    bytes info_hash =
        labeled_extract(kdf, ctx.suite_id, none, "info_hash", info);
    bytes schedule = b_cat(3, mode, psk_id_hash, info_hash);
    bytes secret =
        labeled_extract(kdf, ctx.suite_id, shared_secret, "secret", none);
    ctx.key =
        labeled_expand(kdf, ctx.suite_id, secret, "key", schedule, aead->nk);
    ctx.base_nonce = labeled_expand(kdf, ctx.suite_id, secret, "base_nonce",
                                    schedule, aead->nn);
    ctx.exporter_secret =
        labeled_expand(kdf, ctx.suite_id, secret, "exp", schedule, kdf->nh);
    return ctx;
}

/* ComputeNonce, section 5.2: the sequence number, big-endian, XORed
 * into the end of the base nonce. */
bytes hpke_nonce(const hpke_context *ctx, uint64_t seq) {
    bytes nonce = b_of(ctx->base_nonce.p, ctx->base_nonce.n);
    for (size_t i = 0; i < 8 && i < nonce.n; i++)
        nonce.p[nonce.n - 1 - i] ^= (uint8_t)(seq >> (8 * i));
    return nonce;
}

static void needs_cipher(const hpke_context *ctx) {
    if (ctx->aead->cipher == NULL)
        die("an export-only context cannot seal or open");
}

bytes hpke_seal(const hpke_context *ctx, uint64_t seq, bytes aad,
                bytes plaintext) {
    needs_cipher(ctx);
    return aead_seal(ctx->aead->cipher, ctx->key, hpke_nonce(ctx, seq), aad,
                     plaintext);
}

int hpke_open(const hpke_context *ctx, uint64_t seq, bytes aad, bytes sealed,
              bytes *plaintext) {
    needs_cipher(ctx);
    return aead_open(ctx->aead->cipher, ctx->key, hpke_nonce(ctx, seq), aad,
                     sealed, plaintext);
}

bytes hpke_export(const hpke_context *ctx, bytes exporter_context,
                  size_t length) {
    return labeled_expand(ctx->kdf, ctx->suite_id, ctx->exporter_secret,
                          "sec", exporter_context, length);
}
