/* The sealing sections: envelopes that open, and envelopes, contexts,
 * AADs and recipients that must not. */
#include "emit.h"

#include <string.h>

/* A NULL context is the 255-byte one. */
typedef struct {
    const char *name, *recipient, *context;
    size_t aad, plaintext;
} seal_case;

/* The spec's list (section 6): no plaintext, one byte, 4,096 bytes,
 * with and without AAD, a 255-byte context. seal-96 is the base of most
 * refusals. With 96 bytes of plaintext it is still the shortest length
 * an envelope may have once the one-byte identity stands in for its
 * point, so that case reaches the point check, not the length check. */
static const seal_case cases[] = {
    {"seal-empty", "box-a", SEAL_CONTEXT, 0, 0},
    {"seal-one-byte", "box-a", SEAL_CONTEXT, 0, 1},
    {"seal-key", "box-a", SEAL_CONTEXT, 24, 32},
    {"seal-96", "box-a", SEAL_CONTEXT, 24, 96},
    {"seal-4096", "box-b", SEAL_CONTEXT, 300, 4096},
    {"seal-context-255", "box-b", NULL, 16, 32},
    {"seal-context-1", "box-c", "!", 0, 32},
};
enum { CASES = sizeof cases / sizeof *cases };

typedef struct {
    const seal_case *c;
    const box_key *to;
    bytes context, aad, plaintext, ikm_e;
    v2_envelope env;
} sealing;

static sealing made[CASES];

static const sealing *sealed(const char *name) {
    for (int i = 0; i < CASES; i++) {
        sealing *s = &made[i];
        if (strcmp(cases[i].name, name) != 0)
            continue;
        if (s->c != NULL)
            return s;
        s->c = &cases[i];
        s->to = box(s->c->recipient);
        s->context = s->c->context ? b_str(s->c->context) : long_context();
        s->aad = fixture(xprintf("%s/aad", name), s->c->aad);
        s->plaintext = fixture(xprintf("%s/plaintext", name), s->c->plaintext);
        s->ikm_e = fixture(xprintf("%s/ikm_e", name), HYBRID_IKME);
        s->env = v2_seal(s->to->pub, s->context, s->aad, s->plaintext,
                         s->ikm_e);
        return s;
    }
    die("no seal case is called %s", name);
}

sealed_case sealed_envelope(const char *name) {
    const sealing *s = sealed(name);
    sealed_case out = {s->to, s->context, s->aad, s->plaintext,
                       s->env.sealed};
    return out;
}

static void emit_sealing(writer *w, const sealing *s) {
    bytes back;
    if (v2_open(&s->to->key, s->context, s->aad, s->env.sealed, &back) !=
            V2_OK ||
        !b_eq(back, s->plaintext) ||
        s->env.sealed.n != s->plaintext.n + V2_SEAL_OVERHEAD)
        die("%s does not open to its plaintext", s->c->name);
    w_begin(w, NULL, '{');
    w_text(w, "name", s->c->name);
    w_text(w, "recipient", s->to->name);
    w_bytes_text(w, "context", s->context);
    w_hex(w, "aad", s->aad);
    w_hex(w, "plaintext", s->plaintext);
    w_hex(w, "ikm_e", s->ikm_e);
    w_hex(w, "enc", s->env.enc);
    w_hex(w, "shared_secret", s->env.shared_secret);
    w_hex(w, "info", s->env.info);
    w_hex(w, "aead_aad", s->env.aead_aad);
    w_hex(w, "key", s->env.key);
    w_hex(w, "base_nonce", s->env.base_nonce);
    w_hex(w, "ciphertext", s->env.ciphertext);
    w_hex(w, "sealed", s->env.sealed);
    w_end(w);
}

/* Where the parts of an envelope start. */
enum {
    AT_MLKEM = V2_TAG,
    AT_POINT = V2_TAG + MLKEM_CT,
    AT_CIPHERTEXT = V2_TAG + HYBRID_ENC
};

typedef struct {
    writer *w;
    const sealing *base;
} refusals;

/* refuse writes one case, after the open in v2.c has refused it in the
 * way the case claims: a "negative" that opens here is a bug in this
 * program, and must not reach the file. */
static void refuse(refusals *r, const char *why, const box_key *opener,
                   bytes context, bytes aad, bytes envelope,
                   v2_result expected) {
    bytes plaintext;
    v2_result got = v2_open(&opener->key, context, aad, envelope, &plaintext);
    if (got != expected || expected == V2_OK)
        die("open_refused \"%s\": answered %d here, not %d", why, got,
            expected);
    w_begin(r->w, NULL, '{');
    w_text(r->w, "why", why);
    w_text(r->w, "base", r->base->c->name);
    w_text(r->w, "recipient", opener->name);
    w_bytes_text(r->w, "context", context);
    w_hex(r->w, "aad", aad);
    w_hex(r->w, "sealed", envelope);
    w_text(r->w, "error", v2_error_name(expected));
    w_end(r->w);
}

static void changed(refusals *r, const char *why, bytes envelope) {
    refuse(r, why, r->base->to, r->base->context, r->base->aad, envelope,
           V2_REFUSED);
}

static void header(refusals *r, const char *why, uint8_t version,
                   uint8_t suite) {
    bytes envelope = b_of(r->base->env.sealed.p, r->base->env.sealed.n);
    envelope.p[0] = version;
    envelope.p[1] = suite;
    refuse(r, why, r->base->to, r->base->context, r->base->aad, envelope,
           V2_UNSUPPORTED);
}

static void refuse_headers(refusals *r) {
    header(r, "the version byte is 01", 0x01, V2_SUITE_SEAL);
    header(r, "the version byte is 03", 0x03, V2_SUITE_SEAL);
    header(r, "the version byte is 00", 0x00, V2_SUITE_SEAL);
    header(r, "the version byte is ff", 0xff, V2_SUITE_SEAL);
    header(r, "the suite byte is 00", V2_VERSION, 0x00);
    header(r, "the suite byte is 02, the signature suite", V2_VERSION,
           V2_SUITE_SIGN);
    header(r, "the suite byte is 03", V2_VERSION, 0x03);
    header(r, "the suite byte is ff", V2_VERSION, 0xff);
    header(r, "the two header bytes are swapped", V2_SUITE_SEAL, V2_VERSION);
}

static void refuse_lengths(refusals *r) {
    bytes all = r->base->env.sealed, zero = b_new(1);
    const sealing *empty = sealed("seal-empty");
    changed(r, "the last byte is missing", b_sub(all, 0, all.n - 1));
    changed(r, "one byte, 00, is appended", b_cat(2, all, zero));
    changed(r, "the ciphertext and tag are missing: the header and enc alone",
            b_sub(all, 0, AT_CIPHERTEXT));
    changed(r, "the header alone", b_sub(all, 0, V2_TAG));
    r->base = empty;
    changed(r,
            "the last byte of an envelope with no plaintext is missing, "
            "which leaves it one byte under the shortest envelope",
            b_sub(empty->env.sealed, 0, empty->env.sealed.n - 1));
}

static void refuse_mlkem(refusals *r) {
    bytes all = r->base->env.sealed;
    changed(r, "a bit is flipped in the first byte of the ML-KEM ciphertext",
            b_flip(all, AT_MLKEM, 0x01));
    changed(r, "a bit is flipped in the middle of the ML-KEM ciphertext",
            b_flip(all, AT_MLKEM + MLKEM_CT / 2, 0x10));
    changed(r, "a bit is flipped in the last byte of the ML-KEM ciphertext",
            b_flip(all, AT_POINT - 1, 0x80));
}

static void refuse_points(refusals *r) {
    bytes all = r->base->env.sealed;
    bytes point = b_sub(all, AT_POINT, AT_CIPHERTEXT);
    bytes other =
        ec_public(&P384, fixture("other-point/scalar", P384_SCALAR));
    bad_point bad[BAD_POINTS];
    changed(r,
            "the ephemeral P-384 point is negated: the second spelling v1 "
            "allowed (#419), a valid point with the same X",
            b_splice(all, AT_POINT, AT_CIPHERTEXT, ec_negate(&P384, point)));
    changed(r, "the ephemeral P-384 point is another valid point",
            b_splice(all, AT_POINT, AT_CIPHERTEXT, other));
    for (size_t i = 0, n = bad_points(point, bad); i < n; i++)
        changed(r, xprintf("the ephemeral P-384 point: %s", bad[i].why),
                b_splice(all, AT_POINT, AT_CIPHERTEXT, bad[i].point));
}

static void refuse_ciphertext(refusals *r) {
    bytes all = r->base->env.sealed;
    const sealing *key = sealed("seal-key");
    changed(r, "a bit is flipped in the first byte of the ciphertext",
            b_flip(all, AT_CIPHERTEXT, 0x01));
    changed(r, "a bit is flipped in the last byte of the ciphertext",
            b_flip(all, all.n - 17, 0x01));
    changed(r, "a bit is flipped in the first byte of the tag",
            b_flip(all, all.n - 16, 0x01));
    changed(r, "a bit is flipped in the last byte of the tag",
            b_flip(all, all.n - 1, 0x80));
    changed(r,
            "the ciphertext and tag are seal-key's, sealed to the same "
            "recipient under the same context",
            b_cat(2, b_sub(all, 0, AT_CIPHERTEXT), key->env.ciphertext));
}

static void refuse_inputs(refusals *r) {
    const sealing *s = r->base;
    bytes all = s->env.sealed, none = b_new(0);
    const box_key *to = s->to;
    refuse(r, "the context differs in its last character", to,
           b_str("example/grant/v3"), s->aad, all, V2_REFUSED);
    refuse(r, "the context has lost its last character", to,
           b_str("example/grant/v"), s->aad, all, V2_REFUSED);
    refuse(r, "the context has one more character, a slash", to,
           b_str("example/grant/v2/"), s->aad, all, V2_REFUSED);
    refuse(r, "a bit is flipped in the AAD", to, s->context,
           b_flip(s->aad, 0, 0x01), all, V2_REFUSED);
    refuse(r, "the AAD is missing", to, s->context, none, all, V2_REFUSED);
    refuse(r, "the AAD has lost its last byte", to, s->context,
           b_sub(s->aad, 0, s->aad.n - 1), all, V2_REFUSED);
    refuse(r, "the AAD has one more byte, 00", to, s->context,
           b_cat(2, s->aad, b_new(1)), all, V2_REFUSED);
    refuse(r, "another recipient's key", box("box-b"), s->context, s->aad,
           all, V2_REFUSED);

    r->base = s = sealed("seal-empty");
    refuse(r, "an AAD of one byte, 00, where none was sealed", s->to,
           s->context, b_new(1), s->env.sealed, V2_REFUSED);
    r->base = s = sealed("seal-context-255");
    bytes context = b_of(s->context.p, s->context.n);
    context.p[context.n - 1] ^= 0x01;
    refuse(r, "the 255-byte context differs in its last character", s->to,
           context, s->aad, s->env.sealed, V2_REFUSED);
}

/* What the Go package settled for an input too short to hold a tag
 * (spec, "S3 as built"): it is refused as any other malformed envelope
 * is. Unsupported is for two tag bytes that are not 02 01, and no
 * bytes, or one, are not another version's envelope. */
static void refuse_short(refusals *r) {
    const uint8_t two = V2_VERSION, three = 0x03;
    changed(r, "no bytes at all", b_new(0));
    changed(r, "one byte, 02: the first byte of the tag and no second",
            b_of(&two, 1));
    changed(r,
            "one byte, 03: not unsupported, because one byte is not a tag",
            b_of(&three, 1));
}

void emit_seal(writer *w) {
    refusals r = {w, sealed("seal-96")};
    w_begin(w, "seal", '[');
    for (int i = 0; i < CASES; i++)
        emit_sealing(w, sealed(cases[i].name));
    w_end(w);
    w_begin(w, "open_refused", '[');
    refuse_headers(&r);
    refuse_mlkem(&r);
    refuse_points(&r);
    refuse_ciphertext(&r);
    refuse_inputs(&r);
    r.base = sealed("seal-96");
    refuse_lengths(&r);
    r.base = sealed("seal-96");
    refuse_short(&r);
    w_end(w);
}
