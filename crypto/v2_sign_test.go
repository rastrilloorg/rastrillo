package crypto

import (
	"bytes"
	"crypto/mldsa"
	"testing"
)

// TestVerifyV2TakesEveryGoldenSignature also makes each one again with
// SignDeterministic, reached on the key directly: the package offers no
// deterministic signing, and this is the one place it is wanted.
func TestVerifyV2TakesEveryGoldenSignature(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Sign {
		key := golden.signKey(t, vector.Key)
		message := unhex(t, vector.Message)
		signature := unhex(t, vector.Signature)
		if len(signature) != SignatureLenV2 {
			t.Errorf("%s: the signature is %d bytes", vector.Name,
				len(signature))
		}
		if !VerifyV2(key.Public(), vector.Context, message, signature) {
			t.Errorf("%s: VerifyV2 refuses the golden signature",
				vector.Name)
		}
		body, err := key.private.SignDeterministic(message,
			&mldsa.Options{Context: vector.Context})
		if err != nil {
			t.Fatalf("%s: SignDeterministic: %v", vector.Name, err)
		}
		again := append([]byte{VersionV2, SuiteSign}, body...)
		if !bytes.Equal(again, signature) {
			t.Errorf("%s: the deterministic signature is not the "+
				"golden one", vector.Name)
		}
	}
}

func TestVerifyV2RefusesEveryGoldenRefusal(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.VerifyRefused {
		if VerifyV2(unhex(t, vector.Public), vector.Context,
			unhex(t, vector.Message), unhex(t, vector.Signature)) {
			t.Errorf("%s (from %s): VerifyV2 answered true", vector.Why,
				vector.Base)
		}
	}
}

// TestSignV2IsHedged: two signatures of one message differ, neither is
// the deterministic one, and all verify. A signature's bytes identify
// nothing, which is why no oracle here compares them.
func TestSignV2IsHedged(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Sign {
		key := golden.signKey(t, vector.Key)
		message := unhex(t, vector.Message)
		first, err := SignV2(key, vector.Context, message)
		if err != nil {
			t.Fatalf("%s: SignV2: %v", vector.Name, err)
		}
		second, err := SignV2(key, vector.Context, message)
		if err != nil {
			t.Fatalf("%s: SignV2: %v", vector.Name, err)
		}
		known := unhex(t, vector.Signature)
		if bytes.Equal(first, second) || bytes.Equal(first, known) ||
			bytes.Equal(second, known) {
			t.Errorf("%s: SignV2 repeated a signature, so it is not "+
				"hedged", vector.Name)
		}
		for _, signature := range [][]byte{first, second} {
			if len(signature) != SignatureLenV2 ||
				!VerifyV2(key.Public(), vector.Context, message,
					signature) {
				t.Errorf("%s: VerifyV2 refuses a fresh signature",
					vector.Name)
			}
		}
	}
}

// TestSignV2SignsUnderTheCallersContext checks SignV2 against
// crypto/mldsa itself, so that SignV2 and VerifyV2 cannot agree with
// each other on a context that is not the caller's.
func TestSignV2SignsUnderTheCallersContext(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.signKey(t, "sign-a")
	message := []byte("signed under one context only")
	signature, err := SignV2(key, "example/login/v2", message)
	if err != nil {
		t.Fatal(err)
	}
	public, err := mldsa.NewPublicKey(mldsa.MLDSA65(), key.Public()[2:])
	if err != nil {
		t.Fatal(err)
	}
	for context, want := range map[string]bool{
		"example/login/v2": true,
		"example/login/v3": false,
		"":                 false,
	} {
		err := mldsa.Verify(public, message, signature[2:],
			&mldsa.Options{Context: context})
		if (err == nil) != want {
			t.Errorf("crypto/mldsa under context %q: %v", context, err)
		}
		if context == "" {
			continue
		}
		if VerifyV2(key.Public(), context, message, signature) != want {
			t.Errorf("VerifyV2 under context %q answered %v", context,
				!want)
		}
	}
	other := golden.signKey(t, "sign-b")
	if VerifyV2(other.Public(), "example/login/v2", message, signature) {
		t.Error("VerifyV2 verified under another key")
	}
}
