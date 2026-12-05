/* The published vectors, recomputed. Nothing is written until every
 * one of these has passed. */
#ifndef GEN_CHECK_H
#define GEN_CHECK_H

/* Each stops the program on the first value that differs, and on a
 * file that no longer has the vectors expected of it. */
void check_hpke_vectors(void);
void check_acvp_samples(void);

#endif
