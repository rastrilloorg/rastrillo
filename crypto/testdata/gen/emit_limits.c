/* The sections about size and order: sealing and opening at each limit
 * of spec 1.4, and inputs wrong in more than one way, which fix the
 * order sealing and opening refuse in (spec, "S3 as built"). Some of
 * these values are 16 MiB long. Every other value in the file is
 * carried whole, so that no twin builds one of its own and passes
 * because it built it wrong; these are carried as a recipe with a
 * length and a SHA-256 ("large"), and a twin that builds one wrong
 * finds out from the hash. */
#include "emit.h"

#include <string.h>

/* How a large value is made is one of three things: a fixture, an
 * envelope sealed here over another large value, or another large
 * value under another tag. */
typedef struct {
    const char *name;
    bytes value;
    const char *fixture;
    const v2_envelope *env;
    const char *plaintext;
    const char *of, *tag;
} large_value;

enum { MAX_LARGE = 8 };
static large_value larges[MAX_LARGE];
static size_t large_count;

static const large_value *large(const char *name) {
    for (size_t i = 0; i < large_count; i++)
        if (strcmp(larges[i].name, name) == 0)
            return &larges[i];
    die("no large value is called %s", name);
}

static large_value *new_large(const char *name, bytes value) {
    if (large_count == MAX_LARGE)
        die("more than %d large values", MAX_LARGE);
    large_value *v = &larges[large_count++];
    v->name = name;
    v->value = value;
    return v;
}

static void large_fixture(const char *name, const char *label,
                          size_t length) {
    new_large(name, fixture(label, length))->fixture = label;
}

/* The recipe is followed here as a twin follows it, from the key, the
 * nonce and the AEAD's associated data, and must give the envelope the
 * KEM gave: a recipe that only this program's sealing could reproduce
 * would hold no twin to anything. */
static void large_sealed(const char *name, const v2_envelope *env,
                         const char *plaintext) {
    bytes built = b_cat(2, v2_tagged(V2_SUITE_SEAL, env->enc),
                        aead_seal("AES-256-GCM", env->key, env->base_nonce,
                                  env->aead_aad, large(plaintext)->value));
    if (!b_eq(built, env->sealed))
        die("large %s: its recipe does not build the envelope", name);
    large_value *v = new_large(name, built);
    v->env = env;
    v->plaintext = plaintext;
}

static void large_retagged(const char *name, const char *of,
                           const char *tag) {
    large_value *v = new_large(
        name, b_splice(large(of)->value, 0, V2_TAG, b_hex(tag, "a tag")));
    v->of = of;
    v->tag = tag;
}

/* A value a case is given: whole, as hex, or by its name in "large". */
typedef struct {
    bytes value;
    const char *large;
} input_value;

/* Nothing a case carries whole is long: 4 KiB is a public key or a
 * short envelope, with room. */
static input_value whole(bytes value) {
    input_value v = {value, NULL};
    if (value.n > 4096)
        die("a value of %zu bytes is carried whole", value.n);
    return v;
}

static input_value named(const char *name) {
    input_value v = {large(name)->value, name};
    return v;
}

static void w_input(writer *w, const char *key, input_value v) {
    if (v.large == NULL)
        w_hex(w, key, v.value);
    else
        w_text(w, xprintf("%s_large", key), v.large);
}

/* An envelope sealed at a limit, or one byte over the ceiling. */
typedef struct {
    const char *name, *why;
    const box_key *to;
    bytes context, ikm_e;
    input_value aad, plaintext, sealed;
    v2_envelope env;
} limit_case;

static limit_case aad_limit, ceiling, over_ceiling;

static void make_limit(limit_case *c, const char *name, const char *why,
                       input_value aad, input_value plaintext) {
    c->name = name;
    c->why = why;
    c->to = box("box-a");
    c->context = b_str(SEAL_CONTEXT);
    c->ikm_e = fixture(xprintf("%s/ikm_e", name), HYBRID_IKME);
    c->aad = aad;
    c->plaintext = plaintext;
    if (plaintext.value.n > V2_MAX_PLAINTEXT)
        c->env = v2_seal_over_ceiling(c->to->pub, c->context, aad.value,
                                      plaintext.value, c->ikm_e);
    else
        c->env = v2_seal(c->to->pub, c->context, aad.value, plaintext.value,
                         c->ikm_e);
}

/* Whether v2_open, or v2_open with no ceiling, opens a limit case to
 * its plaintext under the context and AAD it was sealed with. */
static int opens_to_plaintext(const limit_case *c, int with_ceiling,
                              v2_result *result) {
    bytes back = b_new(0);
    *result = with_ceiling
                  ? v2_open(&c->to->key, c->context, c->aad.value,
                            c->env.sealed, &back)
                  : v2_open_over_ceiling(&c->to->key, c->context,
                                         c->aad.value, c->env.sealed, &back);
    return *result == V2_OK && b_eq(back, c->plaintext.value);
}

/* The labels follow the file's rule, case/member. The AAD one byte
 * over the limit is the AAD at the limit and one byte more, and so
 * shares its label. */
static void make_limits(void) {
    v2_result result;
    large_fixture("aad-limit", "seal-aad-limit/aad", V2_MAX_AAD);
    large_fixture("aad-over-limit", "seal-aad-limit/aad", V2_MAX_AAD + 1);
    large_fixture("plaintext-ceiling", "seal-ceiling/plaintext",
                  V2_MAX_PLAINTEXT);
    large_fixture("plaintext-over-ceiling", "seal-over-ceiling/plaintext",
                  V2_MAX_PLAINTEXT + 1);

    make_limit(&aad_limit, "seal-aad-limit",
               "an AAD of 65,536 bytes, the most there may be",
               named("aad-limit"),
               whole(fixture("seal-aad-limit/plaintext", 32)));
    aad_limit.sealed = whole(aad_limit.env.sealed);
    if (!opens_to_plaintext(&aad_limit, 1, &result))
        die("seal-aad-limit does not open to its plaintext");

    make_limit(&ceiling, "seal-ceiling",
               "a plaintext of 16 MiB, 16,777,216 bytes, the most an "
               "envelope may hold",
               whole(fixture("seal-ceiling/aad", 24)),
               named("plaintext-ceiling"));
    large_sealed("sealed-ceiling", &ceiling.env, "plaintext-ceiling");
    ceiling.sealed = named("sealed-ceiling");
    if (!opens_to_plaintext(&ceiling, 1, &result) ||
        ceiling.env.sealed.n != V2_SEAL_OVERHEAD + V2_MAX_PLAINTEXT)
        die("seal-ceiling does not open to its plaintext");

    /* Nothing is wrong with this envelope but its length: it opens
     * when the ceiling is not looked at, and with it is too large. */
    make_limit(&over_ceiling, "seal-over-ceiling", "",
               whole(fixture("seal-over-ceiling/aad", 24)),
               named("plaintext-over-ceiling"));
    large_sealed("sealed-over-ceiling", &over_ceiling.env,
                 "plaintext-over-ceiling");
    over_ceiling.sealed = named("sealed-over-ceiling");
    if (!opens_to_plaintext(&over_ceiling, 0, &result))
        die("seal-over-ceiling is not a valid envelope");
    if (opens_to_plaintext(&over_ceiling, 1, &result) ||
        result != V2_TOO_LARGE)
        die("seal-over-ceiling is not refused as too large");
    large_retagged("sealed-over-ceiling-tag-0301", "sealed-over-ceiling",
                   "0301");
}

static void emit_large(writer *w) {
    w_begin(w, "large", '[');
    for (size_t i = 0; i < large_count; i++) {
        const large_value *v = &larges[i];
        w_begin(w, NULL, '{');
        w_text(w, "name", v->name);
        w_int(w, "length", (long)v->value.n);
        w_hex(w, "sha256", digest("SHA256", v->value));
        if (v->fixture != NULL) {
            w_text(w, "fixture", v->fixture);
        } else if (v->env != NULL) {
            w_begin(w, "sealed", '{');
            w_hex(w, "enc", v->env->enc);
            w_hex(w, "key", v->env->key);
            w_hex(w, "base_nonce", v->env->base_nonce);
            w_hex(w, "aead_aad", v->env->aead_aad);
            w_text(w, "plaintext", v->plaintext);
            w_end(w);
        } else {
            w_begin(w, "retagged", '{');
            w_text(w, "of", v->of);
            w_text(w, "tag", v->tag);
            w_end(w);
        }
        w_end(w);
    }
    w_end(w);
}

/* A limit case has what a seal case has. Where its AAD is large, so is
 * the AEAD's associated data, which holds it, and that is left out. */
static void emit_limit(writer *w, const limit_case *c) {
    w_begin(w, NULL, '{');
    w_text(w, "name", c->name);
    w_text(w, "why", c->why);
    w_text(w, "recipient", c->to->name);
    w_bytes_text(w, "context", c->context);
    w_input(w, "aad", c->aad);
    w_input(w, "plaintext", c->plaintext);
    w_hex(w, "ikm_e", c->ikm_e);
    w_hex(w, "enc", c->env.enc);
    w_hex(w, "shared_secret", c->env.shared_secret);
    w_hex(w, "info", c->env.info);
    if (c->aad.large == NULL)
        w_hex(w, "aead_aad", c->env.aead_aad);
    w_hex(w, "key", c->env.key);
    w_hex(w, "base_nonce", c->env.base_nonce);
    w_input(w, "sealed", c->sealed);
    w_end(w);
}

/* The ways an input can be wrong before any key is used. A case names
 * the ones it means to have, and must have exactly those: a case that
 * was built with one fault fewer than its "why" says would still be
 * refused, and would show less than it claims about the order. */
enum {
    BAD_CONTEXT = 1 << 0,
    LONG_AAD = 1 << 1,
    LONG_PLAINTEXT = 1 << 2,
    NOT_A_BOX_KEY = 1 << 3,
    NO_TAG = 1 << 4,    /* fewer than two bytes */
    OTHER_TAG = 1 << 5, /* two bytes that are not 02 01 */
    TOO_SHORT = 1 << 6, /* a tag, and less than the shortest envelope */
    TOO_LONG = 1 << 7   /* more than the longest envelope */
};

/* first is the refusal the earliest of these faults gets, in the order
 * v2_seal_refusal and v2_open make their checks, written out a second
 * time; V2_OK where there is no fault. */
static v2_result first(unsigned faults) {
    static const struct {
        unsigned fault;
        v2_result result;
    } order[] = {
        {BAD_CONTEXT, V2_BAD_CONTEXT}, {LONG_AAD, V2_BAD_AAD},
        {LONG_PLAINTEXT, V2_TOO_LARGE}, {NOT_A_BOX_KEY, V2_BAD_RECIPIENT},
        {NO_TAG, V2_REFUSED},           {OTHER_TAG, V2_UNSUPPORTED},
        {TOO_SHORT, V2_REFUSED},        {TOO_LONG, V2_TOO_LARGE},
    };
    for (size_t i = 0; i < sizeof order / sizeof *order; i++)
        if (faults & order[i].fault)
            return order[i].result;
    return V2_OK;
}

static unsigned faults_of_inputs(bytes context, bytes aad) {
    return (v2_context_valid(context) ? 0 : BAD_CONTEXT) |
           (aad.n > V2_MAX_AAD ? LONG_AAD : 0);
}

static void seal_refused(writer *w, const char *why, bytes pub,
                         const char *context, input_value aad,
                         input_value plaintext, unsigned faults) {
    unsigned found =
        faults_of_inputs(b_str(context), aad.value) |
        (plaintext.value.n > V2_MAX_PLAINTEXT ? LONG_PLAINTEXT : 0) |
        (v2_box_public_valid(pub) ? 0 : NOT_A_BOX_KEY);
    v2_result got = v2_seal_refusal(pub, b_str(context), aad.value.n,
                                    plaintext.value.n);
    if (found != faults || faults == 0 || got != first(faults))
        die("refusal_order seal \"%s\": faults %x and answer %d here", why,
            found, got);
    w_begin(w, NULL, '{');
    w_text(w, "why", why);
    w_hex(w, "public", pub);
    w_text(w, "context", context);
    w_input(w, "aad", aad);
    w_input(w, "plaintext", plaintext);
    w_text(w, "error", v2_error_name(got));
    w_end(w);
}

static void order_of_sealing(writer *w) {
    sealed_case key = sealed_envelope("seal-key");
    bytes box_pub = box("box-a")->pub, sign_pub = signer("sign-a")->pub;
    input_value aad = whole(key.aad), plaintext = whole(key.plaintext);
    input_value long_aad = named("aad-over-limit");
    input_value long_plaintext = named("plaintext-over-ceiling");
    w_begin(w, "seal", '[');
    seal_refused(w,
                 "a context with a space, an AAD of 65,537 bytes, a "
                 "plaintext of 16 MiB and one byte, and a sign key where "
                 "the recipient's box key goes",
                 sign_pub, "example grant", long_aad, long_plaintext,
                 BAD_CONTEXT | LONG_AAD | LONG_PLAINTEXT | NOT_A_BOX_KEY);
    seal_refused(w,
                 "an AAD of 65,537 bytes, a plaintext of 16 MiB and one "
                 "byte, and a sign key where the recipient's box key goes",
                 sign_pub, SEAL_CONTEXT, long_aad, long_plaintext,
                 LONG_AAD | LONG_PLAINTEXT | NOT_A_BOX_KEY);
    seal_refused(w,
                 "a plaintext of 16 MiB and one byte, and a sign key where "
                 "the recipient's box key goes",
                 sign_pub, SEAL_CONTEXT, aad, long_plaintext,
                 LONG_PLAINTEXT | NOT_A_BOX_KEY);
    seal_refused(w,
                 "a sign key where the recipient's box key goes, and "
                 "nothing else wrong",
                 sign_pub, SEAL_CONTEXT, aad, plaintext, NOT_A_BOX_KEY);
    seal_refused(w, "an empty context, and nothing else wrong", box_pub, "",
                 aad, plaintext, BAD_CONTEXT);
    seal_refused(w, "an AAD of 65,537 bytes, and nothing else wrong", box_pub,
                 SEAL_CONTEXT, long_aad, plaintext, LONG_AAD);
    seal_refused(w,
                 "a plaintext of 16 MiB and one byte, and nothing else wrong",
                 box_pub, SEAL_CONTEXT, aad, long_plaintext, LONG_PLAINTEXT);
    w_end(w);
}

/* open_refused writes one case of opening. With no fault from the list
 * above, the envelope has the shape of one and the answer is v2_open's
 * own, which has to be a refusal. */
static void open_refused(writer *w, const char *why, const box_key *opener,
                         const char *context, input_value aad,
                         input_value sealed, unsigned faults) {
    bytes envelope = sealed.value, plaintext;
    unsigned found = faults_of_inputs(b_str(context), aad.value);
    if (envelope.n < V2_TAG)
        found |= NO_TAG;
    else if (envelope.p[0] != V2_VERSION || envelope.p[1] != V2_SUITE_SEAL)
        found |= OTHER_TAG;
    if (envelope.n >= V2_TAG && envelope.n < V2_SEAL_OVERHEAD)
        found |= TOO_SHORT;
    if (envelope.n > V2_SEAL_OVERHEAD + V2_MAX_PLAINTEXT)
        found |= TOO_LONG;
    v2_result got = v2_open(&opener->key, b_str(context), aad.value, envelope,
                            &plaintext);
    if (found != faults || got == V2_OK ||
        (faults != 0 && got != first(faults)))
        die("refusal_order open \"%s\": faults %x and answer %d here", why,
            found, got);
    w_begin(w, NULL, '{');
    w_text(w, "why", why);
    w_text(w, "recipient", opener->name);
    w_text(w, "context", context);
    w_input(w, "aad", aad);
    w_input(w, "sealed", sealed);
    w_text(w, "error", v2_error_name(got));
    w_end(w);
}

/* The envelope over the ceiling: valid, then under a context it was
 * not sealed with, then under another tag. */
static void order_over_the_ceiling(writer *w, input_value long_aad) {
    const limit_case *c = &over_ceiling;
    const box_key *to = c->to;
    bytes back;
    open_refused(w,
                 "an envelope that holds 16 MiB and one byte, sealed as "
                 "every other envelope here is: nothing but its length is "
                 "wrong, and an open with no ceiling returns the plaintext",
                 to, SEAL_CONTEXT, c->aad, c->sealed, TOO_LONG);
    if (v2_open_over_ceiling(&to->key, b_str("example/grant/v3"),
                             c->aad.value, c->env.sealed, &back) != V2_REFUSED)
        die("the envelope over the ceiling opens under another context");
    open_refused(w,
                 "that envelope under a context it was not sealed with: too "
                 "large all the same, because its length is refused before "
                 "the key is used",
                 to, "example/grant/v3", c->aad, c->sealed, TOO_LONG);
    open_refused(w,
                 "that envelope with another tag, 03 01: unsupported, "
                 "because the tag is read before the length",
                 to, SEAL_CONTEXT, c->aad,
                 named("sealed-over-ceiling-tag-0301"), OTHER_TAG | TOO_LONG);
    open_refused(w, "an empty context, and that envelope", to, "", c->aad,
                 c->sealed, BAD_CONTEXT | TOO_LONG);
    open_refused(w, "an AAD of 65,537 bytes, and that envelope", to,
                 SEAL_CONTEXT, long_aad, c->sealed, LONG_AAD | TOO_LONG);
}

static void order_of_opening(writer *w) {
    sealed_case key = sealed_envelope("seal-key");
    sealed_case empty = sealed_envelope("seal-empty");
    const box_key *to = key.to;
    bytes other_tag = b_hex("0301", "a tag"), none = b_new(0);
    bytes retagged = b_splice(key.sealed, 0, V2_TAG, other_tag);
    bytes short_retagged = b_splice(
        b_sub(empty.sealed, 0, empty.sealed.n - 1), 0, V2_TAG, other_tag);
    input_value aad = whole(key.aad), long_aad = named("aad-over-limit");
    w_begin(w, "open", '[');
    order_over_the_ceiling(w, long_aad);
    open_refused(w,
                 "a context with a space, an AAD of 65,537 bytes and no "
                 "envelope at all",
                 to, "example grant", long_aad, whole(none),
                 BAD_CONTEXT | LONG_AAD | NO_TAG);
    open_refused(w,
                 "a context with a space, and seal-key's envelope with "
                 "another tag, 03 01",
                 to, "example grant", aad, whole(retagged),
                 BAD_CONTEXT | OTHER_TAG);
    open_refused(w, "an AAD of 65,537 bytes and no envelope at all", to,
                 SEAL_CONTEXT, long_aad, whole(none), LONG_AAD | NO_TAG);
    open_refused(w, "an AAD of 65,537 bytes and one byte of envelope, 02", to,
                 SEAL_CONTEXT, long_aad, whole(b_sub(key.sealed, 0, 1)),
                 LONG_AAD | NO_TAG);
    open_refused(w,
                 "an AAD of 65,537 bytes, and seal-key's envelope with "
                 "another tag, 03 01",
                 to, SEAL_CONTEXT, long_aad, whole(retagged),
                 LONG_AAD | OTHER_TAG);
    open_refused(w,
                 "seal-aad-limit's envelope with an AAD of 65,537 bytes: "
                 "the AAD it was sealed with and one byte more",
                 to, SEAL_CONTEXT, long_aad, aad_limit.sealed, LONG_AAD);
    open_refused(w,
                 "another tag, 03 01, and nothing after it: unsupported, "
                 "though it is too short to be an envelope as well",
                 to, SEAL_CONTEXT, aad, whole(other_tag),
                 OTHER_TAG | TOO_SHORT);
    open_refused(w,
                 "the signature suite's tag, 02 02, and nothing after it: "
                 "unsupported for its second byte, before its length is "
                 "looked at",
                 to, SEAL_CONTEXT, aad, whole(b_hex("0202", "a tag")),
                 OTHER_TAG | TOO_SHORT);
    open_refused(w,
                 "another tag, 03 01, on seal-empty's envelope with its "
                 "last byte missing, one byte under the shortest",
                 empty.to, SEAL_CONTEXT, whole(empty.aad),
                 whole(short_retagged), OTHER_TAG | TOO_SHORT);
    open_refused(w,
                 "seal-key's envelope with another recipient's key, a "
                 "context it was not sealed with and a bit flipped in its "
                 "AAD: one refusal, which does not say which",
                 box("box-b"), "example/grant/v3",
                 whole(b_flip(key.aad, 0, 0x01)), whole(key.sealed), 0);
    w_end(w);
}

void emit_limits(writer *w) {
    make_limits();
    emit_large(w);
    w_begin(w, "limits", '[');
    emit_limit(w, &aad_limit);
    emit_limit(w, &ceiling);
    w_end(w);
    w_begin(w, "refusal_order", '{');
    order_of_sealing(w);
    order_of_opening(w);
    w_end(w);
}
