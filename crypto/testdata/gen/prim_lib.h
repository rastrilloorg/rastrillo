/* The library context prim.c and prim_keys.c share. Nothing outside
 * those two files touches OpenSSL directly. */
#ifndef GEN_PRIM_LIB_H
#define GEN_PRIM_LIB_H

#include <openssl/types.h>

extern OSSL_LIB_CTX *lib;

#endif
