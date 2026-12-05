package crypto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/mlkem"
	"crypto/sha3"
	"testing"
)

// TestGoldenKEMVectorsAreWhatCryptoHPKEDecapsulates runs the file's
// kem section, MLKEM1024-P384 with no tags, through the crypto/hpke
// that OpenV2 calls. The section is the JavaScript backends' admission
// test (spec 5.2); here it holds Go to the same known answers, the
// exact secret of ML-KEM's implicit rejection among them.
func TestGoldenKEMVectorsAreWhatCryptoHPKEDecapsulates(t *testing.T) {
	golden := loadGoldenV2(t)
	info := []byte("rastrillo kem test")
	for _, vector := range golden.KEM {
		private, err := hpke.MLKEM1024P384().NewPrivateKey(
			unhex(t, vector.Seed))
		if err != nil {
			t.Fatalf("%s: NewPrivateKey: %v", vector.Name, err)
		}
		if !bytes.Equal(private.PublicKey().Bytes(),
			unhex(t, vector.Public)) {
			t.Errorf("%s: the seed gives another public key",
				vector.Name)
		}
		decapsulated := func(enc []byte) ([]byte, error) {
			recipient, err := hpke.NewRecipient(enc, private,
				hpke.HKDFSHA256(), hpke.AES256GCM(), info)
			if err != nil {
				return nil, err
			}
			return recipient.Export("probe", 32)
		}
		probe := func(sharedSecret string) []byte {
			return newHPKEScheduleV2(t, unhex(t, sharedSecret),
				info).probe(t)
		}
		got, err := decapsulated(unhex(t, vector.Enc))
		if err != nil || !bytes.Equal(got, probe(vector.SharedSecret)) {
			t.Errorf("%s: enc does not decapsulate to shared_secret "+
				"(%v)", vector.Name, err)
		}
		for _, changed := range vector.Decapsulate {
			got, err := decapsulated(unhex(t, changed.Enc))
			switch {
			case changed.Error && err == nil:
				t.Errorf("%s, %s: decapsulates, and must be refused",
					vector.Name, changed.Why)
			case changed.Error:
			case err != nil:
				t.Errorf("%s, %s: %v, and must give another secret",
					vector.Name, changed.Why, err)
			case changed.SharedSecret == vector.SharedSecret:
				t.Errorf("%s, %s: the file gives the same secret",
					vector.Name, changed.Why)
			case !bytes.Equal(got, probe(changed.SharedSecret)):
				t.Errorf("%s, %s: not the secret the file records",
					vector.Name, changed.Why)
			}
		}
	}
}

// TestGoldenKEMHalvesCombineAsTheDraftSays makes the shared secret
// again from its two halves, each from its own package, and the
// combiner of draft-irtf-cfrg-concrete-hybrid-kems-04: SHA3-256 over
// the ML-KEM secret, the P-384 X coordinate alone, the ephemeral point,
// the recipient's point and the label.
func TestGoldenKEMHalvesCombineAsTheDraftSays(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.KEM {
		enc := unhex(t, vector.Enc)
		decapsulation, err := mlkem.NewDecapsulationKey1024(
			unhex(t, vector.MLKEMSeed))
		if err != nil {
			t.Fatal(err)
		}
		postQuantum, err := decapsulation.Decapsulate(enc[:1568])
		if err != nil || !bytes.Equal(postQuantum,
			unhex(t, vector.MLKEMSharedSecret)) {
			t.Errorf("%s: the ML-KEM half (%v)", vector.Name, err)
		}
		scalar, err := ecdh.P384().NewPrivateKey(
			unhex(t, vector.P384Scalar))
		if err != nil {
			t.Fatal(err)
		}
		point, err := ecdh.P384().NewPublicKey(enc[1568:])
		if err != nil {
			t.Fatal(err)
		}
		traditional, err := scalar.ECDH(point)
		if err != nil || !bytes.Equal(traditional,
			unhex(t, vector.P384SharedSecret)) {
			t.Errorf("%s: the P-384 half (%v)", vector.Name, err)
		}
		combiner := sha3.New256()
		combiner.Write(postQuantum)
		combiner.Write(traditional)
		combiner.Write(enc[1568:])
		combiner.Write(scalar.PublicKey().Bytes())
		combiner.Write([]byte("MLKEM1024-P384"))
		if !bytes.Equal(combiner.Sum(nil), unhex(t, vector.SharedSecret)) {
			t.Errorf("%s: the combiner does not give shared_secret",
				vector.Name)
		}
		public := append(decapsulation.EncapsulationKey().Bytes(),
			scalar.PublicKey().Bytes()...)
		if !bytes.Equal(public, unhex(t, vector.Public)) {
			t.Errorf("%s: the halves do not give the public key",
				vector.Name)
		}
	}
}

// TestGoldenSeedExpansionIsSHAKE256ReadInOrder: a box seed's
// SHAKE256 output is the ML-KEM seed and then the P-384 scalar, and
// those two give the public key BoxKeyFromSeed gives.
func TestGoldenSeedExpansionIsSHAKE256ReadInOrder(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Keys.Box {
		stream := make([]byte, 64+48)
		shake := sha3.NewSHAKE256()
		shake.Write(unhex(t, vector.Seed))
		shake.Read(stream)
		if !bytes.Equal(stream[:64], unhex(t, vector.MLKEMSeed)) ||
			!bytes.Equal(stream[64:], unhex(t, vector.P384Scalar)) {
			t.Errorf("%s: SHAKE256(seed) is not mlkem_seed ‖ "+
				"p384_scalar", vector.Name)
		}
		public := expandedPublicKeyV2(t, stream[:64], stream[64:])
		if !bytes.Equal(public, golden.boxKey(t, vector.Name).Public()[2:]) {
			t.Errorf("%s: the expanded halves are not the box key",
				vector.Name)
		}
	}
}

// TestGoldenScalarRejectionStreamsAgreeWithGosRangeRule is all Go can
// say about the scalar_rejection section. The expansion is inside
// crypto/hpke, which takes no stream, so these streams cannot be put
// through BoxKeyFromSeed. What is checked is the rule its loop rests
// on: ecdh.P384 refuses exactly the candidates the file calls rejected,
// and the first it takes gives the file's public key.
func TestGoldenScalarRejectionStreamsAgreeWithGosRangeRule(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.ScalarRejection {
		stream := unhex(t, vector.Stream)
		rejected, at := 0, 64
		for ; at+48 <= len(stream); at += 48 {
			if _, err := ecdh.P384().NewPrivateKey(stream[at : at+48]); err ==
				nil {
				break
			}
			rejected++
		}
		if at+48 > len(stream) {
			t.Errorf("%s: no candidate in the stream is in range",
				vector.Name)
			continue
		}
		if rejected != vector.Rejected ||
			!bytes.Equal(stream[at:at+48], unhex(t, vector.P384Scalar)) ||
			!bytes.Equal(stream[:64], unhex(t, vector.MLKEMSeed)) {
			t.Errorf("%s: Go rejects %d candidates, and the file %d",
				vector.Name, rejected, vector.Rejected)
		}
		public := expandedPublicKeyV2(t, stream[:64], stream[at:at+48])
		if !bytes.Equal(public, unhex(t, vector.Public)) {
			t.Errorf("%s: the halves do not give the public key",
				vector.Name)
		}
	}
}

// expandedPublicKeyV2 is the untagged public key of an ML-KEM-1024
// seed and a P-384 scalar: the encapsulation key, then the point.
func expandedPublicKeyV2(t *testing.T, mlkemSeed, scalar []byte) []byte {
	t.Helper()
	decapsulation, err := mlkem.NewDecapsulationKey1024(mlkemSeed)
	if err != nil {
		t.Fatal(err)
	}
	private, err := ecdh.P384().NewPrivateKey(scalar)
	if err != nil {
		t.Fatal(err)
	}
	return append(decapsulation.EncapsulationKey().Bytes(),
		private.PublicKey().Bytes()...)
}
