#include "util.h"

#include <errno.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <openssl/err.h>

void die(const char *fmt, ...) {
    va_list ap;
    fflush(stdout);
    fputs("gen: ", stderr);
    va_start(ap, fmt);
    vfprintf(stderr, fmt, ap);
    va_end(ap);
    fputc('\n', stderr);
    ERR_print_errors_fp(stderr);
    exit(1);
}

void *xalloc(size_t n) {
    void *p = calloc(1, n ? n : 1);
    if (p == NULL)
        die("out of memory");
    return p;
}

char *xprintf(const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(NULL, 0, fmt, ap);
    va_end(ap);
    if (n < 0)
        die("xprintf: bad format");
    char *s = xalloc((size_t)n + 1);
    va_start(ap, fmt);
    vsnprintf(s, (size_t)n + 1, fmt, ap);
    va_end(ap);
    return s;
}

bytes b_new(size_t n) {
    bytes b = {xalloc(n), n};
    return b;
}

bytes b_of(const void *p, size_t n) {
    bytes b = b_new(n);
    if (n > 0)
        memcpy(b.p, p, n);
    return b;
}

bytes b_str(const char *s) { return b_of(s, strlen(s)); }

static int nibble(char c) {
    if (c >= '0' && c <= '9')
        return c - '0';
    if (c >= 'a' && c <= 'f')
        return c - 'a' + 10;
    if (c >= 'A' && c <= 'F')
        return c - 'A' + 10;
    return -1;
}

bytes b_hex(const char *hex, const char *what) {
    size_t len = strlen(hex);
    if (len % 2 != 0)
        die("%s: hex of odd length %zu", what, len);
    bytes b = b_new(len / 2);
    for (size_t i = 0; i < b.n; i++) {
        int hi = nibble(hex[2 * i]), lo = nibble(hex[2 * i + 1]);
        if (hi < 0 || lo < 0)
            die("%s: not hex at offset %zu", what, 2 * i);
        b.p[i] = (uint8_t)(hi << 4 | lo);
    }
    return b;
}

bytes b_cat(size_t count, ...) {
    va_list ap;
    size_t total = 0;
    va_start(ap, count);
    for (size_t i = 0; i < count; i++)
        total += va_arg(ap, bytes).n;
    va_end(ap);
    bytes out = b_new(total);
    size_t at = 0;
    va_start(ap, count);
    for (size_t i = 0; i < count; i++) {
        bytes part = va_arg(ap, bytes);
        if (part.n > 0)
            memcpy(out.p + at, part.p, part.n);
        at += part.n;
    }
    va_end(ap);
    return out;
}

bytes b_sub(bytes b, size_t from, size_t to) {
    if (from > to || to > b.n)
        die("b_sub: %zu..%zu of %zu bytes", from, to, b.n);
    return b_of(b.p + from, to - from);
}

bytes b_be32(uint32_t v) {
    uint8_t raw[4] = {(uint8_t)(v >> 24), (uint8_t)(v >> 16),
                      (uint8_t)(v >> 8), (uint8_t)v};
    return b_of(raw, 4);
}

bytes b_be16(uint16_t v) {
    uint8_t raw[2] = {(uint8_t)(v >> 8), (uint8_t)v};
    return b_of(raw, 2);
}

bytes b_flip(bytes b, size_t byte, uint8_t mask) {
    if (byte >= b.n || mask == 0)
        die("b_flip: byte %zu of %zu, mask %u", byte, b.n, mask);
    bytes out = b_of(b.p, b.n);
    out.p[byte] ^= mask;
    return out;
}

bytes b_splice(bytes b, size_t from, size_t to, bytes with) {
    return b_cat(3, b_sub(b, 0, from), with, b_sub(b, to, b.n));
}

int b_eq(bytes a, bytes b) {
    return a.n == b.n && (a.n == 0 || memcmp(a.p, b.p, a.n) == 0);
}

char *hex_of(bytes b) {
    static const char digits[] = "0123456789abcdef";
    char *s = xalloc(2 * b.n + 1);
    for (size_t i = 0; i < b.n; i++) {
        s[2 * i] = digits[b.p[i] >> 4];
        s[2 * i + 1] = digits[b.p[i] & 15];
    }
    return s;
}

bytes read_file(const char *path) {
    FILE *f = fopen(path, "rb");
    if (f == NULL)
        die("%s: %s", path, strerror(errno));
    if (fseek(f, 0, SEEK_END) != 0)
        die("%s: cannot seek", path);
    long size = ftell(f);
    if (size < 0)
        die("%s: cannot tell its size", path);
    rewind(f);
    bytes b = b_new((size_t)size);
    if (fread(b.p, 1, b.n, f) != b.n)
        die("%s: short read", path);
    fclose(f);
    return b;
}

/* One counter per input file as well as the total, so that the summary
 * and golden-v2.json can say how many published values each file gave. */
enum { MAX_FILES = 16 };
static struct {
    const char *file;
    long count;
} per_file[MAX_FILES];
static long done;
static long plant = -1;
static int plant_hit;

void plant_at(long n) { plant = n; }
long checks_done(void) { return done; }
int planted(void) { return plant_hit; }

long checks_in(const char *file) {
    for (int i = 0; i < MAX_FILES && per_file[i].file != NULL; i++)
        if (strcmp(per_file[i].file, file) == 0)
            return per_file[i].count;
    return 0;
}

static void count(const char *file) {
    for (int i = 0; i < MAX_FILES; i++) {
        if (per_file[i].file == NULL)
            per_file[i].file = file;
        if (strcmp(per_file[i].file, file) == 0) {
            per_file[i].count++;
            return;
        }
    }
    die("more than %d input files are checked", MAX_FILES);
}

/* A cut keeps a report of two kilobyte-long values readable. */
static const char *shown(bytes b) {
    char *hex = hex_of(b);
    if (b.n > 40)
        return xprintf("%.64s... (%zu bytes)", hex, b.n);
    return xprintf("%s (%zu bytes)", hex, b.n);
}

void expect(const char *file, const char *what, bytes computed,
            bytes published) {
    long number = done++;
    const char *note = "";
    count(file);
    if (number == plant) {
        if (published.n == 0)
            die("check %ld: %s: %s: cannot plant in an empty value",
                number, file, what);
        published = b_flip(published, 0, 1);
        plant_hit = 1;
        note = "\n  (-plant flipped one bit of the published value)";
    }
    if (!b_eq(computed, published))
        die("check %ld: %s: %s: MISMATCH\n  computed  %s\n  published %s%s",
            number, file, what, shown(computed), shown(published), note);
}

void expect_true(const char *file, const char *what, int computed,
                 int published) {
    uint8_t c = computed ? 1 : 0, p = published ? 1 : 0;
    expect(file, what, b_of(&c, 1), b_of(&p, 1));
}
