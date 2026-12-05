package crypto

import (
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/sha256"
	"errors"
	"fmt"
)

// Every v2 envelope, signature, and public key begins with two bytes: the
// version, then the suite. A change to either algorithm gets a new suite
// byte and vectors of its own. These bytes never change meaning silently.
const (
	VersionV2 byte = 0x02
	SuiteSeal byte = 0x01 // HPKE base, MLKEM1024-P384, HKDF-SHA256, AES-256-GCM
	SuiteSign byte = 0x02 // ML-DSA-65, pure, hedged
)

// Lengths in bytes. A public key, a signature and a sealed envelope each
// count their two tag bytes.
const (
	SeedLenV2          = 32
	BoxPublicKeyLenV2  = 2 + 1665
	SignPublicKeyLenV2 = 2 + 1952
	SignatureLenV2     = 2 + 3309
	SealOverheadV2     = 2 + 1665 + 16
)

const (
	// encLenV2 is what MLKEM1024-P384 sends: an ML-KEM-1024 ciphertext
	// (1568) and an uncompressed P-384 point (97).
	encLenV2       = 1665
	maxContextV2   = 255
	maxAADV2       = 1 << 16
	maxPlaintextV2 = 16 << 20

	keyIDLabelV2 = "rastrillo/crypto/v2/key-id\x00"
)

// ErrUnsupportedV2 is OpenV2's answer to an envelope whose two tag
// bytes are not 02 01, so that an app can tell "another version or
// suite" from "tampered". OpenV2 reads those bytes before anything is
// authenticated, so the error does not prove that a newer version made
// the envelope. An envelope that opens has had its tag authenticated. A
// v1 envelope gets this error too: it begins 04.
var ErrUnsupportedV2 = errors.New(
	"rastrillo/crypto: unsupported version or suite")

// ErrTooLargeV2 is returned for a plaintext over 16 MiB in `SealV2` and
// for an envelope in `OpenV2` too long to hold one: over 16 MiB plus
// `SealOverheadV2` bytes. v2 seals keys and messages.
// Seal bulk data with `SealSym`, and seal its key with `SealV2`.
var ErrTooLargeV2 = errors.New("rastrillo/crypto: plaintext is over 16 MiB")

var errContextV2 = errors.New("rastrillo/crypto: context must be 1 to " +
	"255 bytes of printable ASCII with no space")

// checkContextV2 holds a context to the rule ML-DSA and the sealing info
// share: 1 to 255 bytes, each 0x21 to 0x7e. One string then serves both,
// and no context holds the 0x00 that ends a domain label.
func checkContextV2(context string) error {
	if len(context) < 1 || len(context) > maxContextV2 {
		return errContextV2
	}
	for index := 0; index < len(context); index++ {
		if context[index] < 0x21 || context[index] > 0x7e {
			return errContextV2
		}
	}
	return nil
}

// KeyID returns the ID of a tagged v2 box or signing public key:
// SHA-256("rastrillo/crypto/v2/key-id" ‖ 0x00 ‖ public). It refuses
// anything that is not a valid public key, so an ID always names a key
// that can be sealed to or verified under.
func KeyID(public []byte) ([32]byte, error) {
	var err error
	switch {
	case hasTagV2(public, SuiteSeal):
		_, err = boxPublicKeyV2(public)
	case hasTagV2(public, SuiteSign):
		_, err = signPublicKeyV2(public)
	default:
		err = errors.New("rastrillo/crypto: not a v2 public key: use " +
			"one beginning with 02 01 (box) or 02 02 (sign)")
	}
	if err != nil {
		return [32]byte{}, err
	}
	return keyIDV2(public), nil
}

// keyIDV2 is KeyID for a public key already known to be valid.
func keyIDV2(public []byte) [32]byte {
	hash := sha256.New()
	hash.Write([]byte(keyIDLabelV2))
	hash.Write(public)
	return [32]byte(hash.Sum(nil))
}

func hasTagV2(tagged []byte, suite byte) bool {
	return len(tagged) >= 2 && tagged[0] == VersionV2 && tagged[1] == suite
}

// boxPublicKeyV2 parses a tagged box public key. NewPublicKey makes
// FIPS 203's modulus check on the ML-KEM half and refuses a P-384 half
// that is not an uncompressed point on the curve.
func boxPublicKeyV2(public []byte) (hpke.PublicKey, error) {
	if !hasTagV2(public, SuiteSeal) || len(public) != BoxPublicKeyLenV2 {
		return nil, fmt.Errorf("rastrillo/crypto: not a v2 box public "+
			"key: need %d bytes beginning 02 01", BoxPublicKeyLenV2)
	}
	key, err := hpke.MLKEM1024P384().NewPublicKey(public[2:])
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: v2 box public key: %w",
			err)
	}
	return key, nil
}

// signPublicKeyV2 parses a tagged sign public key. Every 1,952-byte
// string decodes: FIPS 204 has no validity check beyond the length.
func signPublicKeyV2(public []byte) (*mldsa.PublicKey, error) {
	if !hasTagV2(public, SuiteSign) || len(public) != SignPublicKeyLenV2 {
		return nil, fmt.Errorf("rastrillo/crypto: not a v2 sign public "+
			"key: need %d bytes beginning 02 02", SignPublicKeyLenV2)
	}
	key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), public[2:])
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: v2 sign public key: %w",
			err)
	}
	return key, nil
}

func seedErrorV2(length int) error {
	return fmt.Errorf("rastrillo/crypto: a v2 seed must be %d bytes, got %d",
		SeedLenV2, length)
}
