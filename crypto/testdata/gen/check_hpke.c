/* The HPKE vectors: MLKEM1024-P384 from Go's copy of draft-ietf-hpke-pq
 * and from the draft itself, the KEM alone from concrete-hybrid-kems,
 * and RFC 9180's companion dataset, both as Go keeps it and, for the
 * one suite whose key schedule and AEAD are ours, as the RFC has it. */
#include "check.h"

#include <string.h>

#include "hpke.h"
#include "inputs.h"

static const jval *list_of(const char *file, size_t count) {
    const jval *all = input_json(file);
    if (all->type != J_ARRAY || all->count != count)
        die("%s: not the list of %zu vectors it is pinned as", file, count);
    return all;
}

static void base_mode(const jval *v, const char *file) {
    if (j_int(v, "mode", file) != 0)
        die("%s: a vector that is not base mode", file);
}

/* A vector's encryptions, which are under consecutive sequence numbers
 * from 0, and its exports. The counts are the pinned file's, so that a
 * shorter list cannot pass as a complete one. */
static void check_uses(const char *file, const jval *v,
                       const hpke_context *ctx, size_t sealed,
                       size_t exported) {
    const jval *encryptions = j_array(v, "encryptions", file);
    const jval *exports = j_array(v, "exports", file);
    if (encryptions->count != sealed || exports->count != exported)
        die("%s: not %zu encryptions and %zu exports", file, sealed,
            exported);
    for (size_t i = 0; i < encryptions->count; i++) {
        const jval *e = encryptions->items[i];
        bytes aad = j_hex(e, "aad", file), pt = j_hex(e, "pt", file), back;
        bytes ct = hpke_seal(ctx, i, aad, pt);
        expect(file, xprintf("encryption %zu nonce", i), hpke_nonce(ctx, i),
               j_hex(e, "nonce", file));
        expect(file, xprintf("encryption %zu ct", i), ct,
               j_hex(e, "ct", file));
        if (!hpke_open(ctx, i, aad, ct, &back) || !b_eq(back, pt))
            die("%s: encryption %zu does not open again", file, i);
    }
    for (size_t i = 0; i < exports->count; i++) {
        const jval *e = exports->items[i];
        long length = j_int(e, "L", file);
        bytes value =
            hpke_export(ctx, j_hex(e, "exporter_context", file),
                        (size_t)length);
        expect(file, xprintf("export %zu", i), value,
               j_hex(e, "exported_value", file));
    }
}

/* One vector of a draft-ietf-hpke-pq file: the whole of HPKE with KEM
 * 0x0051, under the vector's own KDF and AEAD. */
static void check_hybrid_hpke(const char *file) {
    const jval *all = list_of(file, 13), *v = NULL;
    for (size_t i = 0; i < all->count; i++)
        if (j_int(all->items[i], "kem_id", file) == HYBRID_ID) {
            if (v != NULL)
                die("%s: more than one MLKEM1024-P384 vector", file);
            v = all->items[i];
        }
    if (v == NULL)
        die("%s: no MLKEM1024-P384 vector", file);
    const hpke_kdf *kdf = kdf_by_id(j_int(v, "kdf_id", file));
    const hpke_aead *aead = aead_by_id(j_int(v, "aead_id", file));
    if (kdf == NULL || aead == NULL || aead->cipher == NULL)
        die("%s: the MLKEM1024-P384 vector has another KDF or AEAD", file);
    base_mode(v, file);

    bytes seed = hybrid_derive_seed(j_hex(v, "ikmR", file));
    expect(file, "skRm from ikmR", seed, j_hex(v, "skRm", file));
    hybrid_key key = hybrid_from_seed(seed);
    expect(file, "pkRm from skRm", key.pub, j_hex(v, "pkRm", file));
    hybrid_secret sent = hybrid_encap(key.pub, j_hex(v, "ikmE", file)), got;
    expect(file, "enc from ikmE", sent.enc, j_hex(v, "enc", file));
    expect(file, "shared_secret", sent.shared_secret,
           j_hex(v, "shared_secret", file));
    if (!hybrid_decap(&key, sent.enc, &got) ||
        !b_eq(got.shared_secret, sent.shared_secret))
        die("%s: decapsulation disagrees with encapsulation", file);

    hpke_context ctx = hpke_schedule(HYBRID_ID, kdf, aead, sent.shared_secret,
                                     j_hex(v, "info", file));
    expect(file, "suite_id", ctx.suite_id, j_hex(v, "suite_id", file));
    expect(file, "key", ctx.key, j_hex(v, "key", file));
    expect(file, "base_nonce", ctx.base_nonce, j_hex(v, "base_nonce", file));
    expect(file, "exporter_secret", ctx.exporter_secret,
           j_hex(v, "exporter_secret", file));
    check_uses(file, v, &ctx, 10, 5);
}

/* The KEM by itself, with the two halves of the expanded seed shown. */
static void check_concrete_hybrid(void) {
    const char *file = "concrete-hybrid-kems-04.json";
    const jval *all = j_array(input_json(file), "mlkem1024_p384", file);
    if (all->count != 10)
        die("%s: not ten MLKEM1024-P384 vectors", file);
    for (size_t i = 0; i < all->count; i++) {
        const jval *v = all->items[i];
        bytes seed = j_hex(v, "seed", file);
        if (!b_eq(seed, j_hex(v, "decapsulation_key", file)))
            die("%s: vector %zu's decapsulation key is not its seed", file, i);
        hybrid_key key = hybrid_from_seed(seed);
        expect(file, xprintf("vector %zu decapsulation_key_pq", i),
               key.mlkem_seed, j_hex(v, "decapsulation_key_pq", file));
        expect(file, xprintf("vector %zu decapsulation_key_t", i), key.scalar,
               j_hex(v, "decapsulation_key_t", file));
        expect(file, xprintf("vector %zu encapsulation_key", i), key.pub,
               j_hex(v, "encapsulation_key", file));
        hybrid_secret sent =
            hybrid_encap(key.pub, j_hex(v, "randomness", file)), got;
        expect(file, xprintf("vector %zu ciphertext", i), sent.enc,
               j_hex(v, "ciphertext", file));
        expect(file, xprintf("vector %zu shared_secret", i),
               sent.shared_secret, j_hex(v, "shared_secret", file));
        if (!hybrid_decap(&key, sent.enc, &got) ||
            !b_eq(got.shared_secret, sent.shared_secret))
            die("%s: vector %zu does not decapsulate", file, i);
    }
}

/* Go's test draws 1,000 inputs for each digest from SHAKE128 of the
 * empty string: one length byte, then that many bytes. */
enum { DRAWS = 1000, DRAW_MAX = 255, STREAM = 2 * DRAWS * (1 + DRAW_MAX) };

static bytes draw(bytes stream, size_t *at) {
    size_t length = stream.p[*at];
    bytes out = b_sub(stream, *at + 1, *at + 1 + length);
    *at += 1 + length;
    return out;
}

typedef struct {
    bytes all;
    size_t used;
} sink;

static void sink_add(sink *s, bytes b) {
    if (s->used + b.n > s->all.n)
        die("an accumulated digest outgrew its buffer");
    if (b.n > 0)
        memcpy(s->all.p + s->used, b.p, b.n);
    s->used += b.n;
}

static bytes sink_digest(const sink *s) {
    return xof("SHAKE128", b_sub(s->all, 0, s->used), 16);
}

/* The digest of 1,000 ciphertexts sealed under consecutive sequence
 * numbers, each opened again on the way. */
static bytes accumulate_encryptions(const hpke_context *ctx, bytes stream,
                                    const char *file) {
    sink s = {b_new(DRAWS * (DRAW_MAX + 16)), 0};
    size_t at = 0;
    for (uint64_t seq = 0; seq < DRAWS; seq++) {
        bytes aad = draw(stream, &at), plaintext = draw(stream, &at), back;
        bytes ct = hpke_seal(ctx, seq, aad, plaintext);
        if (!hpke_open(ctx, seq, aad, ct, &back) || !b_eq(back, plaintext))
            die("%s: an accumulated encryption does not open again", file);
        sink_add(&s, ct);
    }
    return sink_digest(&s);
}

/* The digest of 1,000 exports, of 0 to 999 bytes. */
static bytes accumulate_exports(const hpke_context *ctx, bytes stream) {
    sink s = {b_new(DRAWS * DRAWS / 2), 0};
    size_t at = 0;
    for (size_t length = 0; length < DRAWS; length++)
        sink_add(&s, hpke_export(ctx, draw(stream, &at), length));
    return sink_digest(&s);
}

static void check_rfc9180_vector(const char *file, const jval *v,
                                 bytes stream) {
    long kem_id = j_int(v, "kem_id", file), kdf_id = j_int(v, "kdf_id", file);
    long aead_id = j_int(v, "aead_id", file);
    const dhkem *kem = dhkem_by_id(kem_id);
    const hpke_kdf *kdf = kdf_by_id(kdf_id);
    const hpke_aead *aead = aead_by_id(aead_id);
    const char *id =
        xprintf("kem %04lx kdf %04lx aead %04lx", kem_id, kdf_id, aead_id);
    if (kem == NULL || kdf == NULL || aead == NULL)
        die("%s: %s is a suite this program cannot check", file, id);
    base_mode(v, file);

    bytes sk_r = dhkem_derive(kem, j_hex(v, "ikmR", file)), enc;
    bytes pk_r = dhkem_public(kem, sk_r);
    expect(file, xprintf("%s skRm from ikmR", id), sk_r,
           j_hex(v, "skRm", file));
    expect(file, xprintf("%s pkRm", id), pk_r, j_hex(v, "pkRm", file));
    bytes sk_e = dhkem_derive(kem, j_hex(v, "ikmE", file));
    bytes secret = dhkem_encap(kem, sk_e, pk_r, &enc);
    expect(file, xprintf("%s enc from ikmE", id), enc, j_hex(v, "enc", file));
    if (!b_eq(dhkem_decap(kem, sk_r, enc), secret))
        die("%s: %s: decapsulation disagrees with encapsulation", file, id);

    hpke_context ctx =
        hpke_schedule(kem->id, kdf, aead, secret, j_hex(v, "info", file));
    int has_digest = j_find(v, "encryptions_accumulated") != NULL;
    if (has_digest != (aead->cipher != NULL))
        die("%s: %s: an encryption digest only where there is a cipher",
            file, id);
    if (has_digest)
        expect(file, xprintf("%s encryptions_accumulated", id),
               accumulate_encryptions(&ctx, stream, file),
               j_hex(v, "encryptions_accumulated", file));
    expect(file, xprintf("%s exports_accumulated", id),
           accumulate_exports(&ctx, stream),
           j_hex(v, "exports_accumulated", file));
}

/* The one vector of the RFC's own dataset that uses the key schedule
 * and AEAD of suite 0x01: DHKEM(P-256, HKDF-SHA256), HKDF-SHA256,
 * AES-256-GCM, base mode. Go's copy keeps only digests it computed
 * itself for this suite, so the RFC's key, base_nonce and ciphertexts
 * are compared here, where agreeing means agreeing with the standard. */
static void check_rfc9180_dataset(void) {
    const char *file = "rfc9180-test-vectors.json";
    const jval *all = list_of(file, 128), *v = NULL;
    const dhkem *kem = dhkem_by_id(0x0010);
    for (size_t i = 0; i < all->count; i++) {
        const jval *c = all->items[i];
        if (j_int(c, "mode", file) != 0 || j_int(c, "kem_id", file) != 0x10 ||
            j_int(c, "kdf_id", file) != HKDF_SHA256.id ||
            j_int(c, "aead_id", file) != AES256GCM.id)
            continue;
        if (v != NULL)
            die("%s: two vectors for the one suite", file);
        v = c;
    }
    if (v == NULL)
        die("%s: no base-mode P-256, HKDF-SHA256, AES-256-GCM vector", file);

    bytes sk_r = dhkem_derive(kem, j_hex(v, "ikmR", file)), enc;
    bytes sk_e = dhkem_derive(kem, j_hex(v, "ikmE", file));
    bytes pk_r = dhkem_public(kem, sk_r);
    bytes secret = dhkem_encap(kem, sk_e, pk_r, &enc);
    expect(file, "skRm from ikmR", sk_r, j_hex(v, "skRm", file));
    expect(file, "pkRm", pk_r, j_hex(v, "pkRm", file));
    expect(file, "skEm from ikmE", sk_e, j_hex(v, "skEm", file));
    expect(file, "pkEm", enc, j_hex(v, "pkEm", file));
    expect(file, "enc", enc, j_hex(v, "enc", file));
    expect(file, "shared_secret", secret, j_hex(v, "shared_secret", file));
    if (!b_eq(dhkem_decap(kem, sk_r, enc), secret))
        die("%s: decapsulation disagrees with encapsulation", file);

    hpke_context ctx = hpke_schedule(kem->id, &HKDF_SHA256, &AES256GCM,
                                     secret, j_hex(v, "info", file));
    expect(file, "key", ctx.key, j_hex(v, "key", file));
    expect(file, "base_nonce", ctx.base_nonce, j_hex(v, "base_nonce", file));
    expect(file, "exporter_secret", ctx.exporter_secret,
           j_hex(v, "exporter_secret", file));
    check_uses(file, v, &ctx, 257, 3);
}

void check_hpke_vectors(void) {
    const char *rfc = "go-rfc9180.json";
    const jval *all = list_of(rfc, 24);
    bytes stream = xof("SHAKE128", b_new(0), STREAM);
    check_hybrid_hpke("go-hpke-pq.json");
    check_hybrid_hpke("hpke-pq-05.json");
    check_concrete_hybrid();
    for (size_t i = 0; i < all->count; i++)
        check_rfc9180_vector(rfc, all->items[i], stream);
    check_rfc9180_dataset();
}
