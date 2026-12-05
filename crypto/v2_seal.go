package crypto

import (
	"crypto/hpke"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	sealInfoLabelV2 = "rastrillo/crypto/v2/seal\x00"
	sealAADLabelV2  = "rastrillo/crypto/v2/seal-aad\x00"
)

// errOpenV2 is every way an envelope fails once its tag is known. It is
// one error so that it never says which of the key, the context, the
// AAD and the bytes was wrong.
var errOpenV2 = errors.New("rastrillo/crypto: cannot open: wrong key, " +
	"context or AAD, or the sealed bytes were changed")

var errAADV2 = errors.New("rastrillo/crypto: AAD is over 65,536 bytes")

var errNoBoxKeyV2 = errors.New("rastrillo/crypto: box key is missing")

// SealV2 seals plaintext so that only the holder of the BoxKey that
// recipientPublic belongs to can open it. recipientPublic is a tagged box
// public key. It is HPKE in base mode, one
// fresh encapsulation for one message, and it returns
// 02 01 ‖ enc(1665) ‖ ciphertext: SealOverheadV2 bytes more than the
// plaintext.
//
// The `context` names what the envelope is for and has 1 to 255 bytes of
// printable ASCII with no space. `aad` is neither sealed nor sent. Give
// `OpenV2` the same bytes, at most 65,536 of them, or it refuses. A
// plaintext over 16 MiB is `ErrTooLargeV2`. `SealV2` checks `context`,
// `aad`, and plaintext size in that order, then checks the recipient's
// key.
//
// Anybody can seal to a public key, so an envelope says nothing about
// who made it. Where that matters, sign inside it: the package doc
// says how.
func SealV2(
	recipientPublic []byte, context string, aad, plaintext []byte,
) ([]byte, error) {
	if err := checkSealInputsV2(context, aad); err != nil {
		return nil, err
	}
	if len(plaintext) > maxPlaintextV2 {
		return nil, ErrTooLargeV2
	}
	recipient, err := boxPublicKeyV2(recipientPublic)
	if err != nil {
		return nil, err
	}
	enc, sender, err := hpke.NewSender(recipient, hpke.HKDFSHA256(),
		hpke.AES256GCM(), sealInfoV2(context, recipientPublic))
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: seal: %w", err)
	}
	ciphertext, err := sender.Seal(sealAADV2(enc, aad), plaintext)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/crypto: seal: %w", err)
	}
	sealed := make([]byte, 0, SealOverheadV2+len(plaintext))
	sealed = append(sealed, VersionV2, SuiteSeal)
	sealed = append(sealed, enc...)
	return append(sealed, ciphertext...), nil
}

// OpenV2 opens an envelope that SealV2 sealed to key's public key,
// given the context and aad it was sealed with.
//
// It refuses in this order and stops at the first case that applies:
//
//  1. No key: `key` is nil or was not made by a constructor.
//  2. A context that is not 1 to 255 bytes of printable ASCII with no
//     space. This is its form only: a well-formed context that is not
//     the one sealed with is 7.
//  3. An aad over 65,536 bytes.
//  4. Fewer than two bytes of envelope: the error of 7.
//  5. Two tag bytes that are not 02 01: ErrUnsupportedV2.
//  6. An envelope shorter than `SealOverheadV2`: the error of 7. An
//     envelope too long to hold 16 MiB: `ErrTooLargeV2`.
//  7. Anything else. This is one error, which does not say whether the
//     key, the context, the AAD or the envelope was wrong. A changed byte
//     ends here unless an earlier step refuses it first: a changed tag
//     byte gets ErrUnsupportedV2 at step 5.
//
// Steps 1 to 3 each have their own error, which says what to fix. Steps 1
// to 6 do no work with the key.
//
// Step 5 reads the tag bytes before anything is authenticated, so
// ErrUnsupportedV2 proves nothing about who wrote them: treat it as "this
// may need a newer version", never as proof that a newer version made the
// envelope. An envelope that opens has had its tag authenticated, because
// 02 01 is part of the AAD.
func OpenV2(
	key *BoxKey, context string, aad, sealed []byte,
) ([]byte, error) {
	if !key.whole() {
		return nil, errNoBoxKeyV2
	}
	if err := checkSealInputsV2(context, aad); err != nil {
		return nil, err
	}
	enc, ciphertext, err := splitSealedV2(sealed)
	if err != nil {
		return nil, err
	}
	// NewRecipient refuses a P-384 half that is not an uncompressed
	// point on the curve. A changed ML-KEM half is not an error there:
	// it gives another secret, and the AEAD refuses below.
	recipient, err := hpke.NewRecipient(enc, key.private, hpke.HKDFSHA256(),
		hpke.AES256GCM(), sealInfoV2(context, key.public))
	if err != nil {
		return nil, errOpenV2
	}
	plaintext, err := recipient.Open(sealAADV2(enc, aad), ciphertext)
	if err != nil {
		return nil, errOpenV2
	}
	return plaintext, nil
}

func checkSealInputsV2(context string, aad []byte) error {
	if err := checkContextV2(context); err != nil {
		return err
	}
	if len(aad) > maxAADV2 {
		return errAADV2
	}
	return nil
}

// splitSealedV2 reads the tag and the lengths, before any key work.
// Fewer than two bytes hold no version to call unsupported, so they
// are refused as any other malformed envelope is.
func splitSealedV2(sealed []byte) (enc, ciphertext []byte, err error) {
	if len(sealed) < 2 {
		return nil, nil, errOpenV2
	}
	if !hasTagV2(sealed, SuiteSeal) {
		return nil, nil, ErrUnsupportedV2
	}
	if len(sealed) < SealOverheadV2 {
		return nil, nil, errOpenV2
	}
	if len(sealed) > SealOverheadV2+maxPlaintextV2 {
		return nil, nil, ErrTooLargeV2
	}
	return sealed[2 : 2+encLenV2], sealed[2+encLenV2:], nil
}

// sealInfoV2 is HPKE's info: the context and the id of the whole
// recipient key, so the key schedule differs for each of them.
//
//	"rastrillo/crypto/v2/seal" ‖ 00 ‖ be32(len(context)) ‖ context
//	‖ be32(32) ‖ key id
func sealInfoV2(context string, recipientPublic []byte) []byte {
	id := keyIDV2(recipientPublic)
	info := make([]byte, 0, len(sealInfoLabelV2)+4+len(context)+4+len(id))
	info = append(info, sealInfoLabelV2...)
	info = appendFramedV2(info, []byte(context))
	return appendFramedV2(info, id[:])
}

// sealAADV2 is the AEAD's associated data: the tag, enc and the
// caller's AAD. The KEM already binds enc. It is bound here as well so
// that an envelope having one spelling can be read off this function:
// v1 bound its ephemeral point to nothing (#419).
//
//	"rastrillo/crypto/v2/seal-aad" ‖ 00 ‖ be32(2) ‖ 02 01
//	‖ be32(1665) ‖ enc ‖ be32(len(aad)) ‖ aad
func sealAADV2(enc, aad []byte) []byte {
	framed := make([]byte, 0, len(sealAADLabelV2)+4+2+4+len(enc)+4+len(aad))
	framed = append(framed, sealAADLabelV2...)
	framed = appendFramedV2(framed, []byte{VersionV2, SuiteSeal})
	framed = appendFramedV2(framed, enc)
	return appendFramedV2(framed, aad)
}

// appendFramedV2 appends part behind its length as four big-endian
// bytes, so no two lists of parts give the same bytes.
func appendFramedV2(framed, part []byte) []byte {
	framed = binary.BigEndian.AppendUint32(framed, uint32(len(part)))
	return append(framed, part...)
}
