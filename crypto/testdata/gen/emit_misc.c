/* The sections about inputs rather than operations: keypair documents,
 * contexts and public keys that must be refused before any key work. */
#include "emit.h"

#include <string.h>

static const char *keypair(const char *v, const char *sign_seed,
                           const char *box_seed) {
    return xprintf("{\"v\":%s,\"sign_seed\":\"%s\",\"box_seed\":\"%s\"}", v,
                   sign_seed, box_seed);
}

/* document writes one refused keypair document, after this program
 * has refused it twice: by v2_keypair_valid, the rule every twin is
 * held to, and by v2_keypair_loose, the spec's section 3 read at its
 * loosest. So each of these is wrong under every reading, and not only
 * because a stored keypair has one spelling. */
static void document(writer *w, const char *why, const char *json) {
    bytes sign_seed, box_seed, text = b_str(json);
    if (v2_keypair_valid(text, &sign_seed, &box_seed))
        die("keypair_json refused \"%s\": it is the valid document", why);
    if (v2_keypair_loose(text, &sign_seed, &box_seed))
        die("keypair_json refused \"%s\": a reading of the spec's section "
            "3 loads it",
            why);
    w_begin(w, NULL, '{');
    w_text(w, "why", why);
    w_document(w, "json", text);
    w_end(w);
}

static char *upper(const char *hex) {
    char *out = xprintf("%s", hex);
    for (char *c = out; *c != 0; c++)
        if (*c >= 'a' && *c <= 'f')
            *c = (char)(*c - 'a' + 'A');
    return out;
}

/* What the spec's section 3 names. The spellings it left open, which
 * the Go package then settled, are refuse_spellings'. */
static void refuse_members(writer *w, const char *s, const char *b) {
    const char *s2 = hex_of(signer("sign-b")->seed);
    const char *b2 = hex_of(box("box-b")->seed);
    const char *rest =
        xprintf("\"sign_seed\":\"%s\",\"box_seed\":\"%s\"", s, b);
    document(w, "the member v twice", xprintf("{\"v\":2,\"v\":2,%s}", rest));
    document(w, "the member sign_seed twice, with one value",
             xprintf("{\"v\":2,\"sign_seed\":\"%s\",%s}", s, rest));
    document(w, "the member box_seed twice, with two values",
             xprintf("{\"v\":2,%s,\"box_seed\":\"%s\"}", rest, b2));
    document(w,
             "Sign_Seed and sign_seed: one member to a reader that folds "
             "case, as Go's encoding/json does",
             xprintf("{\"v\":2,\"Sign_Seed\":\"%s\",%s}", s2, rest));
    document(w, "V and v", xprintf("{\"V\":2,\"v\":2,%s}", rest));
    document(w, "a member the format does not have",
             xprintf("{\"v\":2,%s,\"note\":\"\"}", rest));
    document(w, "no member v", xprintf("{%s}", rest));
    document(w, "no member sign_seed",
             xprintf("{\"v\":2,\"box_seed\":\"%s\"}", b));
    document(w, "no member box_seed",
             xprintf("{\"v\":2,\"sign_seed\":\"%s\"}", s));
    document(w, "sign_seed is null",
             xprintf("{\"v\":2,\"sign_seed\":null,\"box_seed\":\"%s\"}", b));
    document(w, "a v1 keypair: two scalars and no v",
             xprintf("{\"sign_priv_d\":\"%s\",\"box_priv_d\":\"%s\"}", s, b));
}

static void refuse_values(writer *w, const char *s, const char *b) {
    const char *good = keypair("2", s, b);
    document(w, "sign_seed in upper-case hex", keypair("2", upper(s), b));
    document(w, "box_seed in upper-case hex", keypair("2", s, upper(b)));
    document(w, "sign_seed is 31 bytes",
             keypair("2", xprintf("%.62s", s), b));
    document(w, "box_seed is 33 bytes", keypair("2", s, xprintf("%s00", b)));
    document(w, "sign_seed has an odd number of digits",
             keypair("2", xprintf("%.63s", s), b));
    document(w, "box_seed has a character that is not hex",
             keypair("2", s, xprintf("%.63sg", b)));
    document(w, "v is 1", keypair("1", s, b));
    document(w, "v is 3", keypair("3", s, b));
    document(w, "v is the string \"2\"", keypair("\"2\"", s, b));
    document(w, "an array holding the document", xprintf("[%s]", good));
    document(w, "the document twice over", xprintf("%s%s", good, good));
    document(w, "nothing at all", "");
}

typedef struct {
    writer *w;
    bytes valid, sign_seed, box_seed;
} spellings;

/* spelling writes one document that is the valid one written another
 * way, or near enough to be taken for it, after v2_keypair_valid has
 * refused it. Where same is set the loose reader must load it as the
 * valid document's own two seeds. That is what makes it a second
 * spelling of one keypair, which nothing but the one-spelling rule
 * refuses, and it is how a variant built wrong here would show. */
static void spelling(spellings *s, const char *why, bytes text, int same) {
    bytes sign_seed, box_seed;
    if (v2_keypair_valid(text, &sign_seed, &box_seed))
        die("keypair_json refused \"%s\": it is the valid document", why);
    int loads = v2_keypair_loose(text, &sign_seed, &box_seed) &&
                b_eq(sign_seed, s->sign_seed) && b_eq(box_seed, s->box_seed);
    if (loads != same)
        die("keypair_json refused \"%s\": the loose reader %s it as the "
            "valid document's keys",
            why, loads ? "loads" : "does not load");
    w_begin(s->w, NULL, '{');
    w_text(s->w, "why", why);
    w_document(s->w, "json", text);
    w_end(s->w);
}

/* with puts new in the place of old, which text must hold once. */
static bytes with(bytes text, const char *old, const char *new) {
    size_t n = strlen(old), at = 0, found = 0;
    for (size_t i = 0; i + n <= text.n; i++)
        if (memcmp(text.p + i, old, n) == 0) {
            at = i;
            found++;
        }
    if (found != 1)
        die("a keypair spelling: \"%s\" is in the document %zu times", old,
            found);
    return b_splice(text, at, at + n, b_str(new));
}

static void refuse_space(spellings *s) {
    bytes valid = s->valid, mark = b_hex("efbbbf", "a byte order mark");
    spelling(s, "a space after the opening brace",
             b_splice(valid, 1, 1, b_str(" ")), 1);
    spelling(s, "a space after a colon", with(valid, "\"v\":2", "\"v\": 2"),
             1);
    spelling(s, "a space after a comma", with(valid, ",\"box", ", \"box"), 1);
    spelling(s, "a space before the closing brace",
             b_splice(valid, valid.n - 1, valid.n - 1, b_str(" ")), 1);
    spelling(s, "a space at the start", b_cat(2, b_str(" "), valid), 1);
    spelling(s, "a newline at the end", b_cat(2, valid, b_str("\n")), 1);
    spelling(s, "a carriage return and a newline at the end",
             b_cat(2, valid, b_str("\r\n")), 1);
    spelling(s, "a tab at the end", b_cat(2, valid, b_str("\t")), 1);
    spelling(s, "a byte order mark, ef bb bf, at the start",
             b_cat(2, mark, valid), 0);
    spelling(s, "a NUL at the end", b_cat(2, valid, b_new(1)), 0);
}

/* The six characters \u00XX, which a reader of JSON takes for the one
 * character they name. */
static const char *escaped(char character) {
    return xprintf("\\u00%02x", (unsigned)character);
}

static void refuse_respelt(spellings *s, const char *sign, const char *box) {
    bytes valid = s->valid;
    spelling(s, "box_seed before sign_seed",
             b_str(xprintf("{\"v\":2,\"box_seed\":\"%s\",\"sign_seed\":\"%s\"}",
                           box, sign)),
             1);
    spelling(s, "v last",
             b_str(xprintf("{\"sign_seed\":\"%s\",\"box_seed\":\"%s\",\"v\":2}",
                           sign, box)),
             1);
    spelling(s, "Sign_Seed for sign_seed, and no other member of that name",
             with(valid, "sign_seed", "Sign_Seed"), 1);
    spelling(s, "BOX_SEED for box_seed", with(valid, "box_seed", "BOX_SEED"),
             1);
    spelling(s, "V for v", with(valid, "\"v\"", "\"V\""), 1);
    spelling(s, "v is 2.0", with(valid, ":2,", ":2.0,"), 1);
    spelling(s, "v is 2e0", with(valid, ":2,", ":2e0,"), 1);
    spelling(s, "v is 02", with(valid, ":2,", ":02,"), 1);
    spelling(s,
             "the name v written as an escape: a backslash, u0076",
             with(valid, "\"v\"", xprintf("\"%s\"", escaped('v'))), 1);
    spelling(s, "the first digit of sign_seed written as an escape",
             with(valid, xprintf(":\"%s\"", sign),
                  xprintf(":\"%s%s\"", escaped(sign[0]), sign + 1)),
             1);
    spelling(s,
             "both seeds in sign_seed and none in box_seed: the document's "
             "length, 164 bytes, with the seeds not where they belong",
             b_str(xprintf("{\"v\":2,\"sign_seed\":\"%s%s\",\"box_seed\":\"\"}",
                           sign, box)),
             0);
}

static void emit_keypairs(writer *w) {
    const sign_key *sign = signer("sign-a");
    const box_key *to = box("box-a");
    const char *s = hex_of(sign->seed), *b = hex_of(to->seed);
    const char *good = keypair("2", s, b);
    spellings spelt = {w, b_str(good), sign->seed, to->seed};
    bytes sign_seed, box_seed;
    if (!v2_keypair_valid(spelt.valid, &sign_seed, &box_seed) ||
        !b_eq(sign_seed, sign->seed) || !b_eq(box_seed, to->seed))
        die("the valid keypair document does not load as its two keys");
    if (!v2_keypair_loose(spelt.valid, &sign_seed, &box_seed) ||
        !b_eq(sign_seed, sign->seed) || !b_eq(box_seed, to->seed))
        die("the loose reader does not load the valid keypair document");
    w_begin(w, "keypair_json", '{');
    w_begin(w, "valid", '[');
    w_begin(w, NULL, '{');
    w_text(w, "sign", sign->name);
    w_text(w, "box", to->name);
    w_text(w, "json", good);
    w_end(w);
    w_end(w);
    w_begin(w, "refused", '[');
    refuse_members(w, s, b);
    refuse_values(w, s, b);
    refuse_space(&spelt);
    refuse_respelt(&spelt, s, b);
    w_end(w);
    w_end(w);
}

/* Each context is given twice: as the JSON string the file carries and
 * as the bytes it stands for, which v2_context_valid must refuse. */
static void context(writer *w, const char *why, const char *json,
                    const char *hex) {
    if (v2_context_valid(b_hex(hex, why)))
        die("contexts_refused \"%s\" is a valid context", why);
    w_begin(w, NULL, '{');
    w_text(w, "why", why);
    w_literal(w, "context", json);
    w_end(w);
}

static void emit_contexts(writer *w) {
    char *long_text = xalloc(257), *long_hex = xalloc(513);
    memset(long_text, 'a', 256);
    for (int i = 0; i < 256; i++)
        memcpy(long_hex + 2 * i, "61", 2);
    w_begin(w, "contexts_refused", '[');
    context(w, "empty", "\"\"", "");
    context(w, "256 bytes", xprintf("\"%s\"", long_text), long_hex);
    context(w, "a space", "\"example grant\"", "6578616d706c65206772616e74");
    context(w, "a tab", "\"example\\tgrant\"", "6578616d706c65096772616e74");
    context(w, "a newline at the end", "\"example/grant\\n\"",
            "6578616d706c652f6772616e740a");
    context(w, "a NUL", "\"example\\u0000grant\"",
            "6578616d706c65006772616e74");
    context(w, "DEL, 7f", "\"example\\u007fgrant\"",
            "6578616d706c657f6772616e74");
    context(w, "a character above 7e, e with an acute accent",
            "\"ex\\u00e9mple\"", "6578c3a96d706c65");
    w_end(w);
}

/* with_coefficient sets one of the 1,024 twelve-bit coefficients of an
 * ML-KEM-1024 encapsulation key (FIPS 203's ByteEncode12 packs them
 * low bit first). */
static bytes with_coefficient(bytes pub, size_t index, unsigned value) {
    bytes out = b_of(pub.p, pub.n);
    for (size_t bit = 0; bit < 12; bit++) {
        size_t at = 12 * index + bit;
        uint8_t mask = (uint8_t)(1u << (at % 8));
        if (value >> bit & 1)
            out.p[V2_TAG + at / 8] |= mask;
        else
            out.p[V2_TAG + at / 8] &= (uint8_t)~mask;
    }
    return out;
}

static void key_refused(writer *w, const char *why, bytes pub) {
    if (v2_box_public_valid(pub) || v2_sign_public_valid(pub))
        die("public_keys_refused \"%s\" is a valid key", why);
    w_begin(w, NULL, '{');
    w_text(w, "why", why);
    w_hex(w, "public", pub);
    w_end(w);
}

enum { Q = 3329, COEFFICIENTS = 1024, POINT_AT = V2_TAG + MLKEM_EK };

static void refuse_box_keys(writer *w, bytes pub) {
    bytes all_high = b_of(pub.p, pub.n), raw = b_sub(pub, V2_TAG, pub.n);
    bytes point = b_sub(pub, POINT_AT, pub.n);
    bad_point bad[BAD_POINTS];
    memset(all_high.p + V2_TAG, 0xff, COEFFICIENTS * 12 / 8);
    key_refused(w,
                "box key: the first ML-KEM coefficient is q = 3329, one "
                "over what FIPS 203's modulus check allows",
                with_coefficient(pub, 0, Q));
    key_refused(w, "box key: the first ML-KEM coefficient is 4095",
                with_coefficient(pub, 0, 4095));
    key_refused(w, "box key: the last ML-KEM coefficient, 1023, is q",
                with_coefficient(pub, COEFFICIENTS - 1, Q));
    key_refused(w, "box key: every ML-KEM coefficient is 4095", all_high);
    for (size_t i = 0, n = bad_points(point, bad); i < n; i++)
        key_refused(w, xprintf("box key, the P-384 point: %s", bad[i].why),
                    b_splice(pub, POINT_AT, pub.n, bad[i].point));
    key_refused(w, "box key: the last byte is missing",
                b_sub(pub, 0, pub.n - 1));
    key_refused(w, "box key: one byte, 00, is appended",
                b_cat(2, pub, b_new(1)));
    key_refused(w, "box key: the version byte is 01", b_flip(pub, 0, 0x03));
    key_refused(w, "box key: the version byte is 03", b_flip(pub, 0, 0x01));
    key_refused(w, "box key: the suite byte is 00", b_flip(pub, 1, 0x01));
    key_refused(w, "box key: the suite byte is 03", b_flip(pub, 1, 0x02));
    key_refused(w, "box key: no tag, 1,665 bytes", raw);
    key_refused(w, "box key: the tag alone", b_sub(pub, 0, V2_TAG));
    key_refused(w, "box key under the signature suite's tag",
                v2_tagged(V2_SUITE_SIGN, raw));
}

static void refuse_sign_keys(writer *w, bytes pub) {
    bytes raw = b_sub(pub, V2_TAG, pub.n);
    key_refused(w, "sign key: the last byte is missing",
                b_sub(pub, 0, pub.n - 1));
    key_refused(w, "sign key: one byte, 00, is appended",
                b_cat(2, pub, b_new(1)));
    key_refused(w, "sign key: the version byte is 01", b_flip(pub, 0, 0x03));
    key_refused(w, "sign key: the suite byte is 03", b_flip(pub, 1, 0x01));
    key_refused(w, "sign key: no tag, 1,952 bytes", raw);
    key_refused(w, "sign key: the tag alone", b_sub(pub, 0, V2_TAG));
    key_refused(w, "sign key under the sealing suite's tag",
                v2_tagged(V2_SUITE_SEAL, raw));
    key_refused(w, "nothing at all", b_new(0));
}

/* q - 1 is in range: a twin whose check is off by one refuses a key
 * that every other implementation accepts. */
static void emit_public_keys(writer *w) {
    bytes box_pub = box("box-a")->pub, sign_pub = signer("sign-a")->pub;
    bytes edge = with_coefficient(box_pub, 0, Q - 1);
    if (!v2_box_public_valid(edge))
        die("a box key with a coefficient of q - 1 is refused here");
    w_begin(w, "public_keys_accepted", '[');
    w_begin(w, NULL, '{');
    w_text(w, "why",
           "box key: the first ML-KEM coefficient is q - 1 = 3328, the "
           "highest the modulus check allows");
    w_hex(w, "public", edge);
    w_hex(w, "key_id", v2_key_id(edge));
    w_end(w);
    w_end(w);
    w_begin(w, "public_keys_refused", '[');
    refuse_box_keys(w, box_pub);
    refuse_sign_keys(w, sign_pub);
    w_end(w);
    w_begin(w, "seal_refused", '[');
    w_begin(w, NULL, '{');
    w_text(w, "why", "a sign public key where the recipient's box key goes");
    w_hex(w, "public", sign_pub);
    w_end(w);
    w_end(w);
}

void emit_inputs(writer *w) {
    emit_keypairs(w);
    emit_contexts(w);
    emit_public_keys(w);
}
