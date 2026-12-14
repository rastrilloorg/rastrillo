/* gen writes crypto/testdata/golden-v2.json, the vectors that define
 * rastrillo/crypto v2's sealing and signing suites
 * (docs/superpowers/specs/2026-12-04-crypto-v2-design.md, section 6).
 *
 * It is C over OpenSSL so that the vectors come from an implementation
 * that shares no code with the Go package or its JavaScript twin.
 * OpenSSL's own HPKE has no post-quantum KEM, so the suite is composed
 * here from OpenSSL's primitives (prim.c, prim_keys.c): kem.c and hpke.c
 * build MLKEM1024-P384 and HPKE's key schedule, v2.c the formats.
 *
 * An independent implementation proves little unless it is also right,
 * so before a byte is written the program recomputes published vectors
 * (check_hpke.c, check_acvp.c) from files pinned by SHA-256 (inputs.c),
 * and stops on the first difference. It then proves its own output
 * (emit_*.c): every positive case opens or verifies here, and every
 * negative one is refused here, with the error the file gives it. That
 * is this program's own reading of the spec and of what the Go package
 * then settled, the one spelling of a keypair document and the order
 * of refusal among it. It is no twin's parser, so each twin's tests
 * still run every case through its own.
 *
 *   gen -pins                    list the pinned inputs, for run.sh
 *   gen -inputs DIR              verify the inputs and check, write nothing
 *   gen -inputs DIR -out FILE    the same, then write FILE
 *   gen -inputs DIR -plant N     flip a bit of published value N first
 *
 * Run it through run.sh (make golden-v2), which builds it in a scratch
 * directory against a pinned OpenSSL and fetches the inputs.
 * make golden-v2-check, a step of hub CI, writes the file again and
 * compares it with the committed one, byte for byte. selftest.sh
 * (make golden-v2-selftest) shows each published value and each input
 * hash failing the run. */
#define _POSIX_C_SOURCE 200809L /* open_memstream */

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "check.h"
#include "emit.h"
#include "inputs.h"

__attribute__((noreturn)) static void usage(void) {
    fputs("usage: gen -pins\n"
          "       gen -inputs DIR [-out FILE | -plant N]\n",
          stderr);
    exit(2);
}

static long whole_number(const char *text) {
    char *end;
    long n = strtol(text, &end, 10);
    if (*text == 0 || *end != 0 || n < 0)
        usage();
    return n;
}

static void print_pins(void) {
    for (size_t i = 0; i < inputs_count; i++)
        printf("%s %s %s\n", inputs[i].name, inputs[i].sha256, inputs[i].url);
}

static void report(void) {
    size_t reproduced = 0;
    printf("gen: %s\n", prim_version());
    for (size_t i = 0; i < inputs_count; i++) {
        const input *in = &inputs[i];
        if (in->reproduced == NULL) {
            printf("gen: %s: pinned for other tests, hash verified\n",
                   in->name);
            continue;
        }
        if (checks_in(in->name) == 0)
            die("%s is pinned as reproduced and nothing in it was checked",
                in->name);
        printf("gen: %s: %ld published values reproduced\n", in->name,
               checks_in(in->name));
        reproduced++;
    }
    printf("gen: %ld published values reproduced from %zu files\n",
           checks_done(), reproduced);
}

/* The file is built in memory and proved section by section as it is
 * built, so a failure anywhere leaves the old file as it was. */
static bytes build(void) {
    char *text = NULL;
    size_t length = 0;
    FILE *memory = open_memstream(&text, &length);
    if (memory == NULL)
        die("cannot buffer the output: %s", strerror(errno));
    writer *w = w_new(memory);
    w_begin(w, NULL, '{');
    emit_header(w);
    emit_keys(w);
    emit_inputs(w);
    emit_seal(w);
    emit_sign(w);
    emit_kem(w);
    emit_limits(w);
    w_end(w);
    w_finish(w);
    if (fclose(memory) != 0)
        die("cannot buffer the output: %s", strerror(errno));
    return b_of(text, length);
}

static void write_file(const char *path, bytes data) {
    const char *partial = xprintf("%s.partial", path);
    FILE *f = fopen(partial, "wb");
    if (f == NULL)
        die("%s: %s", partial, strerror(errno));
    if (fwrite(data.p, 1, data.n, f) != data.n || fclose(f) != 0)
        die("%s: cannot write", partial);
    if (rename(partial, path) != 0)
        die("%s: %s", path, strerror(errno));
    printf("gen: wrote %s, %zu bytes, SHA-256 %s\n", path, data.n,
           hex_of(digest("SHA256", data)));
}

int main(int argc, char **argv) {
    const char *dir = NULL, *out = NULL;
    long plant = -1;
    if (argc == 2 && strcmp(argv[1], "-pins") == 0) {
        print_pins();
        return 0;
    }
    for (int i = 1; i < argc; i += 2) {
        if (i + 1 >= argc)
            usage();
        if (strcmp(argv[i], "-inputs") == 0)
            dir = argv[i + 1];
        else if (strcmp(argv[i], "-out") == 0)
            out = argv[i + 1];
        else if (strcmp(argv[i], "-plant") == 0)
            plant = whole_number(argv[i + 1]);
        else
            usage();
    }
    /* A run with a planted mismatch must never be able to write. */
    if (dir == NULL || (out != NULL && plant >= 0))
        usage();

    prim_init();
    plant_at(plant);
    inputs_verify(dir);
    check_hpke_vectors();
    check_acvp_samples();
    if (planted())
        die("-plant %ld: the planted mismatch did not stop the run", plant);
    if (plant >= 0)
        die("-plant %ld: nothing to plant in, only %ld published values "
            "are checked",
            plant, checks_done());
    report();
    bytes file = build();
    if (out != NULL)
        write_file(out, file);
    else
        printf("gen: golden-v2.json would be %zu bytes, SHA-256 %s\n", file.n,
               hex_of(digest("SHA256", file)));
    return 0;
}
