#include "v2.h"

#include <string.h>

#include "json.h"

enum { MAX_AAD = 65536, MAX_PLAINTEXT = 16 * 1024 * 1024 };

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

/* One message per context, so the sequence number is always 0 and the
 * nonce is HPKE's base_nonce. */
v2_envelope v2_seal(bytes recipient_pub, bytes context, bytes caller_aad,
                    bytes plaintext, bytes ikme) {
    v2_envelope out;
    if (!v2_box_public_valid(recipient_pub) || !v2_context_valid(context) ||
        caller_aad.n > MAX_AAD || plaintext.n > MAX_PLAINTEXT)
        die("v2_seal: an input the spec refuses");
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

/* The six steps of spec 1.5, in its order. */
v2_result v2_open(const hybrid_key *key, bytes context, bytes caller_aad,
                  bytes sealed, bytes *plaintext) {
    hybrid_secret kem;
    if (!has_tag(sealed, V2_SUITE_SEAL))
        return V2_UNSUPPORTED;
    if (sealed.n < V2_SEAL_OVERHEAD || !v2_context_valid(context) ||
        caller_aad.n > MAX_AAD)
        return V2_REFUSED;
    bytes enc = b_sub(sealed, V2_TAG, V2_TAG + HYBRID_ENC);
    if (!hybrid_decap(key, enc, &kem))
        return V2_REFUSED;
    bytes info = v2_info(context, v2_tagged(V2_SUITE_SEAL, key->pub));
    hpke_context ctx = schedule(kem.shared_secret, info);
    bytes ciphertext = b_sub(sealed, V2_TAG + HYBRID_ENC, sealed.n);
    if (!hpke_open(&ctx, 0, v2_aad(enc, caller_aad), ciphertext, plaintext))
        return V2_REFUSED;
    return V2_OPENED;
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
static int seed_value(const jval *v, bytes *seed) {
    if (v == NULL || v->type != J_STRING ||
        strlen(v->string) != 2 * HYBRID_SEED)
        return 0;
    for (const char *c = v->string; *c != 0; c++)
        if ((*c < '0' || *c > '9') && (*c < 'a' || *c > 'f'))
            return 0;
    *seed = b_hex(v->string, "a seed");
    return 1;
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
 * but 2. It does not say whether whitespace, another order of the
 * members or a lone member spelt in another case is refused, so all
 * three are let through here: that is the loosest reading, and what it
 * refuses every reading refuses. */
int v2_keypair_valid(const char *document, bytes *sign_seed,
                     bytes *box_seed) {
    static const char *const names[] = {"v", "sign_seed", "box_seed"};
    const jval *doc = json_try_parse(b_str(document));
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
