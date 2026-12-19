package crypto

import (
	"bytes"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// SignKey is an ML-DSA-65 signing key made from a 32-byte seed. It does
// not share its seed with a `BoxKey`. Never use one seed for both.
type SignKey struct {
	private *mldsa.PrivateKey
	public  []byte
}

// NewSignKey makes a signing key from a fresh random seed.
func NewSignKey() (*SignKey, error) {
	seed, err := newSeedV2()
	if err != nil {
		return nil, err
	}
	return SignKeyFromSeed(seed)
}

// SignKeyFromSeed makes a signing key from a 32-byte seed, using FIPS
// 204's ξ. The same seed always gives the same key, so a caller may derive
// the seed from a secret it already holds.
func SignKeyFromSeed(seed []byte) (*SignKey, error) {
	if len(seed) != SeedLenV2 {
		return nil, seedErrorV2(len(seed))
	}
	private, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: sign key: %w", err)
	}
	public := append([]byte{VersionV2, SuiteSign},
		private.PublicKey().Bytes()...)
	return &SignKey{private: private, public: public}, nil
}

// Seed returns a copy of the key's 32-byte seed, which is the whole
// private key. It is nil for a key not made by a constructor.
func (key *SignKey) Seed() []byte {
	if !key.whole() {
		return nil
	}
	return key.private.Bytes()
}

// Public returns the tagged public key, 1,954 bytes, for `VerifyV2` and
// `KeyID`. It is nil for a key not made by a constructor.
func (key *SignKey) Public() []byte {
	if !key.whole() {
		return nil
	}
	return bytes.Clone(key.public)
}

func (key *SignKey) whole() bool {
	return key != nil && key.private != nil
}

// BoxKey is an MLKEM1024-P384 decapsulation key made from a 32-byte seed.
// `OpenV2` uses it to open envelopes, and `SealV2` seals to its public
// key.
type BoxKey struct {
	private hpke.PrivateKey
	public  []byte
}

// NewBoxKey makes a box key from a fresh random seed.
func NewBoxKey() (*BoxKey, error) {
	seed, err := newSeedV2()
	if err != nil {
		return nil, err
	}
	return BoxKeyFromSeed(seed)
}

// BoxKeyFromSeed makes a box key from a 32-byte seed. SHAKE256 of the seed
// gives the ML-KEM-1024 seed and then the P-384 scalar, as `crypto/hpke`
// reads them.
func BoxKeyFromSeed(seed []byte) (*BoxKey, error) {
	if len(seed) != SeedLenV2 {
		return nil, seedErrorV2(len(seed))
	}
	private, err := hpke.MLKEM1024P384().NewPrivateKey(seed)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: box key: %w", err)
	}
	public := append([]byte{VersionV2, SuiteSeal},
		private.PublicKey().Bytes()...)
	return &BoxKey{private: private, public: public}, nil
}

// Seed returns a copy of the key's 32-byte seed, which is the whole
// private key. It is nil for a key not made by a constructor.
func (key *BoxKey) Seed() []byte {
	if !key.whole() {
		return nil
	}
	// Bytes hands back the key's own slice, and fails only for a key
	// built from its two halves, which this package never does.
	seed, err := key.private.Bytes()
	if err != nil {
		return nil
	}
	return bytes.Clone(seed)
}

// Public returns the tagged public key, 1,667 bytes, for `SealV2` and
// `KeyID`. It is nil for a key not made by a constructor.
func (key *BoxKey) Public() []byte {
	if !key.whole() {
		return nil
	}
	return bytes.Clone(key.public)
}

func (key *BoxKey) whole() bool {
	return key != nil && key.private != nil
}

func newSeedV2() ([]byte, error) {
	seed := make([]byte, SeedLenV2)
	if _, err := rand.Read(seed); err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: generate seed: %w", err)
	}
	return seed, nil
}

// KeypairV2 is one party's two v2 keys, each from a seed of its own.
type KeypairV2 struct {
	Sign *SignKey
	Box  *BoxKey
}

// GenerateV2 makes a fresh KeypairV2 from two random seeds.
func GenerateV2() (*KeypairV2, error) {
	sign, err := NewSignKey()
	if err != nil {
		return nil, err
	}
	box, err := NewBoxKey()
	if err != nil {
		return nil, err
	}
	return &KeypairV2{Sign: sign, Box: box}, nil
}

// A stored v2 keypair is 164 bytes: these three fixed pieces of JSON
// around two seeds, each 64 lower-case hex digits, and nothing else.
const (
	keypairHeadV2 = `{"v":2,"sign_seed":"`
	keypairMidV2  = `","box_seed":"`
	keypairTailV2 = `"}`
	seedHexLenV2  = 2 * SeedLenV2
	keypairLenV2  = len(keypairHeadV2) + seedHexLenV2 +
		len(keypairMidV2) + seedHexLenV2 + len(keypairTailV2)
)

// MarshalKeypairV2 writes the keypair's two seeds for storage with mode
// `0600`, as {"v":2,"sign_seed":"…","box_seed":"…"} in lower-case hex. If
// a key is missing, it returns an error instead of panicking. It never
// writes a document that UnmarshalKeypairV2 cannot read.
func MarshalKeypairV2(keypair *KeypairV2) ([]byte, error) {
	if keypair == nil || !keypair.Sign.whole() || !keypair.Box.whole() {
		return nil, errors.New("rastrillo/crypto: keypair is missing a key")
	}
	document := make([]byte, 0, keypairLenV2)
	document = append(document, keypairHeadV2...)
	document = hex.AppendEncode(document, keypair.Sign.Seed())
	document = append(document, keypairMidV2...)
	document = hex.AppendEncode(document, keypair.Box.Seed())
	return append(document, keypairTailV2...), nil
}

// UnmarshalKeypairV2 reads only the bytes MarshalKeypairV2 wrote: no white
// space, no other member order, and no upper-case hex. This gives each
// keypair one byte representation and avoids ambiguity about duplicate or
// unknown JSON members.
func UnmarshalKeypairV2(document []byte) (*KeypairV2, error) {
	signSeed, boxSeed, err := keypairSeedsV2(document)
	if err != nil {
		return nil, err
	}
	sign, err := SignKeyFromSeed(signSeed)
	if err != nil {
		return nil, err
	}
	box, err := BoxKeyFromSeed(boxSeed)
	if err != nil {
		return nil, err
	}
	return &KeypairV2{Sign: sign, Box: box}, nil
}

// keypairSeedsV2 matches a document against the one canonical layout
// and returns its seeds. Its errors never quote the document, which
// holds private keys.
func keypairSeedsV2(document []byte) (signSeed, boxSeed []byte, err error) {
	signAt := len(keypairHeadV2)
	midAt := signAt + seedHexLenV2
	boxAt := midAt + len(keypairMidV2)
	tailAt := boxAt + seedHexLenV2
	if len(document) != keypairLenV2 ||
		string(document[:signAt]) != keypairHeadV2 ||
		string(document[midAt:boxAt]) != keypairMidV2 ||
		string(document[tailAt:]) != keypairTailV2 {
		return nil, nil, keypairErrorV2(document)
	}
	signSeed, signOK := lowerHexV2(document[signAt:midAt])
	boxSeed, boxOK := lowerHexV2(document[boxAt:tailAt])
	if !signOK || !boxOK {
		return nil, nil, keypairErrorV2(document)
	}
	return signSeed, boxSeed, nil
}

// keypairErrorV2 says what a v2 keypair looks like, and names a v1
// document when it is given one: the likeliest mix-up while both exist.
func keypairErrorV2(document []byte) error {
	if bytes.Contains(document, []byte(`"sign_priv_d"`)) {
		return errors.New(
			"rastrillo/crypto: v1 keypair: use UnmarshalKeypair")
	}
	return errors.New(`rastrillo/crypto: not a v2 keypair: use exactly ` +
		`{"v":2,"sign_seed":"…","box_seed":"…"}, each seed 64 ` +
		`lower-case hex digits, with no spaces or line breaks`)
}

// lowerHexV2 decodes hex that has no upper-case digit. encoding/hex
// reads both cases, which would give one seed two spellings.
func lowerHexV2(text []byte) ([]byte, bool) {
	for _, digit := range text {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return nil, false
		}
	}
	decoded := make([]byte, hex.DecodedLen(len(text)))
	if _, err := hex.Decode(decoded, text); err != nil {
		return nil, false
	}
	return decoded, true
}
