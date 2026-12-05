/* NIST's ACVP samples for the two FIPS primitives: ML-KEM-1024 and
 * ML-DSA-65. Each file holds every parameter set and mode; only the
 * groups suite 0x01 and 0x02 rest on are run, and each must be there. */
#include "check.h"

#include <string.h>

#include "inputs.h"
#include "prim.h"

/* same compares a group's member with the wanted text; a boolean member
 * is "true" or "false". */
static int same(const jval *member, const char *text) {
    if (member == NULL)
        return 0;
    if (member->type == J_BOOL)
        return strcmp(member->boolean ? "true" : "false", text) == 0;
    return member->type == J_STRING && strcmp(member->string, text) == 0;
}

/* group finds the one test group whose members equal the wanted ones
 * (name, value pairs ended by NULL) and that has `tests` test cases. */
static const jval *group(const char *file, size_t tests,
                         const char *const *wanted) {
    const jval *groups = j_array(input_json(file), "testGroups", file);
    const jval *found = NULL;
    for (size_t i = 0; i < groups->count; i++) {
        const jval *g = groups->items[i];
        int match = 1;
        for (size_t k = 0; wanted[k] != NULL && match; k += 2)
            match = same(j_find(g, wanted[k]), wanted[k + 1]);
        if (match && found != NULL)
            die("%s: two groups are %s %s", file, wanted[0], wanted[1]);
        if (match)
            found = g;
    }
    if (found == NULL)
        die("%s: no group is %s %s", file, wanted[0], wanted[1]);
    const jval *list = j_array(found, "tests", file);
    if (list->count != tests)
        die("%s: the %s %s group has %zu tests, not %zu", file, wanted[0],
            wanted[1], list->count, tests);
    return list;
}

static const char *tc(const jval *test, const char *file, const char *what) {
    return xprintf("tcId %ld %s", j_int(test, "tcId", file), what);
}

static void check_mlkem_keygen(void) {
    const char *file = "acvp-ml-kem-keygen.json";
    const char *const want[] = {"parameterSet", "ML-KEM-1024", NULL};
    const jval *tests = group(file, 25, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        bytes ek, dk;
        mlkem_keygen(b_cat(2, j_hex(t, "d", file), j_hex(t, "z", file)), &ek,
                     &dk);
        expect(file, tc(t, file, "ek"), ek, j_hex(t, "ek", file));
        expect(file, tc(t, file, "dk"), dk, j_hex(t, "dk", file));
    }
}

static void check_mlkem_encapsulation(const char *file) {
    const char *const want[] = {"parameterSet", "ML-KEM-1024", "function",
                                "encapsulation", NULL};
    const jval *tests = group(file, 25, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        bytes ct, ss;
        mlkem_encap(j_hex(t, "ek", file), j_hex(t, "m", file), &ct, &ss);
        expect(file, tc(t, file, "c"), ct, j_hex(t, "c", file));
        expect(file, tc(t, file, "k"), ss, j_hex(t, "k", file));
    }
}

/* Half of these ciphertexts were modified after encapsulation; the
 * published k for those is FIPS 203's implicit-rejection secret. */
static void check_mlkem_decapsulation(const char *file) {
    const char *const want[] = {"parameterSet", "ML-KEM-1024", "function",
                                "decapsulation", NULL};
    const jval *tests = group(file, 10, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        bytes ss = mlkem_decap(j_hex(t, "dk", file), j_hex(t, "c", file));
        expect(file, tc(t, file, "k"), ss, j_hex(t, "k", file));
    }
}

/* FIPS 203's modulus check on an encapsulation key: the box public key
 * negatives in golden-v2.json rest on OpenSSL making it. */
static void check_mlkem_key_check(const char *file) {
    const char *const want[] = {"parameterSet", "ML-KEM-1024", "function",
                                "encapsulationKeyCheck", NULL};
    const jval *tests = group(file, 10, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        expect_true(file, tc(t, file, "testPassed"),
                    mlkem_ek_valid(j_hex(t, "ek", file)),
                    j_bool(t, "testPassed", file));
    }
}

static void check_mldsa_keygen(void) {
    const char *file = "acvp-ml-dsa-keygen.json";
    const char *const want[] = {"parameterSet", "ML-DSA-65", NULL};
    const jval *tests = group(file, 25, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        bytes pk, sk;
        mldsa_keygen(j_hex(t, "seed", file), &pk, &sk);
        expect(file, tc(t, file, "pk"), pk, j_hex(t, "pk", file));
        expect(file, tc(t, file, "sk"), sk, j_hex(t, "sk", file));
    }
}

/* The group that signs as the vectors do: the external interface, no
 * pre-hash, deterministic, with a context. */
static void check_mldsa_siggen(void) {
    const char *file = "acvp-ml-dsa-siggen.json";
    const char *const want[] = {"parameterSet",       "ML-DSA-65",
                                "deterministic",      "true",
                                "signatureInterface", "external",
                                "preHash",            "pure",
                                NULL};
    const jval *tests = group(file, 15, want);
    for (size_t i = 0; i < tests->count; i++) {
        const jval *t = tests->items[i];
        bytes context = j_hex(t, "context", file);
        bytes message = j_hex(t, "message", file);
        bytes signature = mldsa_sign(j_hex(t, "sk", file), context, message);
        expect(file, tc(t, file, "signature"), signature,
               j_hex(t, "signature", file));
        if (!mldsa_verify(j_hex(t, "pk", file), context, message, signature))
            die("%s: %s does not verify", file, tc(t, file, "signature"));
    }
}

void check_acvp_samples(void) {
    const char *encapdecap = "acvp-ml-kem-encapdecap.json";
    check_mlkem_keygen();
    check_mlkem_encapsulation(encapdecap);
    check_mlkem_decapsulation(encapdecap);
    check_mlkem_key_check(encapdecap);
    check_mldsa_keygen();
    check_mldsa_siggen();
}
