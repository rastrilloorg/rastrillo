/* The published files the generator is held to, each pinned by where it
 * comes from and by its SHA-256. */
#ifndef GEN_INPUTS_H
#define GEN_INPUTS_H

#include "json.h"

typedef struct {
    const char *name;     /* its file name in the inputs directory */
    const char *what;     /* the document it belongs to */
    const char *revision; /* the release, tag or commit it is taken at */
    const char *url;
    const char *sha256;
    /* What check_hpke.c or check_acvp.c reproduces from it. NULL marks
     * a file that is pinned here for the other twins' tests, and is
     * hashed but never read. */
    const char *reproduced;
} input;

extern const input inputs[];
extern const size_t inputs_count;

/* inputs_verify reads every pinned file and stops the program on the
 * first whose SHA-256 is not the pinned one, before anything is parsed. */
void inputs_verify(const char *dir);
jval *input_json(const char *name);

#endif
