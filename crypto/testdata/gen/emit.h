/* Writing golden-v2.json. Each emit_* function builds one section of
 * the file and proves it before writing it: every positive case opens
 * or verifies here, and every negative one is refused here. gen.c says
 * what "refused here" is worth. */
#ifndef GEN_EMIT_H
#define GEN_EMIT_H

#include <stdio.h>

#include "v2.h"

/* A JSON writer that can only produce what the file needs: objects,
 * arrays, hex, whole numbers and printable ASCII text. */
typedef struct writer writer;
writer *w_new(FILE *out);
void w_begin(writer *w, const char *key, char bracket);
void w_end(writer *w);
void w_text(writer *w, const char *key, const char *value);
void w_bytes_text(writer *w, const char *key, bytes value);
void w_document(writer *w, const char *key, bytes value);
void w_literal(writer *w, const char *key, const char *json_string);
void w_hex(writer *w, const char *key, bytes value);
void w_int(writer *w, const char *key, long value);
void w_true(writer *w, const char *key);
void w_finish(writer *w);

/* fixture(label, n) is the first n bytes of
 * SHAKE256("rastrillo/crypto/v2/vectors/" || label): the one source of
 * every seed, message and random value in the file (spec section 6). */
bytes fixture(const char *label, size_t length);

typedef struct {
    const char *name;
    bytes seed, pub, id;
    hybrid_key key;
} box_key;

typedef struct {
    const char *name;
    bytes seed, pk, sk, pub, id;
} sign_key;

const box_key *box(const char *name);
const sign_key *signer(const char *name);

/* The contexts the cases share. long_context is the longest allowed,
 * 255 bytes, and holds every byte a context may hold. */
extern const char SEAL_CONTEXT[], SIGN_CONTEXT[];
bytes long_context(void);

/* Encodings that must never be read as the P-384 point they are made
 * from; emit_kem.c says which. */
typedef struct {
    const char *why;
    bytes point;
} bad_point;
enum { BAD_POINTS = 9 };
size_t bad_points(bytes point, bad_point out[BAD_POINTS]);

/* One of emit_seal.c's envelopes, for the cases that emit_limits.c
 * builds on it. */
typedef struct {
    const box_key *to;
    bytes context, aad, plaintext, sealed;
} sealed_case;
sealed_case sealed_envelope(const char *name);

void emit_header(writer *w);
void emit_keys(writer *w);
void emit_inputs(writer *w);
void emit_seal(writer *w);
void emit_sign(writer *w);
void emit_kem(writer *w);
void emit_limits(writer *w);

#endif
