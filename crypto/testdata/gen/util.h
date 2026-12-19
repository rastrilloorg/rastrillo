/* Byte strings, hex, files and the one comparison every published value
 * goes through. gen.c says what the program is for. */
#ifndef GEN_UTIL_H
#define GEN_UTIL_H

#include <stddef.h>
#include <stdint.h>

/* The generator runs once and exits, so nothing is freed: every bytes
 * value stays valid for the life of the process. */
typedef struct {
    uint8_t *p;
    size_t n;
} bytes;

void die(const char *fmt, ...)
    __attribute__((noreturn, format(printf, 1, 2)));
void *xalloc(size_t n);
char *xprintf(const char *fmt, ...) __attribute__((format(printf, 1, 2)));

bytes b_new(size_t n);
bytes b_of(const void *p, size_t n);
bytes b_str(const char *s);
bytes b_hex(const char *hex, const char *what);
bytes b_cat(size_t count, ...);
bytes b_sub(bytes b, size_t from, size_t to);
bytes b_be32(uint32_t v);
bytes b_be16(uint16_t v);
bytes b_flip(bytes b, size_t byte, uint8_t mask);
bytes b_splice(bytes b, size_t from, size_t to, bytes with);
int b_eq(bytes a, bytes b);
char *hex_of(bytes b);

bytes read_file(const char *path);

/* expect stops the program unless a value computed here equals the
 * published one. Each call takes the next number; "-plant N" flips one
 * bit of the published side of call N first, and selftest.sh uses that
 * to show that every published value can fail the run. */
void expect(const char *file, const char *what, bytes computed,
            bytes published);
void expect_true(const char *file, const char *what, int computed,
                 int published);
void plant_at(long n);
long checks_done(void);
long checks_in(const char *file);
int planted(void);

#endif
