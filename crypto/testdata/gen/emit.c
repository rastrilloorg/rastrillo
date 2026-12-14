/* The head of golden-v2.json: what it is, what it was checked against,
 * and the keys every later section refers to by name. */
#include "emit.h"

#include <string.h>

#include "inputs.h"

const char SEAL_CONTEXT[] = "example/grant/v2";
const char SIGN_CONTEXT[] = "example/login/v2";

bytes fixture(const char *label, size_t length) {
    return xof("SHAKE256",
               b_cat(2, b_str("rastrillo/crypto/v2/vectors/"), b_str(label)),
               length);
}

/* Every byte from 0x21 to 0x7e is in it, the quote and the backslash
 * among them, so a twin that mangles one of them cannot pass. */
bytes long_context(void) {
    bytes out = b_cat(2, b_str("example/long/"), b_new(255 - 13));
    for (size_t i = 13; i < out.n; i++)
        out.p[i] = (uint8_t)(0x21 + (i - 13) % (0x7e - 0x21 + 1));
    return out;
}

enum { KEYS = 3 };
static const char *const box_names[KEYS] = {"box-a", "box-b", "box-c"};
static const char *const sign_names[KEYS] = {"sign-a", "sign-b", "sign-c"};
static box_key boxes[KEYS];
static sign_key signers[KEYS];

static void make_keys(void) {
    if (boxes[0].name != NULL)
        return;
    for (int i = 0; i < KEYS; i++) {
        box_key *b = &boxes[i];
        b->name = box_names[i];
        b->seed = fixture(xprintf("%s/seed", b->name), HYBRID_SEED);
        b->key = hybrid_from_seed(b->seed);
        b->pub = v2_tagged(V2_SUITE_SEAL, b->key.pub);
        b->id = v2_key_id(b->pub);
        if (b->key.rejected != 0)
            die("%s: a fixture seed rejected a P-384 candidate", b->name);

        sign_key *s = &signers[i];
        s->name = sign_names[i];
        s->seed = fixture(xprintf("%s/seed", s->name), MLDSA_SEED);
        mldsa_keygen(s->seed, &s->pk, &s->sk);
        s->pub = v2_tagged(V2_SUITE_SIGN, s->pk);
        s->id = v2_key_id(s->pub);
    }
}

const box_key *box(const char *name) {
    make_keys();
    for (int i = 0; i < KEYS; i++)
        if (strcmp(boxes[i].name, name) == 0)
            return &boxes[i];
    die("no box key is called %s", name);
}

const sign_key *signer(const char *name) {
    make_keys();
    for (int i = 0; i < KEYS; i++)
        if (strcmp(signers[i].name, name) == 0)
            return &signers[i];
    die("no sign key is called %s", name);
}

/* What a twin does with each section, since JSON has no comments. */
static void emit_guide(writer *w) {
    w_begin(w, "sections", '{');
    w_text(w, "keys",
           "A seed gives its tagged public key and that key's id. "
           "mlkem_seed and p384_scalar are the first 64 bytes of "
           "SHAKE256(seed) and the 48 after them.");
    w_text(w, "keypair_json",
           "A stored keypair has one spelling: valid, the 164 bytes that "
           "marshalling the two named keys writes, which loads as them. A "
           "twin compares bytes and reads no JSON. No refused document may "
           "load, whether it is wrong under any reading of the format or is "
           "valid written another way: with white space, with its members "
           "in another order or case, or with the number 2 or a character "
           "written differently. A document's bytes are the UTF-8 of its "
           "json string.");
    w_text(w, "contexts_refused",
           "Sealing, opening and signing refuse each context, and "
           "verifying answers false.");
    w_text(w, "public_keys_accepted",
           "Each is a public key: it has the key id given, and sealing to "
           "it works.");
    w_text(w, "public_keys_refused",
           "None is a public key of either kind: it has no key id, nothing "
           "is sealed to it and nothing verifies under it.");
    w_text(w, "seal_refused",
           "Each is a public key of the wrong kind for a recipient: "
           "sealing to it is refused.");
    w_text(w, "seal",
           "sealed opens to plaintext with the recipient's seed, the "
           "context and aad. ikm_e is the encapsulation randomness: 32 "
           "bytes for ML-KEM-1024, then the ephemeral P-384 scalar. A twin "
           "that can inject it reproduces enc and sealed; every twin "
           "reproduces key and base_nonce from shared_secret and info.");
    w_text(w, "open_refused",
           "Opening with the recipient's seed, the context and aad fails. "
           "error is unsupported where sealed begins with two bytes that "
           "are not 02 01, and refused otherwise: no bytes, or one, are "
           "refused. base is the seal case it was made from.");
    w_text(w, "sign",
           "signature verifies under the key, with the context, over "
           "message. It is the deterministic signature of FIPS 204, rnd "
           "all zero, which a twin that can sign that way reproduces.");
    w_text(w, "verify_refused",
           "Verifying answers false. base is the sign case that was "
           "changed.");
    w_text(w, "kem",
           "MLKEM1024-P384 by itself, with no tags: seed gives public, "
           "ikm_e gives enc and shared_secret, and decapsulating enc gives "
           "shared_secret again. Each enc under decapsulate gives the other "
           "secret recorded there, or an error where error is true. A "
           "backend is admitted on these answers (spec 5.2).");
    w_text(w, "scalar_rejection",
           "Seed expansion with stream in the place of SHAKE256(seed): the "
           "first 64 bytes are the ML-KEM-1024 seed, and the scalar is the "
           "first 48-byte block after them in [1, n-1], rejected blocks "
           "counted in rejected. For twins that expand the seed "
           "themselves; Go's crypto/hpke takes no stream.");
    w_text(w, "large",
           "Values too long to carry whole. Each has its length and its "
           "SHA-256 here, and a twin builds it and checks both before "
           "using it. With fixture, it is fixture(that label, length). "
           "With sealed, it is 02 01 || enc || AES-256-GCM(key, base_nonce, "
           "aead_aad, the large value named by plaintext): ciphertext, "
           "then the tag, as in every envelope. With retagged, it is the "
           "large value named by of, with its first two bytes replaced by "
           "tag. A member whose name ends in _large holds the name of one "
           "of these, in the place of the member without that ending.");
    w_text(w, "limits",
           "Sealing and opening at each limit: an AAD of 65,536 bytes and "
           "a plaintext of 16 MiB are the most there may be, and both "
           "work. As in seal, sealed opens to plaintext, a twin that can "
           "inject ikm_e reproduces enc and sealed, and every twin "
           "reproduces key and base_nonce. One byte more of either is "
           "refused, under refusal_order.");
    w_text(w, "refusal_order",
           "Inputs that are wrong in one way or in several, and the one "
           "error each must get: that of the first refusal that applies. "
           "Sealing refuses in this order: context, for a context that is "
           "not 1 to 255 bytes of printable ASCII with no space; aad, for "
           "an aad over 65,536 bytes; too_large, for a plaintext over 16 "
           "MiB; recipient, where public is not a box public key. Opening "
           "refuses in this order: context; aad; refused, for fewer than "
           "two bytes; unsupported, for two bytes that are not 02 01; "
           "refused, for an envelope under 1,683 bytes; too_large, for an "
           "envelope over 16 MiB and 1,683 bytes; and refused for "
           "everything else that does not open. A twin has an error of its "
           "own for each name. refused is one error, which never says "
           "whether the key, the context, the aad or the envelope was "
           "wrong. A twin that can be asked to open with no key at all "
           "refuses that before any of these; no case here holds it.");
    w_end(w);
}

static void emit_suites(writer *w) {
    w_begin(w, "suites", '{');
    w_begin(w, "seal", '{');
    w_text(w, "suite", "01");
    w_text(w, "hpke_mode", "base");
    w_text(w, "kem", "MLKEM1024-P384");
    w_text(w, "kem_id", "0051");
    w_text(w, "kdf", "HKDF-SHA256");
    w_text(w, "kdf_id", "0001");
    w_text(w, "aead", "AES-256-GCM");
    w_text(w, "aead_id", "0002");
    w_text(w, "sealed", "02 01 || enc (1665) || ciphertext (plaintext + 16)");
    w_text(w, "box_public_key",
           "02 01 || ML-KEM-1024 encapsulation key (1568) || P-384 point, "
           "uncompressed (97)");
    w_text(w, "key_id",
           "SHA-256(\"rastrillo/crypto/v2/key-id\" || 00 || tagged public "
           "key)");
    w_text(w, "info",
           "\"rastrillo/crypto/v2/seal\" || 00 || be32(len(context)) || "
           "context || be32(32) || key_id(recipient box public key)");
    w_text(w, "aead_aad",
           "\"rastrillo/crypto/v2/seal-aad\" || 00 || be32(2) || 02 01 || "
           "be32(1665) || enc || be32(len(aad)) || aad");
    w_end(w);
    w_begin(w, "sign", '{');
    w_text(w, "suite", "02");
    w_text(w, "algorithm", "ML-DSA-65, pure, the context as FIPS 204's ctx");
    w_text(w, "signature", "02 02 || signature (3309)");
    w_text(w, "sign_public_key", "02 02 || public key (1952)");
    w_end(w);
    w_end(w);
}

static void emit_input(writer *w, const input *in) {
    w_begin(w, NULL, '{');
    w_text(w, "file", in->name);
    w_text(w, "what", in->what);
    w_text(w, "revision", in->revision);
    w_text(w, "url", in->url);
    w_text(w, "sha256", in->sha256);
    if (in->reproduced != NULL) {
        w_text(w, "reproduced", in->reproduced);
        w_int(w, "values", checks_in(in->name));
    }
    w_end(w);
}

/* Both lists come from the pin table, and "values" from the run that
 * is writing the file: a file whose vectors were not recomputed just
 * now cannot be listed as reproduced. */
static void emit_checked(writer *w) {
    w_begin(w, "checked_against", '{');
    w_text(w, "generator", "crypto/testdata/gen, run by make golden-v2");
    w_text(w, "openssl", prim_version());
    w_begin(w, "drafts", '[');
    w_text(w, NULL, "draft-ietf-hpke-pq-05");
    w_text(w, NULL, "draft-irtf-cfrg-concrete-hybrid-kems-04");
    w_end(w);
    w_begin(w, "reproduced", '[');
    for (size_t i = 0; i < inputs_count; i++)
        if (inputs[i].reproduced != NULL) {
            if (checks_in(inputs[i].name) == 0)
                die("%s is pinned as reproduced and was not",
                    inputs[i].name);
            emit_input(w, &inputs[i]);
        }
    w_end(w);
    w_text(w, "pinned_note",
           "Not read by the generator beyond their hash: pinned here so "
           "that the tests of the JavaScript fallback fetch the same "
           "bytes.");
    w_begin(w, "pinned", '[');
    for (size_t i = 0; i < inputs_count; i++)
        if (inputs[i].reproduced == NULL)
            emit_input(w, &inputs[i]);
    w_end(w);
    w_end(w);
}

void emit_header(writer *w) {
    w_text(w, "about",
           "Golden vectors for rastrillo/crypto v2: sealing (suite 01) and "
           "signing (suite 02). Written by a C program over OpenSSL, only "
           "after it has recomputed every published vector listed under "
           "checked_against. These bytes define the two suites. Regenerate "
           "with make golden-v2; never edit by hand. Every byte string is "
           "lower-case hex; a context is text.");
    w_text(w, "version", "02");
    emit_guide(w);
    emit_suites(w);
    emit_checked(w);
    w_begin(w, "fixtures", '{');
    w_text(w, "rule",
           "fixture(label, n) is the first n bytes of "
           "SHAKE256(\"rastrillo/crypto/v2/vectors/\" || label). Every "
           "seed, ikm_e, aad, plaintext and message below is one. None is "
           "a real secret, and none may be used as one.");
    w_text(w, "labels",
           "The label is the name of the key or case, a slash, and the "
           "member: box-a/seed, seal-key/ikm_e, sign-64k/message. A "
           "scalar_rejection stream is <name>/stream with the P-384 "
           "candidates its why names written over it.");
    w_end(w);
}

static void emit_box_key(writer *w, const box_key *b) {
    w_begin(w, NULL, '{');
    w_text(w, "name", b->name);
    w_hex(w, "seed", b->seed);
    w_hex(w, "mlkem_seed", b->key.mlkem_seed);
    w_hex(w, "p384_scalar", b->key.scalar);
    w_hex(w, "public", b->pub);
    w_hex(w, "key_id", b->id);
    w_end(w);
}

static void emit_sign_key(writer *w, const sign_key *s) {
    w_begin(w, NULL, '{');
    w_text(w, "name", s->name);
    w_hex(w, "seed", s->seed);
    w_hex(w, "public", s->pub);
    w_hex(w, "key_id", s->id);
    w_end(w);
}

/* mlkem_seed and p384_scalar are the two halves of SHAKE256(seed): what
 * a twin that expands the seed itself should have before it makes the
 * public key. */
void emit_keys(writer *w) {
    make_keys();
    w_begin(w, "keys", '{');
    w_begin(w, "box", '[');
    for (int i = 0; i < KEYS; i++)
        emit_box_key(w, &boxes[i]);
    w_end(w);
    w_begin(w, "sign", '[');
    for (int i = 0; i < KEYS; i++)
        emit_sign_key(w, &signers[i]);
    w_end(w);
    w_end(w);
}
