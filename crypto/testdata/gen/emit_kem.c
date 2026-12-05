/* The KEM by itself: known answers for a backend's admission test (spec
 * 5.2), malformed P-384 points, and the seed expansion with a stream
 * that rejects candidates, which no real seed can show. */
#include "emit.h"

#include <string.h>

/* bad_points lists encodings that must never be taken as P's: each is
 * refused by ec_point_valid here before it is offered to anyone else.
 * The last two are shorter than a point and so shorten whatever holds
 * them, for a reader that would trust the first byte to say how long
 * the encoding is. */
size_t bad_points(bytes point, bad_point out[BAD_POINTS]) {
    bytes compressed = ec_compressed(&P384, point);
    bytes prefixed = b_of(point.p, point.n);
    bytes origin = b_new(P384_POINT);
    prefixed.p[0] = compressed.p[0];
    origin.p[0] = 0x04;
    const bad_point all[BAD_POINTS] = {
        {"the prefix is 05, not 04", b_flip(point, 0, 0x01)},
        {"a bit is flipped in X, which takes it off the curve",
         b_flip(point, P384_SCALAR, 0x01)},
        {"a bit is flipped in Y, which takes it off the curve",
         b_flip(point, P384_POINT - 1, 0x01)},
        {"the compressed form's prefix on X || Y", prefixed},
        {"the hybrid form, 06 or 07 and then X || Y, which OpenSSL reads "
         "and Go does not",
         ec_hybrid_form(&P384, point)},
        {"the identity, as 00 and 96 zero bytes", b_new(P384_POINT)},
        {"04 and 96 zero bytes: (0, 0) is not on the curve", origin},
        {"the compressed form, 49 bytes in the place of 97", compressed},
        {"the identity as its single byte, 00, in the place of 97",
         b_new(1)},
    };
    for (size_t i = 0; i < BAD_POINTS; i++) {
        if (ec_point_valid(&P384, all[i].point))
            die("bad point \"%s\" is a valid point", all[i].why);
        out[i] = all[i];
    }
    return BAD_POINTS;
}

typedef struct {
    writer *w;
    const hybrid_key *key;
    bytes enc, secret;
} kem_case;

/* A changed ML-KEM ciphertext, or another valid point, is answered with
 * another secret: the exact one is recorded, so that "different" cannot
 * be satisfied by a constant. */
static void another_secret(kem_case *k, const char *why, bytes enc) {
    hybrid_secret got;
    if (!hybrid_decap(k->key, enc, &got) ||
        b_eq(got.shared_secret, k->secret))
        die("kem \"%s\": not another secret", why);
    w_begin(k->w, NULL, '{');
    w_text(k->w, "why", why);
    w_hex(k->w, "enc", enc);
    w_hex(k->w, "shared_secret", got.shared_secret);
    w_end(k->w);
}

static void no_secret(kem_case *k, const char *why, bytes enc) {
    hybrid_secret got;
    if (hybrid_decap(k->key, enc, &got))
        die("kem \"%s\": decapsulated", why);
    w_begin(k->w, NULL, '{');
    w_text(k->w, "why", why);
    w_hex(k->w, "enc", enc);
    w_true(k->w, "error");
    w_end(k->w);
}

static void emit_decapsulations(kem_case *k) {
    bytes point = b_sub(k->enc, MLKEM_CT, HYBRID_ENC);
    bad_point bad[BAD_POINTS];
    w_begin(k->w, "decapsulate", '[');
    another_secret(k,
                   "a bit is flipped in the first byte of the ML-KEM "
                   "ciphertext: implicit rejection, another secret and no "
                   "error",
                   b_flip(k->enc, 0, 0x01));
    another_secret(k,
                   "a bit is flipped in the last byte of the ML-KEM "
                   "ciphertext, byte 1567",
                   b_flip(k->enc, MLKEM_CT - 1, 0x80));
    another_secret(k,
                   "the P-384 point is negated: the same X, so the same "
                   "ECDH secret, and another KEM secret only because the "
                   "combiner hashes the point",
                   b_splice(k->enc, MLKEM_CT, HYBRID_ENC,
                            ec_negate(&P384, point)));
    for (size_t i = 0, n = bad_points(point, bad); i < n; i++)
        no_secret(k, xprintf("the P-384 point: %s", bad[i].why),
                  b_splice(k->enc, MLKEM_CT, HYBRID_ENC, bad[i].point));
    no_secret(k, "the last byte is missing",
              b_sub(k->enc, 0, HYBRID_ENC - 1));
    no_secret(k, "one byte, 00, is appended", b_cat(2, k->enc, b_new(1)));
    w_end(k->w);
}

static void emit_kem_case(writer *w, const char *name) {
    bytes seed = fixture(xprintf("%s/seed", name), HYBRID_SEED);
    bytes ikm_e = fixture(xprintf("%s/ikm_e", name), HYBRID_IKME);
    hybrid_key key = hybrid_from_seed(seed);
    hybrid_secret sent = hybrid_encap(key.pub, ikm_e), got;
    kem_case k = {w, &key, sent.enc, sent.shared_secret};
    if (!hybrid_decap(&key, sent.enc, &got) ||
        !b_eq(got.shared_secret, sent.shared_secret))
        die("%s does not decapsulate", name);
    w_begin(w, NULL, '{');
    w_text(w, "name", name);
    w_hex(w, "seed", seed);
    w_hex(w, "mlkem_seed", key.mlkem_seed);
    w_hex(w, "p384_scalar", key.scalar);
    w_hex(w, "public", key.pub);
    w_hex(w, "ikm_e", ikm_e);
    w_hex(w, "enc", sent.enc);
    w_hex(w, "mlkem_shared_secret", sent.mlkem_ss);
    w_hex(w, "p384_shared_secret", sent.p384_ss);
    w_hex(w, "shared_secret", sent.shared_secret);
    emit_decapsulations(&k);
    w_end(w);
}

/* One synthetic stream: 64 bytes for ML-KEM, then the given candidates
 * in place of the first 48-byte blocks, then untouched fixture bytes. */
static void emit_stream(writer *w, const char *name, const char *why,
                        int rejected, size_t count, const bytes *candidates) {
    size_t blocks = count + 2;
    bytes stream = fixture(xprintf("%s/stream", name),
                           MLKEM_SEED + blocks * P384_SCALAR);
    for (size_t i = 0; i < count; i++)
        memcpy(stream.p + MLKEM_SEED + i * P384_SCALAR, candidates[i].p,
               P384_SCALAR);
    hybrid_key key = hybrid_from_stream(stream);
    if (key.rejected != rejected)
        die("%s rejected %d candidates, not %d", name, key.rejected,
            rejected);
    w_begin(w, NULL, '{');
    w_text(w, "name", name);
    w_text(w, "why", why);
    w_hex(w, "stream", stream);
    w_int(w, "rejected", rejected);
    w_hex(w, "mlkem_seed", key.mlkem_seed);
    w_hex(w, "p384_scalar", key.scalar);
    w_hex(w, "public", key.pub);
    w_end(w);
}

/* n - 1 and n + 1, from the big-endian order n. Its last byte is 0x73,
 * so neither borrows nor carries. */
static bytes order_plus(int delta) {
    bytes n = ec_order(&P384);
    n.p[n.n - 1] = (uint8_t)(n.p[n.n - 1] + delta);
    return n;
}

static void emit_scalar_rejection(writer *w) {
    bytes zero = b_new(P384_SCALAR), one = b_new(P384_SCALAR);
    bytes max = b_new(P384_SCALAR), n = ec_order(&P384);
    one.p[P384_SCALAR - 1] = 1;
    memset(max.p, 0xff, max.n);
    const bytes zero_n[] = {zero, n}, above[] = {order_plus(1), max};
    const bytes lowest[] = {one}, highest[] = {order_plus(-1)};
    w_begin(w, "scalar_rejection", '[');
    emit_stream(w, "stream-plain", "no candidate is rejected", 0, 0, NULL);
    emit_stream(w, "stream-zero-then-n",
                "the first candidate is 0 and the second is the order n: "
                "the third, from the same stream, is the scalar",
                2, 2, zero_n);
    emit_stream(w, "stream-above-n",
                "the first candidate is n + 1 and the second is 2^384 - 1",
                2, 2, above);
    emit_stream(w, "stream-one",
                "the first candidate is 1, the lowest scalar, and is taken",
                0, 1, lowest);
    emit_stream(w, "stream-n-minus-1",
                "the first candidate is n - 1, the highest scalar, and is "
                "taken",
                0, 1, highest);
    w_end(w);
}

void emit_kem(writer *w) {
    w_begin(w, "kem", '[');
    emit_kem_case(w, "kem-a");
    emit_kem_case(w, "kem-b");
    w_end(w);
    emit_scalar_rejection(w);
}
