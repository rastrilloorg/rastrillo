#include "v2.h"

#include <string.h>

#include "json.h"

/* A domain label with the 0x00 that ends it. */
static bytes label(const char *text) { return b_of(text, strlen(text) + 1); }

bytes v2_tagged(uint8_t suite, bytes body) {
    uint8_t tag[V2_TAG] = {V2_VERSION, suite};
    return b_cat(2, b_of(tag, V2_TAG), body);
}

static int has_tag(bytes b, uint8_t suite) {
    return b.n >= V2_TAG && b.p[0] == V2_VERSION && b.p[1] == suite;
}

/* 1 to 255 bytes, each printable ASCII without the space: the rule an
 * ML-DSA context and a sealing context share (spec 1.4). */
int v2_context_valid(bytes context) {
    if (context.n < 1 || context.n > 255)
        return 0;
    for (size_t i = 0; i < context.n; i++)
        if (context.p[i] < 0x21 || context.p[i] > 0x7e)
            return 0;
    return 1;
}

int v2_box_public_valid(bytes pub) {
    return pub.n == V2_BOX_PUBLIC && has_tag(pub, V2_SUITE_SEAL) &&
           hybrid_pub_valid(b_sub(pub, V2_TAG, pub.n));
}

/* FIPS 204 gives a public key no validity test beyond its length. */
int v2_sign_public_valid(bytes pub) {
    return pub.n == V2_SIGN_PUBLIC && has_tag(pub, V2_SUITE_SIGN);
}

bytes v2_key_id(bytes pub) {
    if (!v2_box_public_valid(pub) && !v2_sign_public_valid(pub))
        die("key id asked of %zu bytes that are not a v2 public key", pub.n);
    return digest("SHA256",
                  b_cat(2, label("rastrillo/crypto/v2/key-id"), pub));
}

/* The length prefixes make info and aad injective; the labels keep them
 * apart from each other and from anything else (spec 1.4). */
bytes v2_info(bytes context, bytes recipient_pub) {
    bytes id = v2_key_id(recipient_pub);
    return b_cat(5, label("rastrillo/crypto/v2/seal"),
                 b_be32((uint32_t)context.n), context,
                 b_be32((uint32_t)id.n), id);
}

bytes v2_aad(bytes enc, bytes caller_aad) {
    bytes header = v2_tagged(V2_SUITE_SEAL, b_new(0));
    return b_cat(7, label("rastrillo/crypto/v2/seal-aad"),
                 b_be32((uint32_t)header.n), header,
                 b_be32((uint32_t)enc.n), enc,
                 b_be32((uint32_t)caller_aad.n), caller_aad);
}

static hpke_context schedule(bytes shared_secret, bytes info) {
    return hpke_schedule(HYBRID_ID, &HKDF_SHA256, &AES256GCM, shared_secret,
                         info);
}

const char *v2_error_name(v2_result result) {
    switch (result) {
    case V2_BAD_CONTEXT: return "context";
    case V2_BAD_AAD: return "aad";
    case V2_UNSUPPORTED: return "unsupported";
    case V2_TOO_LARGE: return "too_large";
    case V2_BAD_RECIPIENT: return "recipient";
    case V2_REFUSED: return "refused";
    case V2_OK: break;
    }
    die("no error is named for a result of %d", result);
}

v2_result v2_seal_refusal(bytes recipient_pub, bytes context,
                          size_t aad_length, size_t plaintext_length) {
    if (!v2_context_valid(context))
        return V2_BAD_CONTEXT;
    if (aad_length > V2_MAX_AAD)
        return V2_BAD_AAD;
    if (plaintext_length > V2_MAX_PLAINTEXT)
        return V2_TOO_LARGE;
    if (!v2_box_public_valid(recipient_pub))
        return V2_BAD_RECIPIENT;
    return V2_OK;
}

/* One message per context, so the sequence number is always 0 and the
 * nonce is HPKE's base_nonce. */
static v2_envelope seal_envelope(bytes recipient_pub, bytes context,
                                 bytes caller_aad, bytes plaintext,
                                 bytes ikme) {
    v2_envelope out;
    hybrid_secret kem =
        hybrid_encap(b_sub(recipient_pub, V2_TAG, recipient_pub.n), ikme);
    out.enc = kem.enc;
    out.shared_secret = kem.shared_secret;
    out.info = v2_info(context, recipient_pub);
    out.aead_aad = v2_aad(out.enc, caller_aad);
    hpke_context ctx = schedule(out.shared_secret, out.info);
    out.key = ctx.key;
    out.base_nonce = ctx.base_nonce;
    out.ciphertext = hpke_seal(&ctx, 0, out.aead_aad, plaintext);
    out.sealed = b_cat(2, v2_tagged(V2_SUITE_SEAL, out.enc), out.ciphertext);
    return out;
}

v2_envelope v2_seal(bytes recipient_pub, bytes context, bytes caller_aad,
                    bytes plaintext, bytes ikme) {
    if (v2_seal_refusal(recipient_pub, context, caller_aad.n, plaintext.n) !=
        V2_OK)
        die("v2_seal: an input the spec refuses");
    return seal_envelope(recipient_pub, context, caller_aad, plaintext, ikme);
}

v2_envelope v2_seal_over_ceiling(bytes recipient_pub, bytes context,
                                 bytes caller_aad, bytes plaintext,
                                 bytes ikme) {
    if (v2_seal_refusal(recipient_pub, context, caller_aad.n, plaintext.n) !=
            V2_TOO_LARGE ||
        v2_seal_refusal(recipient_pub, context, caller_aad.n, 0) != V2_OK)
        die("v2_seal_over_ceiling: not refused for its length alone");
    return seal_envelope(recipient_pub, context, caller_aad, plaintext, ikme);
}

/* Opening, in the order the Go package settled (spec, "S3 as built").
 * The caller's own mistakes come first, the context's form and then
 * the AAD's length. Fewer than two bytes hold no tag to call
 * unsupported. The tag is read before either length, and both lengths
 * before any work with the key: steps 3 to 6 of spec 1.5 follow. */
static v2_result open_envelope(const hybrid_key *key, bytes context,
                               bytes caller_aad, bytes sealed,
                               bytes *plaintext, int ceiling) {
    hybrid_secret kem;
    if (!v2_context_valid(context))
        return V2_BAD_CONTEXT;
    if (caller_aad.n > V2_MAX_AAD)
        return V2_BAD_AAD;
    if (sealed.n < V2_TAG)
        return V2_REFUSED;
    if (!has_tag(sealed, V2_SUITE_SEAL))
        return V2_UNSUPPORTED;
    if (sealed.n < V2_SEAL_OVERHEAD)
        return V2_REFUSED;
    if (ceiling && sealed.n > V2_SEAL_OVERHEAD + V2_MAX_PLAINTEXT)
        return V2_TOO_LARGE;
    bytes enc = b_sub(sealed, V2_TAG, V2_TAG + HYBRID_ENC);
    if (!hybrid_decap(key, enc, &kem))
        return V2_REFUSED;
    bytes info = v2_info(context, v2_tagged(V2_SUITE_SEAL, key->pub));
    hpke_context ctx = schedule(kem.shared_secret, info);
    bytes ciphertext = b_sub(sealed, V2_TAG + HYBRID_ENC, sealed.n);
    if (!hpke_open(&ctx, 0, v2_aad(enc, caller_aad), ciphertext, plaintext))
        return V2_REFUSED;
    return V2_OK;
}

v2_result v2_open(const hybrid_key *key, bytes context, bytes caller_aad,
                  bytes sealed, bytes *plaintext) {
    return open_envelope(key, context, caller_aad, sealed, plaintext, 1);
}

v2_result v2_open_over_ceiling(const hybrid_key *key, bytes context,
                               bytes caller_aad, bytes sealed,
                               bytes *plaintext) {
    return open_envelope(key, context, caller_aad, sealed, plaintext, 0);
}

bytes v2_sign(bytes sign_sk, bytes context, bytes message) {
    if (!v2_context_valid(context))
        die("v2_sign: a context the spec refuses");
    return v2_tagged(V2_SUITE_SIGN, mldsa_sign(sign_sk, context, message));
}

/* The key's tag chooses the algorithm, and the signature's tag must
 * equal it; lengths are exact (spec 2). */
int v2_verify(bytes sign_pub, bytes context, bytes message, bytes signature) {
    if (!v2_sign_public_valid(sign_pub) || !v2_context_valid(context) ||
        signature.n != V2_SIGNATURE || !has_tag(signature, V2_SUITE_SIGN))
        return 0;
    return mldsa_verify(b_sub(sign_pub, V2_TAG, sign_pub.n), context, message,
                        b_sub(signature, V2_TAG, signature.n));
}

/* A seed in a keypair document: 64 hex digits, none in upper case. */
static int seed_hex(const uint8_t *text, size_t length, bytes *seed) {
    if (length != 2 * HYBRID_SEED)
        return 0;
    for (size_t i = 0; i < length; i++)
        if ((text[i] < '0' || text[i] > '9') &&
            (text[i] < 'a' || text[i] > 'f'))
            return 0;
    *seed = b_hex(xprintf("%.*s", (int)length, (const char *)text), "a seed");
    return 1;
}

/* The three fixed pieces of a stored keypair, around its two seeds. */
static const char KEYPAIR_HEAD[] = "{\"v\":2,\"sign_seed\":\"";
static const char KEYPAIR_MID[] = "\",\"box_seed\":\"";
static const char KEYPAIR_TAIL[] = "\"}";

static int piece(bytes document, size_t at, const char *text) {
    return memcmp(document.p + at, text, strlen(text)) == 0;
}

/* A stored keypair has one spelling, so this compares bytes and reads
 * no JSON: no reader's view of white space, of the members' order or
 * case, of a number or of an escape comes between a file and a key. */
int v2_keypair_valid(bytes document, bytes *sign_seed, bytes *box_seed) {
    size_t hex = 2 * HYBRID_SEED, sign_at = strlen(KEYPAIR_HEAD);
    size_t mid_at = sign_at + hex, box_at = mid_at + strlen(KEYPAIR_MID);
    size_t tail_at = box_at + hex;
    if (document.n != tail_at + strlen(KEYPAIR_TAIL) ||
        !piece(document, 0, KEYPAIR_HEAD) ||
        !piece(document, mid_at, KEYPAIR_MID) ||
        !piece(document, tail_at, KEYPAIR_TAIL))
        return 0;
    return seed_hex(document.p + sign_at, hex, sign_seed) &&
           seed_hex(document.p + box_at, hex, box_seed);
}

static int seed_value(const jval *v, bytes *seed) {
    return v != NULL && v->type == J_STRING &&
           seed_hex((const uint8_t *)v->string, strlen(v->string), seed);
}

/* fold spells a member's name as Go's encoding/json compares names:
 * without case, and with the two letters outside ASCII that fold into
 * it, the long s (U+017F) and the Kelvin sign (U+212A). */
static const char *fold(const char *name) {
    char *out = xalloc(strlen(name) + 1);
    size_t n = 0;
    for (const uint8_t *c = (const uint8_t *)name; *c != 0; c++) {
        if (c[0] == 0xc5 && c[1] == 0xbf) {
            out[n++] = 's';
            c += 1;
        } else if (c[0] == 0xe2 && c[1] == 0x84 && c[2] == 0xaa) {
            out[n++] = 'k';
            c += 2;
        } else {
            out[n++] = (char)(*c >= 'A' && *c <= 'Z' ? *c - 'A' + 'a' : *c);
        }
    }
    return out;
}

/* Spec section 3 accepts {"v":2,"sign_seed":"...","box_seed":"..."} and
 * refuses unknown members, members given twice "at any case folding
 * encoding/json would merge", upper-case hex, other lengths and any v
 * but 2. As first written it did not say whether white space, another
 * order of the members or a lone member spelt in another case is
 * refused, so all three are let through here, with whatever else this
 * program's reader of JSON takes: that is the loosest reading. */
int v2_keypair_loose(bytes document, bytes *sign_seed, bytes *box_seed) {
    static const char *const names[] = {"v", "sign_seed", "box_seed"};
    const jval *doc = json_try_parse(document);
    const jval *member[3] = {NULL, NULL, NULL};
    if (doc == NULL || doc->type != J_OBJECT)
        return 0;
    for (size_t i = 0; i < doc->count; i++) {
        const char *name = fold(doc->keys[i]);
        int which = -1;
        for (int k = 0; k < 3; k++)
            if (strcmp(name, names[k]) == 0)
                which = k;
        if (which < 0 || member[which] != NULL)
            return 0;
        member[which] = doc->items[i];
    }
    return member[0] != NULL && member[0]->type == J_NUMBER &&
           member[0]->number == 2 && seed_value(member[1], sign_seed) &&
           seed_value(member[2], box_seed);
}
