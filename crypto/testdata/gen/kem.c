/* The KEMs: RFC 9180's DHKEM, and the MLKEM1024-P384 hybrid of
 * draft-ietf-hpke-pq and draft-irtf-cfrg-concrete-hybrid-kems. */
#include "hpke.h"

/* P-521's DeriveKeyPair masks the first candidate byte to one bit. */
static const dhkem DHKEM_P256 = {0x0010, &P256, &HKDF_SHA256, 32, 32, 0xff};
static const dhkem DHKEM_P521 = {0x0012, &P521, &HKDF_SHA512, 64, 66, 0x01};
static const dhkem DHKEM_X25519 = {0x0020, NULL, &HKDF_SHA256, 32, 32, 0xff};

const dhkem *dhkem_by_id(long id) {
    const dhkem *all[] = {&DHKEM_P256, &DHKEM_P521, &DHKEM_X25519};
    for (size_t i = 0; i < sizeof all / sizeof *all; i++)
        if (all[i]->id == id)
            return all[i];
    return NULL;
}

static bytes kem_suite(uint16_t id) {
    return b_cat(2, b_str("KEM"), b_be16(id));
}

/* DeriveKeyPair, RFC 9180 section 7.1.3: X25519 takes the bytes as they
 * come, the NIST curves sample candidates until one is in [1, n-1]. */
bytes dhkem_derive(const dhkem *kem, bytes ikm) {
    bytes suite = kem_suite(kem->id), none = b_new(0);
    bytes prk = labeled_extract(kem->kdf, suite, none, "dkp_prk", ikm);
    if (kem->curve == NULL)
        return labeled_expand(kem->kdf, suite, prk, "sk", none, kem->nsk);
    for (int i = 0; i <= 255; i++) {
        uint8_t counter = (uint8_t)i;
        bytes sk = labeled_expand(kem->kdf, suite, prk, "candidate",
                                  b_of(&counter, 1), kem->nsk);
        sk.p[0] &= kem->first_byte_mask;
        if (ec_scalar_valid(kem->curve, sk))
            return sk;
    }
    die("DeriveKeyPair: no candidate in range");
}

bytes dhkem_public(const dhkem *kem, bytes sk) {
    return kem->curve == NULL ? x25519_public(sk) : ec_public(kem->curve, sk);
}

static bytes dhkem_dh(const dhkem *kem, bytes sk, bytes pk) {
    return kem->curve == NULL ? x25519_dh(sk, pk) : ec_dh(kem->curve, sk, pk);
}

/* ExtractAndExpand over the DH value and both public keys. */
static bytes dhkem_secret(const dhkem *kem, bytes dh, bytes enc, bytes pk_r) {
    bytes suite = kem_suite(kem->id);
    bytes prk = labeled_extract(kem->kdf, suite, b_new(0), "eae_prk", dh);
    return labeled_expand(kem->kdf, suite, prk, "shared_secret",
                          b_cat(2, enc, pk_r), kem->nsecret);
}

bytes dhkem_encap(const dhkem *kem, bytes sk_e, bytes pk_r, bytes *enc) {
    *enc = dhkem_public(kem, sk_e);
    return dhkem_secret(kem, dhkem_dh(kem, sk_e, pk_r), *enc, pk_r);
}

bytes dhkem_decap(const dhkem *kem, bytes sk_r, bytes enc) {
    return dhkem_secret(kem, dhkem_dh(kem, sk_r, enc), enc,
                        dhkem_public(kem, sk_r));
}

static const char HYBRID_LABEL[] = "MLKEM1024-P384";

/* The hybrid's DeriveKeyPair is draft-ietf-hpke-pq's one-stage
 * LabeledDerive over SHAKE256, as Go's hybridKEM.DeriveKeyPair has it.
 * Only the published vectors use it: rastrillo's seeds are random. */
bytes hybrid_derive_seed(bytes ikm) {
    const char label[] = "DeriveKeyPair";
    bytes input =
        b_cat(6, ikm, b_str("HPKE-v1"), kem_suite(HYBRID_ID),
              b_be16((uint16_t)(sizeof label - 1)), b_str(label),
              b_be16(HYBRID_SEED));
    return xof("SHAKE256", input, HYBRID_SEED);
}

/* The stream is what SHAKE256(seed) gives: 64 bytes for ML-KEM-1024's
 * d and z, then 48-byte candidates for the P-384 scalar, the first in
 * [1, n-1] winning. Go keeps reading the stream after a rejection, and
 * so does this, where the draft's RandomScalar would give up. */
hybrid_key hybrid_from_stream(bytes stream) {
    hybrid_key key = {b_new(0), b_new(0), b_new(0), b_new(0), b_new(0), 0};
    bytes ek;
    if (stream.n < MLKEM_SEED)
        die("hybrid key: a stream of %zu bytes", stream.n);
    key.mlkem_seed = b_sub(stream, 0, MLKEM_SEED);
    for (size_t at = MLKEM_SEED;; at += P384_SCALAR, key.rejected++) {
        if (at + P384_SCALAR > stream.n)
            die("hybrid key: the stream ran out after %d rejected scalars",
                key.rejected);
        key.scalar = b_sub(stream, at, at + P384_SCALAR);
        if (ec_scalar_valid(&P384, key.scalar))
            break;
    }
    mlkem_keygen(key.mlkem_seed, &ek, &key.mlkem_dk);
    key.pub = b_cat(2, ek, ec_public(&P384, key.scalar));
    return key;
}

/* Four candidates is three more than any real seed needs: a rejection
 * has probability below 2^-190. */
hybrid_key hybrid_from_seed(bytes seed) {
    if (seed.n != HYBRID_SEED)
        die("hybrid key: a seed of %zu bytes", seed.n);
    hybrid_key key = hybrid_from_stream(
        xof("SHAKE256", seed, MLKEM_SEED + 4 * P384_SCALAR));
    key.seed = seed;
    return key;
}

int hybrid_pub_valid(bytes pub) {
    return pub.n == HYBRID_PK && mlkem_ek_valid(b_sub(pub, 0, MLKEM_EK)) &&
           ec_point_valid(&P384, b_sub(pub, MLKEM_EK, HYBRID_PK));
}

/* The combiner of concrete-hybrid-kems: SHA3-256 over both secrets, the
 * P-384 ciphertext and public key, and the label. ss_p384 is the X
 * coordinate alone. */
static bytes combine(bytes ss_mlkem, bytes ss_p384, bytes ct_p384,
                     bytes ek_p384) {
    return digest("SHA3-256", b_cat(5, ss_mlkem, ss_p384, ct_p384, ek_p384,
                                    b_str(HYBRID_LABEL)));
}

/* Derandomised encapsulation, the way Go's setupDerandomizedEncap reads
 * ikmE: 32 bytes for ML-KEM, then a raw P-384 scalar. */
hybrid_secret hybrid_encap(bytes pub, bytes ikme) {
    hybrid_secret out;
    bytes ct_mlkem;
    if (!hybrid_pub_valid(pub))
        die("hybrid encapsulation: not a valid public key");
    if (ikme.n != HYBRID_IKME)
        die("hybrid encapsulation: %zu bytes of randomness", ikme.n);
    bytes ek_mlkem = b_sub(pub, 0, MLKEM_EK);
    bytes ek_p384 = b_sub(pub, MLKEM_EK, HYBRID_PK);
    bytes scalar = b_sub(ikme, 32, HYBRID_IKME);
    bytes ct_p384 = ec_public(&P384, scalar);
    mlkem_encap(ek_mlkem, b_sub(ikme, 0, 32), &ct_mlkem, &out.mlkem_ss);
    out.p384_ss = ec_dh(&P384, scalar, ek_p384);
    out.enc = b_cat(2, ct_mlkem, ct_p384);
    out.shared_secret = combine(out.mlkem_ss, out.p384_ss, ct_p384, ek_p384);
    return out;
}

/* 0 means enc was refused: the wrong length, or a P-384 half that is
 * not an uncompressed point on the curve. A changed ML-KEM ciphertext
 * is not refused; FIPS 203 answers it with another secret. */
int hybrid_decap(const hybrid_key *key, bytes enc, hybrid_secret *out) {
    if (enc.n != HYBRID_ENC)
        return 0;
    bytes ct_p384 = b_sub(enc, MLKEM_CT, HYBRID_ENC);
    if (!ec_point_valid(&P384, ct_p384))
        return 0;
    out->enc = enc;
    out->mlkem_ss = mlkem_decap(key->mlkem_dk, b_sub(enc, 0, MLKEM_CT));
    out->p384_ss = ec_dh(&P384, key->scalar, ct_p384);
    out->shared_secret =
        combine(out->mlkem_ss, out->p384_ss, ct_p384,
                b_sub(key->pub, MLKEM_EK, HYBRID_PK));
    return 1;
}
