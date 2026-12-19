/* A small JSON reader for the published vector files. It only ever sees
 * a file whose SHA-256 has already matched its pin (inputs.c), so it is
 * strict rather than forgiving: anything unexpected stops the program. */
#ifndef GEN_JSON_H
#define GEN_JSON_H

#include "util.h"

typedef enum { J_NULL, J_BOOL, J_NUMBER, J_STRING, J_ARRAY, J_OBJECT } jtype;

typedef struct jval jval;
struct jval {
    jtype type;
    int boolean;
    double number;
    char *string;   /* J_STRING, unescaped and NUL-terminated */
    size_t count;   /* members of an array or an object */
    jval **items;
    char **keys;    /* J_OBJECT only */
};

jval *json_parse(bytes text, const char *name);

/* json_try_parse is for text that may well not be JSON, the keypair
 * documents the file lists as refused: it answers NULL where json_parse
 * would stop the program. A member named twice is not JSON to either. */
jval *json_try_parse(bytes text);

/* The accessors stop the program, naming where, when the member is
 * missing or has another type: a vector file that changed shape must
 * never be read as "nothing to check". */
jval *j_member(const jval *object, const char *key, const char *where);
const jval *j_find(const jval *object, const char *key);
const char *j_string(const jval *object, const char *key, const char *where);
bytes j_hex(const jval *object, const char *key, const char *where);
long j_int(const jval *object, const char *key, const char *where);
int j_bool(const jval *object, const char *key, const char *where);
const jval *j_array(const jval *object, const char *key, const char *where);

#endif
