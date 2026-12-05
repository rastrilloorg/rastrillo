/* The signing sections: deterministic signatures that verify, and
 * signatures, messages, contexts and keys that must not. */
#include "emit.h"

#include <string.h>

/* A NULL context is the 255-byte one. */
typedef struct {
    const char *name, *key, *context;
    size_t message;
} sign_case;

/* The spec's list (section 6): an empty message, a short one and 64
 * KiB, with several contexts, the shortest and longest among them. */
static const sign_case cases[] = {
    {"sign-empty", "sign-a", SIGN_CONTEXT, 0},
    {"sign-short", "sign-a", SIGN_CONTEXT, 43},
    {"sign-64k", "sign-b", "example/audit/v2", 65536},
    {"sign-context-255", "sign-b", NULL, 32},
    {"sign-context-1", "sign-c", "~", 32},
};
enum { CASES = sizeof cases / sizeof *cases };

typedef struct {
    const sign_case *c;
    const sign_key *key;
    bytes context, message, signature;
} signing;

static signing made[CASES];

static const signing *signed_case(const char *name) {
    for (int i = 0; i < CASES; i++) {
        signing *s = &made[i];
        if (strcmp(cases[i].name, name) != 0)
            continue;
        if (s->c != NULL)
            return s;
        s->c = &cases[i];
        s->key = signer(s->c->key);
        s->context = s->c->context ? b_str(s->c->context) : long_context();
        s->message = fixture(xprintf("%s/message", name), s->c->message);
        s->signature = v2_sign(s->key->sk, s->context, s->message);
        return s;
    }
    die("no sign case is called %s", name);
}

static void emit_signing(writer *w, const signing *s) {
    if (!v2_verify(s->key->pub, s->context, s->message, s->signature) ||
        s->signature.n != V2_SIGNATURE)
        die("%s does not verify", s->c->name);
    w_begin(w, NULL, '{');
    w_text(w, "name", s->c->name);
    w_text(w, "key", s->key->name);
    w_bytes_text(w, "context", s->context);
    w_hex(w, "message", s->message);
    w_hex(w, "signature", s->signature);
    w_end(w);
}

typedef struct {
    writer *w;
    const signing *base;
} refusals;

/* refuse writes one case, after the verify in v2.c has said no to it. */
static void refuse(refusals *r, const char *why, bytes pub, bytes context,
                   bytes message, bytes signature) {
    if (v2_verify(pub, context, message, signature))
        die("verify_refused \"%s\": verifies here", why);
    w_begin(r->w, NULL, '{');
    w_text(r->w, "why", why);
    w_text(r->w, "base", r->base->c->name);
    w_hex(r->w, "public", pub);
    w_bytes_text(r->w, "context", context);
    w_hex(r->w, "message", message);
    w_hex(r->w, "signature", signature);
    w_end(r->w);
}

static void with_context(refusals *r, const char *why, bytes context) {
    const signing *s = r->base;
    refuse(r, why, s->key->pub, context, s->message, s->signature);
}

static void with_message(refusals *r, const char *why, bytes message) {
    const signing *s = r->base;
    refuse(r, why, s->key->pub, s->context, message, s->signature);
}

static void with_signature(refusals *r, const char *why, bytes signature) {
    const signing *s = r->base;
    refuse(r, why, s->key->pub, s->context, s->message, signature);
}

static void with_key(refusals *r, const char *why, bytes pub) {
    const signing *s = r->base;
    refuse(r, why, pub, s->context, s->message, s->signature);
}

static void refuse_inputs(refusals *r) {
    const signing *s = r->base, *empty = signed_case("sign-empty");
    with_context(r, "the context differs in its last character",
                 b_str("example/login/v3"));
    with_context(r, "the empty context, against a signature made with one",
                 b_new(0));
    with_context(r, "the context has lost its last character",
                 b_str("example/login/v"));
    with_context(r, "the context has one more character, a slash",
                 b_str("example/login/v2/"));
    with_message(r, "a bit is flipped in the message",
                 b_flip(s->message, 0, 0x01));
    with_message(r, "the message has lost its last byte",
                 b_sub(s->message, 0, s->message.n - 1));
    with_message(r, "the message has one more byte, 00",
                 b_cat(2, s->message, b_new(1)));
    with_message(r, "the message is empty", b_new(0));
    with_signature(r,
                   "the signature is sign-empty's: the same key and "
                   "context, another message",
                   empty->signature);
}

static void refuse_signatures(refusals *r) {
    bytes sig = r->base->signature, raw = b_sub(sig, V2_TAG, sig.n);
    with_signature(r, "a bit is flipped in the first byte after the tag",
                   b_flip(sig, V2_TAG, 0x01));
    with_signature(r, "a bit is flipped in the middle of the signature",
                   b_flip(sig, sig.n / 2, 0x10));
    with_signature(r, "a bit is flipped in the last byte of the signature",
                   b_flip(sig, sig.n - 1, 0x01));
    with_signature(r, "the last byte is missing", b_sub(sig, 0, sig.n - 1));
    with_signature(r, "one byte, 00, is appended", b_cat(2, sig, b_new(1)));
    with_signature(r, "the version byte of the signature's tag is 01",
                   b_flip(sig, 0, 0x03));
    with_signature(r,
                   "the suite byte of the signature's tag is 01, the "
                   "sealing suite: the tag must equal the key's",
                   b_flip(sig, 1, 0x03));
    with_signature(r, "the signature has no tag: 3,309 bytes", raw);
    with_signature(r, "the signature is empty", b_new(0));
}

static void refuse_keys(refusals *r) {
    bytes pub = r->base->key->pub, raw = b_sub(pub, V2_TAG, pub.n);
    bytes box_pub = box("box-a")->pub;
    with_key(r, "another sign key", signer("sign-b")->pub);
    with_key(r, "a bit is flipped in the first byte of the key after its tag",
             b_flip(pub, V2_TAG, 0x01));
    with_key(r, "a bit is flipped in the last byte of the key",
             b_flip(pub, pub.n - 1, 0x01));
    with_key(r, "a box public key in place of the sign key", box_pub);
    with_key(r,
             "a box public key under the signature suite's tag: 1,667 "
             "bytes, not 1,954",
             v2_tagged(V2_SUITE_SIGN, b_sub(box_pub, V2_TAG, box_pub.n)));
    with_key(r, "the sign key under the sealing suite's tag",
             v2_tagged(V2_SUITE_SEAL, raw));
    with_key(r, "the version byte of the key's tag is 01",
             b_flip(pub, 0, 0x03));
    with_key(r, "the key has lost its last byte", b_sub(pub, 0, pub.n - 1));
    with_key(r, "the key has one more byte, 00", b_cat(2, pub, b_new(1)));
    with_key(r, "the key has no tag: 1,952 bytes", raw);
}

void emit_sign(writer *w) {
    refusals r = {w, signed_case("sign-short")};
    w_begin(w, "sign", '[');
    for (int i = 0; i < CASES; i++)
        emit_signing(w, signed_case(cases[i].name));
    w_end(w);
    w_begin(w, "verify_refused", '[');
    refuse_inputs(&r);
    refuse_signatures(&r);
    refuse_keys(&r);
    r.base = signed_case("sign-context-255");
    bytes context = b_of(r.base->context.p, r.base->context.n);
    context.p[context.n - 1] ^= 0x01;
    with_context(&r, "the 255-byte context differs in its last character",
                 context);
    w_end(w);
}
