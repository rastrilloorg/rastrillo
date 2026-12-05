package crypto

import (
	"crypto/mldsa"
	"crypto/rand"
	"errors"
	"fmt"
)

var errNoSignKeyV2 = errors.New("rastrillo/crypto: sign key is missing")

// SignV2 signs `message` with ML-DSA-65. It uses `context` as FIPS 204's
// context string: 1 to 255 bytes of printable ASCII with no space. It
// signs the message as given, with no digest made first. The result is 02
// 02 ‖ signature(3309).
//
// Signing is hedged: fresh randomness goes into every signature, so
// signing one message twice gives two signatures and both verify.
// Signature bytes therefore identify nothing. Only someone with the key
// can make a signature that verifies.
func SignV2(key *SignKey, context string, message []byte) ([]byte, error) {
	if !key.whole() {
		return nil, errNoSignKeyV2
	}
	if err := checkContextV2(context); err != nil {
		return nil, err
	}
	// Sign ignores its reader and hedges from the system's randomness.
	// It is given one all the same, so that a Go that came to read it
	// would still hedge.
	body, err := key.private.Sign(rand.Reader, message,
		&mldsa.Options{Context: context})
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: sign: %w", err)
	}
	signature := make([]byte, 0, SignatureLenV2)
	signature = append(signature, VersionV2, SuiteSign)
	return append(signature, body...), nil
}

// VerifyV2 reports whether `signature` verifies for `message` under
// `signPublic` and `context`. It returns false for anything malformed: a
// key or signature of another length or tag, or a context that `SignV2`
// would refuse.
//
// The key's tag chooses the algorithm, never the signature's, which only
// has to carry the same tag. A signature cannot make verification use a
// weaker suite than its key's.
func VerifyV2(
	signPublic []byte, context string, message, signature []byte,
) bool {
	public, err := signPublicKeyV2(signPublic)
	if err != nil {
		return false
	}
	if len(signature) != SignatureLenV2 ||
		signature[0] != signPublic[0] || signature[1] != signPublic[1] {
		return false
	}
	if checkContextV2(context) != nil {
		return false
	}
	options := &mldsa.Options{Context: context}
	return mldsa.Verify(public, message, signature[2:], options) == nil
}
