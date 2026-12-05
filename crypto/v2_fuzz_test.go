package crypto

import (
	"bytes"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"regexp"
	"slices"
	"testing"
)

// The fuzz targets of the spec's section 7, in its three kinds.
//
// Arbitrary input (FuzzOpenV2, FuzzVerifyV2, FuzzUnmarshalKeypairV2,
// FuzzPublicKeyV2): nothing panics, and each input gets the answer its
// shape alone decides. None says that arbitrary bytes fail to open or
// to verify, because bytes a fuzzer builds can be valid in their own
// right.
//
// Specified corruptions of a fixed valid object (the Corrupted and
// Another targets): these must be refused, and are the only rejection
// oracles here.
//
// Objects made afresh (FuzzSealV2ThenOpenV2, FuzzSignV2ThenVerifyV2):
// these must be accepted, by this package and by a second reading of
// the spec written below.

// contextPatternV2 is the context rule of the spec's section 1.4,
// written without checkContextV2.
var contextPatternV2 = regexp.MustCompile("^[!-~]{1,255}$")

// referenceInfoV2 and referenceAADV2 are section 1.4's two byte
// strings written a second time, sharing nothing with v2_seal.go, so
// that a mistake made the same way in SealV2 and OpenV2 has something
// to disagree with.
func referenceInfoV2(context string, recipientPublic []byte) []byte {
	var info bytes.Buffer
	info.WriteString("rastrillo/crypto/v2/seal")
	info.WriteByte(0)
	binary.Write(&info, binary.BigEndian, uint32(len(context)))
	info.WriteString(context)
	binary.Write(&info, binary.BigEndian, uint32(sha256.Size))
	id := sha256.New()
	id.Write([]byte("rastrillo/crypto/v2/key-id"))
	id.Write([]byte{0})
	id.Write(recipientPublic)
	return id.Sum(info.Bytes())
}

func referenceAADV2(enc, aad []byte) []byte {
	var framed bytes.Buffer
	framed.WriteString("rastrillo/crypto/v2/seal-aad")
	framed.WriteByte(0)
	framed.Write([]byte{0, 0, 0, 2, 0x02, 0x01})
	binary.Write(&framed, binary.BigEndian, uint32(len(enc)))
	framed.Write(enc)
	binary.Write(&framed, binary.BigEndian, uint32(len(aad)))
	framed.Write(aad)
	return framed.Bytes()
}

func referenceSealV2(
	t *testing.T, recipientPublic []byte, context string,
	aad, plaintext []byte,
) []byte {
	t.Helper()
	public, err := hpke.MLKEM1024P384().NewPublicKey(recipientPublic[2:])
	if err != nil {
		t.Fatal(err)
	}
	enc, sender, err := hpke.NewSender(public, hpke.HKDFSHA256(),
		hpke.AES256GCM(), referenceInfoV2(context, recipientPublic))
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := sender.Seal(referenceAADV2(enc, aad), plaintext)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Concat([]byte{0x02, 0x01}, enc, ciphertext)
}

func referenceOpenV2(
	t *testing.T, key *BoxKey, context string, aad, sealed []byte,
) ([]byte, error) {
	t.Helper()
	private, err := hpke.MLKEM1024P384().NewPrivateKey(key.Seed())
	if err != nil {
		t.Fatal(err)
	}
	enc, ciphertext := sealed[2:2+1665], sealed[2+1665:]
	recipient, err := hpke.NewRecipient(enc, private, hpke.HKDFSHA256(),
		hpke.AES256GCM(), referenceInfoV2(context, key.Public()))
	if err != nil {
		return nil, err
	}
	return recipient.Open(referenceAADV2(enc, aad), ciphertext)
}

func TestTheSecondFramingIsTheGoldenFraming(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Seal {
		key := golden.boxKey(t, vector.Recipient)
		info := referenceInfoV2(vector.Context, key.Public())
		aad := referenceAADV2(unhex(t, vector.Enc), unhex(t, vector.AAD))
		if !bytes.Equal(info, unhex(t, vector.Info)) ||
			!bytes.Equal(aad, unhex(t, vector.AEADAAD)) {
			t.Errorf("%s: the second framing is not the vector's",
				vector.Name)
		}
	}
}

// shapeErrorV2 is the error OpenV2 owes an input for its shape alone,
// in the order of the spec's section 1.5, or nil if the answer depends
// on the key.
func shapeErrorV2(context string, aad, sealed []byte) error {
	switch {
	case !contextPatternV2.MatchString(context):
		return errContextV2
	case len(aad) > 65536:
		return errAADV2
	case len(sealed) < 2:
		return errOpenV2
	case sealed[0] != 0x02 || sealed[1] != 0x01:
		return ErrUnsupportedV2
	case len(sealed) < 2+1665+16:
		return errOpenV2
	case len(sealed) > 2+1665+16+16<<20:
		return ErrTooLargeV2
	}
	return nil
}

func FuzzOpenV2(f *testing.F) {
	golden := loadGoldenV2(f)
	key := golden.boxKey(f, "box-a")
	for _, vector := range golden.Seal {
		f.Add(vector.Context, unhex(f, vector.AAD), unhex(f, vector.Sealed))
	}
	for _, vector := range golden.OpenRefused {
		f.Add(vector.Context, unhex(f, vector.AAD), unhex(f, vector.Sealed))
	}
	for _, vector := range golden.ContextsRefused {
		f.Add(vector.Context, []byte(nil), unhex(f, golden.Seal[0].Sealed))
	}
	f.Add("example/grant/v2", []byte(nil), []byte(nil))
	f.Add("example/grant/v2", []byte(nil), []byte{0x02})
	f.Add("example/grant/v2", []byte(nil), []byte{0x03, 0x01})
	f.Fuzz(func(t *testing.T, context string, aad, sealed []byte) {
		opened, err := OpenV2(key, context, aad, sealed)
		want := shapeErrorV2(context, aad, sealed)
		switch {
		case want != nil && (err != want || opened != nil):
			t.Fatalf("OpenV2 gave %v for a shape that is owed %v", err,
				want)
		case want == nil && err != nil && err != errOpenV2:
			t.Fatalf("OpenV2 gave %v for a well-shaped envelope", err)
		case err == nil && len(opened) != len(sealed)-SealOverheadV2:
			t.Fatalf("%d sealed bytes opened to %d", len(sealed),
				len(opened))
		}
	})
}

func FuzzVerifyV2(f *testing.F) {
	golden := loadGoldenV2(f)
	for _, vector := range golden.Sign {
		if len(vector.Message) > 2*4096 {
			continue
		}
		f.Add(golden.signKey(f, vector.Key).Public(), vector.Context,
			unhex(f, vector.Message), unhex(f, vector.Signature))
	}
	for _, vector := range golden.VerifyRefused {
		f.Add(unhex(f, vector.Public), vector.Context,
			unhex(f, vector.Message), unhex(f, vector.Signature))
	}
	f.Add([]byte(nil), "", []byte(nil), []byte(nil))
	f.Fuzz(func(
		t *testing.T, public []byte, context string,
		message, signature []byte,
	) {
		got := VerifyV2(public, context, message, signature)
		// The same answer from crypto/mldsa, with the tags and lengths
		// of the spec's section 2 checked here a second time.
		want := false
		if len(public) == 2+1952 && len(signature) == 2+3309 &&
			bytes.Equal(public[:2], []byte{0x02, 0x02}) &&
			bytes.Equal(signature[:2], public[:2]) &&
			contextPatternV2.MatchString(context) {
			key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), public[2:])
			want = err == nil && mldsa.Verify(key, message, signature[2:],
				&mldsa.Options{Context: context}) == nil
		}
		if got != want {
			t.Fatalf("VerifyV2 answered %v where crypto/mldsa and the "+
				"tag rule answer %v", got, want)
		}
	})
}

// FuzzUnmarshalKeypairV2: whatever loads is exactly what
// MarshalKeypairV2 writes for it, and v1's reader does not load it too.
func FuzzUnmarshalKeypairV2(f *testing.F) {
	golden := loadGoldenV2(f)
	valid := golden.KeypairJSON.Valid[0].JSON
	f.Add([]byte(valid))
	for _, vector := range golden.KeypairJSON.Refused {
		f.Add([]byte(vector.JSON))
	}
	for _, document := range keypairVariantsV2(valid) {
		f.Add([]byte(document))
	}
	f.Fuzz(func(t *testing.T, document []byte) {
		keypair, err := UnmarshalKeypairV2(document)
		if err != nil {
			if keypair != nil {
				t.Fatal("an error came with a keypair")
			}
			return
		}
		written, err := MarshalKeypairV2(keypair)
		if err != nil || !bytes.Equal(written, document) {
			t.Fatalf("a document loaded that is not what "+
				"MarshalKeypairV2 writes for it (%v)", err)
		}
		if _, err := UnmarshalKeypair(document); err == nil {
			t.Fatal("UnmarshalKeypair (v1) loads the document as well")
		}
	})
}

// FuzzPublicKeyV2: a byte string is a box key, a sign key or neither,
// by the standard library's own parsers and the tags; KeyID, SealV2
// and VerifyV2 must all take it for the same thing, and what is taken
// must be the key's one encoding.
func FuzzPublicKeyV2(f *testing.F) {
	golden := loadGoldenV2(f)
	for _, vector := range golden.Keys.Box {
		f.Add(unhex(f, vector.Public))
	}
	for _, vector := range golden.Keys.Sign {
		f.Add(unhex(f, vector.Public))
	}
	for _, vector := range golden.PublicKeysAccepted {
		f.Add(unhex(f, vector.Public))
	}
	for _, vector := range golden.PublicKeysRefused {
		f.Add(unhex(f, vector.Public))
	}
	signed := golden.signCase(f, "sign-short")
	message := unhex(f, signed.Message)
	signature := unhex(f, signed.Signature)
	f.Fuzz(func(t *testing.T, public []byte) {
		isBox, isSign := false, false
		if len(public) == 2+1665 && public[0] == 0x02 && public[1] == 0x01 {
			key, err := hpke.MLKEM1024P384().NewPublicKey(public[2:])
			isBox = err == nil
			if isBox && !bytes.Equal(key.Bytes(), public[2:]) {
				t.Fatal("a box key was read from bytes that are not " +
					"its encoding")
			}
		}
		if len(public) == 2+1952 && public[0] == 0x02 && public[1] == 0x02 {
			key, err := mldsa.NewPublicKey(mldsa.MLDSA65(), public[2:])
			isSign = err == nil
			if isSign && !bytes.Equal(key.Bytes(), public[2:]) {
				t.Fatal("a sign key was read from bytes that are not " +
					"its encoding")
			}
		}
		id, err := KeyID(public)
		if (err == nil) != (isBox || isSign) {
			t.Fatalf("KeyID: %v, for a box key: %v, a sign key: %v", err,
				isBox, isSign)
		}
		if err == nil && id != sha256.Sum256(slices.Concat(
			[]byte("rastrillo/crypto/v2/key-id\x00"), public)) {
			t.Fatal("KeyID is not the hash the spec defines")
		}
		_, err = SealV2(public, "example/grant/v2", nil, nil)
		if (err == nil) != isBox {
			t.Fatalf("SealV2: %v, for a box key: %v", err, isBox)
		}
		if VerifyV2(public, signed.Context, message, signature) &&
			!isSign {
			t.Fatal("VerifyV2 verified under what is not a sign key")
		}
	})
}

// FuzzOpenV2Corrupted: one bit flipped, a cut or an added byte, of a
// golden envelope, is refused.
func FuzzOpenV2Corrupted(f *testing.F) {
	golden := loadGoldenV2(f)
	type fixed struct {
		key         *BoxKey
		aad, sealed []byte
	}
	var envelopes []fixed
	for index, vector := range golden.Seal {
		sealed := unhex(f, vector.Sealed)
		envelopes = append(envelopes, fixed{
			golden.boxKey(f, vector.Recipient), unhex(f, vector.AAD), sealed,
		})
		// A bit in each part: the version, the suite, the ML-KEM
		// ciphertext's ends, the point's prefix, X and Y, the first
		// byte after enc, and the tag's ends.
		length := uint32(len(sealed))
		point := uint32(2+1568) * 8
		for _, bit := range []uint32{
			0, 8, 16, point - 1, point, point + 8, point + 49*8,
			1667 * 8, (length - 16) * 8, length*8 - 1,
		} {
			f.Add(uint8(index), uint8(flipABit), bit, byte(0))
		}
		for _, short := range []uint32{0, 1, 2, 1667, 1682, length - 1} {
			f.Add(uint8(index), uint8(cutShort), short, byte(0))
		}
		f.Add(uint8(index), uint8(addAByte), uint32(0), byte(0))
	}
	f.Fuzz(func(
		t *testing.T, vector, kind uint8, position uint32, value byte,
	) {
		chosen := int(vector) % len(envelopes)
		envelope := envelopes[chosen]
		changed, ok := corruptedV2(envelope.sealed, kind, position, value)
		if !ok {
			return
		}
		openMustRefuseV2(t, envelope.key, golden.Seal[chosen],
			envelope.aad, changed,
			describeCorruptionV2(kind, position, value))
	})
}

// FuzzOpenV2UnderAnotherContextOrAAD: a golden envelope opens under the
// context and AAD it was sealed with, and under no other.
func FuzzOpenV2UnderAnotherContextOrAAD(f *testing.F) {
	golden := loadGoldenV2(f)
	type fixed struct {
		key                    *BoxKey
		aad, sealed, plaintext []byte
	}
	var envelopes []fixed
	for index, vector := range golden.Seal {
		aad := unhex(f, vector.AAD)
		envelopes = append(envelopes, fixed{
			golden.boxKey(f, vector.Recipient), aad,
			unhex(f, vector.Sealed), unhex(f, vector.Plaintext),
		})
		f.Add(uint8(index), vector.Context, aad)
		f.Add(uint8(index), vector.Context, append(bytes.Clone(aad), 0))
		f.Add(uint8(index), vector.Context+"/", aad)
		f.Add(uint8(index), vector.Context[1:], aad)
		f.Add(uint8(index), string(aad), []byte(vector.Context))
	}
	f.Fuzz(func(t *testing.T, vector uint8, context string, aad []byte) {
		chosen := int(vector) % len(envelopes)
		envelope, name := envelopes[chosen], golden.Seal[chosen].Name
		opened, err := OpenV2(envelope.key, context, aad, envelope.sealed)
		same := context == golden.Seal[chosen].Context &&
			bytes.Equal(aad, envelope.aad)
		want := shapeErrorV2(context, aad, envelope.sealed)
		if want == nil && !same {
			want = errOpenV2
		}
		if err != want {
			t.Fatalf("%s under context %q and %d bytes of AAD: OpenV2 "+
				"gave %v, want %v", name, context, len(aad), err, want)
		}
		if same && !bytes.Equal(opened, envelope.plaintext) {
			t.Fatalf("%s opened to other bytes", name)
		}
	})
}

// FuzzVerifyV2Corrupted: one bit flipped, a cut or an added byte, in a
// golden signature, in its message or in its key, is refused.
func FuzzVerifyV2Corrupted(f *testing.F) {
	golden := loadGoldenV2(f)
	var signed [][signedPartCount][]byte
	for index, vector := range golden.Sign {
		parts := signedPartsV2(f, golden, vector)
		signed = append(signed, parts)
		for part := range uint8(signedPartCount) {
			f.Add(uint8(index), part, uint8(addAByte), uint32(0), byte(0))
			length := uint32(len(parts[part]))
			if length == 0 {
				continue
			}
			for _, bit := range []uint32{
				0, 8, 16, length * 4, length*8 - 1,
			} {
				f.Add(uint8(index), part, uint8(flipABit), bit, byte(0))
			}
			f.Add(uint8(index), part, uint8(cutShort), length-1, byte(0))
		}
	}
	f.Fuzz(func(
		t *testing.T, vector, part, kind uint8, position uint32,
		value byte,
	) {
		chosen := int(vector) % len(signed)
		tuple := signed[chosen]
		part %= signedPartCount
		changed, ok := corruptedV2(tuple[part], kind, position, value)
		if !ok {
			return
		}
		tuple[part] = changed
		if VerifyV2(tuple[keyPart], golden.Sign[chosen].Context,
			tuple[messagePart], tuple[signaturePart]) {
			t.Fatalf("%s, the %s with %s: VerifyV2 answered true",
				golden.Sign[chosen].Name, signedPartNamesV2[part],
				describeCorruptionV2(kind, position, value))
		}
	})
}

// FuzzVerifyV2UnderAnotherContext: a golden signature verifies under
// the context it was made with, and under no other.
func FuzzVerifyV2UnderAnotherContext(f *testing.F) {
	golden := loadGoldenV2(f)
	var signed [][signedPartCount][]byte
	for index, vector := range golden.Sign {
		signed = append(signed, signedPartsV2(f, golden, vector))
		f.Add(uint8(index), vector.Context)
		for _, context := range otherContextsV2(vector.Context)[:4] {
			f.Add(uint8(index), context)
		}
		f.Add(uint8(index), "")
	}
	f.Fuzz(func(t *testing.T, vector uint8, context string) {
		chosen := int(vector) % len(signed)
		tuple := signed[chosen]
		got := VerifyV2(tuple[keyPart], context, tuple[messagePart],
			tuple[signaturePart])
		if want := context == golden.Sign[chosen].Context; got != want {
			t.Fatalf("%s under context %q: VerifyV2 answered %v",
				golden.Sign[chosen].Name, context, got)
		}
	})
}

// sealShapeErrorV2 is the error SealV2 owes its inputs for their shape
// alone, in the order it checks them, or nil if it must seal: the
// context, then the AAD, then the plaintext. The recipient's key comes
// last, and here it is always a golden one.
func sealShapeErrorV2(context string, aad, plaintext []byte) error {
	switch {
	case !contextPatternV2.MatchString(context):
		return errContextV2
	case len(aad) > 65536:
		return errAADV2
	case len(plaintext) > 16<<20:
		return ErrTooLargeV2
	}
	return nil
}

// FuzzSealV2ThenOpenV2: an envelope sealed afresh opens, here and by
// the second framing, and one the second framing sealed opens here.
// These are valid objects made independently of the golden ones, and
// accepting them is the property. Inputs SealV2 must refuse get the
// error their shape is owed and no envelope, and go no further.
func FuzzSealV2ThenOpenV2(f *testing.F) {
	golden := loadGoldenV2(f)
	keys := []*BoxKey{golden.boxKey(f, "box-a"), golden.boxKey(f, "box-b"),
		golden.boxKey(f, "box-c")}
	for index, vector := range golden.Seal {
		if len(vector.Plaintext) > 2*256 {
			continue
		}
		f.Add(uint8(index), vector.Context, unhex(f, vector.AAD),
			unhex(f, vector.Plaintext))
	}
	f.Add(uint8(0), "bad context", []byte(nil), []byte(nil))
	// Both limits and their neighbours, since no fuzzer walks to a
	// boundary 16 MiB out. Then two inputs that break more than one
	// rule, which hold SealV2 to the order it checks them in.
	context := "example/grant/v2"
	filler := bytes.Repeat([]byte("a"), 16<<20+1)
	for _, length := range []int{65535, 65536, 65537} {
		f.Add(uint8(0), context, filler[:length], []byte("sealed"))
	}
	for _, length := range []int{16<<20 - 1, 16 << 20, 16<<20 + 1} {
		f.Add(uint8(1), context, []byte(nil), filler[:length])
	}
	f.Add(uint8(2), "bad context", filler[:65537], filler[:16<<20+1])
	f.Add(uint8(2), context, filler[:65537], filler[:16<<20+1])
	f.Fuzz(func(
		t *testing.T, recipient uint8, context string,
		aad, plaintext []byte,
	) {
		key := keys[int(recipient)%len(keys)]
		sealed, err := SealV2(key.Public(), context, aad, plaintext)
		if want := sealShapeErrorV2(context, aad, plaintext); want != nil {
			if err != want || sealed != nil {
				t.Fatalf("SealV2 under context %q, with %d bytes of "+
					"AAD and %d of plaintext, gave %d bytes and %v; "+
					"it owes %v", context, len(aad), len(plaintext),
					len(sealed), err, want)
			}
			return
		}
		if err != nil || len(sealed) != len(plaintext)+SealOverheadV2 {
			t.Fatalf("SealV2 of %d bytes with %d of AAD: %d bytes and %v",
				len(plaintext), len(aad), len(sealed), err)
		}
		made := referenceSealV2(t, key.Public(), context, aad, plaintext)
		for name, envelope := range map[string][]byte{
			"SealV2's envelope": sealed, "the second framing's": made,
		} {
			opened, err := OpenV2(key, context, aad, envelope)
			if err != nil || !bytes.Equal(opened, plaintext) {
				t.Fatalf("OpenV2 of %s: %v", name, err)
			}
		}
		opened, err := referenceOpenV2(t, key, context, aad, sealed)
		if err != nil || !bytes.Equal(opened, plaintext) {
			t.Fatalf("the second framing cannot open SealV2's "+
				"envelope: %v", err)
		}
	})
}

// FuzzSignV2ThenVerifyV2: a signature made afresh verifies, here and
// in crypto/mldsa, and one crypto/mldsa made verifies here. Hedged
// signing gives new bytes each time, and every one of them is valid.
func FuzzSignV2ThenVerifyV2(f *testing.F) {
	golden := loadGoldenV2(f)
	keys := []*SignKey{golden.signKey(f, "sign-a"),
		golden.signKey(f, "sign-b"), golden.signKey(f, "sign-c")}
	for index, vector := range golden.Sign {
		if len(vector.Message) > 2*256 {
			continue
		}
		f.Add(uint8(index), vector.Context, unhex(f, vector.Message))
	}
	f.Add(uint8(0), "bad context", []byte(nil))
	f.Fuzz(func(
		t *testing.T, signer uint8, context string, message []byte,
	) {
		key := keys[int(signer)%len(keys)]
		signature, err := SignV2(key, context, message)
		if !contextPatternV2.MatchString(context) {
			if err != errContextV2 || signature != nil {
				t.Fatalf("SignV2 under context %q gave %v", context, err)
			}
			return
		}
		if err != nil || len(signature) != SignatureLenV2 {
			t.Fatalf("SignV2: %d bytes and %v", len(signature), err)
		}
		options := &mldsa.Options{Context: context}
		body, err := key.private.Sign(rand.Reader, message, options)
		if err != nil {
			t.Fatal(err)
		}
		made := slices.Concat([]byte{0x02, 0x02}, body)
		if !VerifyV2(key.Public(), context, message, signature) ||
			!VerifyV2(key.Public(), context, message, made) {
			t.Fatal("VerifyV2 refuses a signature made afresh")
		}
		public, err := mldsa.NewPublicKey(mldsa.MLDSA65(),
			key.Public()[2:])
		if err != nil {
			t.Fatal(err)
		}
		if err := mldsa.Verify(public, message, signature[2:],
			options); err != nil {
			t.Fatalf("crypto/mldsa refuses SignV2's signature: %v", err)
		}
	})
}
