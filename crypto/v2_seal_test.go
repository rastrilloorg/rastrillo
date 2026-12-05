package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hpke"
	"errors"
	"strings"
	"testing"
)

func TestOpenV2OpensEveryGoldenEnvelope(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Seal {
		key := golden.boxKey(t, vector.Recipient)
		sealed := unhex(t, vector.Sealed)
		plaintext := unhex(t, vector.Plaintext)
		opened, err := OpenV2(key, vector.Context, unhex(t, vector.AAD),
			sealed)
		if err != nil {
			t.Errorf("%s: OpenV2: %v", vector.Name, err)
			continue
		}
		if !bytes.Equal(opened, plaintext) {
			t.Errorf("%s: opened to %x, want %x", vector.Name, opened,
				plaintext)
		}
		if len(sealed) != len(plaintext)+SealOverheadV2 {
			t.Errorf("%s: the envelope is %d bytes longer than its "+
				"plaintext, want %d", vector.Name,
				len(sealed)-len(plaintext), SealOverheadV2)
		}
	}
}

// TestSealV2FramesWhatTheGoldenVectorsFrame compares the two byte
// strings this package adds to HPKE, the info and the AEAD's associated
// data, with the generator's. A wrong one already fails every golden
// open; this says which.
func TestSealV2FramesWhatTheGoldenVectorsFrame(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Seal {
		key := golden.boxKey(t, vector.Recipient)
		enc := unhex(t, vector.Enc)
		info := sealInfoV2(vector.Context, key.Public())
		if want := unhex(t, vector.Info); !bytes.Equal(info, want) {
			t.Errorf("%s: info is\n%x\nwant\n%x", vector.Name, info, want)
		}
		aad := sealAADV2(enc, unhex(t, vector.AAD))
		if want := unhex(t, vector.AEADAAD); !bytes.Equal(aad, want) {
			t.Errorf("%s: the AEAD's associated data is\n%.120x…\n"+
				"want\n%.120x…", vector.Name, aad, want)
		}
		layout := append([]byte{VersionV2, SuiteSeal}, enc...)
		layout = append(layout, unhex(t, vector.Ciphertext)...)
		if !bytes.Equal(layout, unhex(t, vector.Sealed)) {
			t.Errorf("%s: sealed is not 02 01 ‖ enc ‖ ciphertext",
				vector.Name)
		}
	}
}

// TestGoldenIntermediatesAreWhatCryptoHPKEReaches follows each golden
// envelope through the stages a failing twin would bisect: the shared
// secret crypto/hpke decapsulates, then the key and nonce of RFC 9180's
// schedule, then AES-256-GCM with sequence number 0.
func TestGoldenIntermediatesAreWhatCryptoHPKEReaches(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Seal {
		key := golden.boxKey(t, vector.Recipient)
		info := unhex(t, vector.Info)
		schedule := newHPKEScheduleV2(t, unhex(t, vector.SharedSecret),
			info)
		if !bytes.Equal(schedule.key, unhex(t, vector.Key)) ||
			!bytes.Equal(schedule.baseNonce, unhex(t, vector.BaseNonce)) {
			t.Errorf("%s: RFC 9180's schedule over shared_secret and "+
				"info does not give the vector's key and base_nonce",
				vector.Name)
			continue
		}
		recipient, err := hpke.NewRecipient(unhex(t, vector.Enc),
			key.private, hpke.HKDFSHA256(), hpke.AES256GCM(), info)
		if err != nil {
			t.Errorf("%s: NewRecipient: %v", vector.Name, err)
			continue
		}
		probe, err := recipient.Export("probe", 32)
		if err != nil || !bytes.Equal(probe, schedule.probe(t)) {
			t.Errorf("%s: crypto/hpke did not reach the vector's "+
				"shared_secret (%v)", vector.Name, err)
		}
		block, err := aes.NewCipher(schedule.key)
		if err != nil {
			t.Fatal(err)
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := gcm.Open(nil, schedule.baseNonce,
			unhex(t, vector.Ciphertext), unhex(t, vector.AEADAAD))
		if err != nil || !bytes.Equal(opened, unhex(t, vector.Plaintext)) {
			t.Errorf("%s: AES-256-GCM under the vector's key and "+
				"base_nonce does not open its ciphertext (%v)",
				vector.Name, err)
		}
	}
}

func TestOpenV2RefusesEveryGoldenRefusal(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.OpenRefused {
		key := golden.boxKey(t, vector.Recipient)
		opened, err := OpenV2(key, vector.Context, unhex(t, vector.AAD),
			unhex(t, vector.Sealed))
		want := errOpenV2
		if vector.Error == "unsupported" {
			want = ErrUnsupportedV2
		} else if vector.Error != "refused" {
			t.Fatalf("%s: the file has error %q", vector.Why, vector.Error)
		}
		if err != want || opened != nil {
			t.Errorf("%s (from %s): OpenV2 gave %x and %v, want %v",
				vector.Why, vector.Base, opened, err, want)
		}
	}
}

// TestV2RefusesEveryGoldenRefusedContext: sealing, opening and signing
// refuse each context, and verifying answers false, as the file says.
func TestV2RefusesEveryGoldenRefusedContext(t *testing.T) {
	golden := loadGoldenV2(t)
	box := golden.boxKey(t, "box-a")
	sign := golden.signKey(t, "sign-a")
	sealed := unhex(t, golden.sealCase(t, "seal-key").Sealed)
	signed := golden.signCase(t, "sign-short")
	message := unhex(t, signed.Message)
	for _, vector := range golden.ContextsRefused {
		_, err := SealV2(box.Public(), vector.Context, nil, message)
		if err != errContextV2 {
			t.Errorf("%s: SealV2 gave %v", vector.Why, err)
		}
		if _, err := OpenV2(box, vector.Context, nil, sealed); err !=
			errContextV2 {
			t.Errorf("%s: OpenV2 gave %v", vector.Why, err)
		}
		if _, err := SignV2(sign, vector.Context, message); err !=
			errContextV2 {
			t.Errorf("%s: SignV2 gave %v", vector.Why, err)
		}
		if VerifyV2(sign.Public(), vector.Context, message,
			unhex(t, signed.Signature)) {
			t.Errorf("%s: VerifyV2 answered true", vector.Why)
		}
	}
}

func TestSealV2SealsAfreshEachTimeAndOpenV2OpensIt(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.boxKey(t, "box-a")
	other := golden.boxKey(t, "box-b")
	context, aad := "example/grant/v2", []byte("bound, not sealed")
	for _, size := range []int{0, 1, 15, 16, 17, 255, 256, 65536} {
		plaintext := bytes.Repeat([]byte{byte(size)}, size)
		sealed, err := SealV2(key.Public(), context, aad, plaintext)
		if err != nil {
			t.Fatalf("SealV2 of %d bytes: %v", size, err)
		}
		if len(sealed) != size+SealOverheadV2 {
			t.Fatalf("%d bytes sealed to %d", size, len(sealed))
		}
		opened, err := OpenV2(key, context, aad, sealed)
		if err != nil || !bytes.Equal(opened, plaintext) {
			t.Fatalf("OpenV2 of %d sealed bytes: %v", size, err)
		}
		again, err := SealV2(key.Public(), context, aad, plaintext)
		if err != nil || bytes.Equal(again, sealed) {
			t.Fatalf("two seals of one plaintext are the same bytes (%v)",
				err)
		}
		for name, open := range map[string]func() ([]byte, error){
			"another context": func() ([]byte, error) {
				return OpenV2(key, context+"x", aad, sealed)
			},
			"another AAD": func() ([]byte, error) {
				return OpenV2(key, context, nil, sealed)
			},
			"another key": func() ([]byte, error) {
				return OpenV2(other, context, aad, sealed)
			},
		} {
			if _, err := open(); err != errOpenV2 {
				t.Fatalf("%d bytes, %s: OpenV2 gave %v", size, name, err)
			}
		}
	}
}

// TestV2HoldsThePlaintextCeiling: 16 MiB seals and opens, one byte
// more is ErrTooLargeV2 from both, before any key work.
func TestV2HoldsThePlaintextCeiling(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.boxKey(t, "box-a")
	context := "example/grant/v2"
	plaintext := make([]byte, maxPlaintextV2+1)
	if _, err := SealV2(key.Public(), context, nil, plaintext); err !=
		ErrTooLargeV2 {
		t.Errorf("SealV2 of 16 MiB and one byte gave %v", err)
	}
	largest := plaintext[:maxPlaintextV2]
	sealed, err := SealV2(key.Public(), context, nil, largest)
	if err != nil {
		t.Fatalf("SealV2 of 16 MiB: %v", err)
	}
	opened, err := OpenV2(key, context, nil, sealed)
	if err != nil || !bytes.Equal(opened, largest) {
		t.Fatalf("OpenV2 of a sealed 16 MiB: %v", err)
	}
	tooLong := append(sealed, 0)
	if _, err := OpenV2(key, context, nil, tooLong); err != ErrTooLargeV2 {
		t.Errorf("OpenV2 of an envelope one byte too long gave %v", err)
	}
}

func TestV2HoldsTheAADLimit(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.boxKey(t, "box-a")
	context := "example/grant/v2"
	aad := make([]byte, maxAADV2+1)
	if _, err := SealV2(key.Public(), context, aad, nil); err != errAADV2 {
		t.Errorf("SealV2 with 65,537 bytes of AAD gave %v", err)
	}
	sealed, err := SealV2(key.Public(), context, aad[:maxAADV2], nil)
	if err != nil {
		t.Fatalf("SealV2 with 65,536 bytes of AAD: %v", err)
	}
	if _, err := OpenV2(key, context, aad[:maxAADV2], sealed); err != nil {
		t.Errorf("OpenV2 with 65,536 bytes of AAD: %v", err)
	}
	if _, err := OpenV2(key, context, aad, sealed); err != errAADV2 {
		t.Errorf("OpenV2 with 65,537 bytes of AAD gave %v", err)
	}
}

// TestOpenV2CallsOnlyAnotherTagUnsupported settles what the spec's
// section 1.5 left open: fewer than two bytes hold no version to call
// unsupported, so they are refused like any other malformed envelope.
func TestOpenV2CallsOnlyAnotherTagUnsupported(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.boxKey(t, "box-a")
	for _, vector := range []struct {
		sealed string
		want   error
	}{
		{"", errOpenV2},
		{"\x02", errOpenV2},
		{"\x03", errOpenV2},
		{"\x02\x01", errOpenV2},
		{"\x02\x01" + strings.Repeat("\x00", SealOverheadV2-3), errOpenV2},
		{"\x03\x01", ErrUnsupportedV2},
		{"\x02\x02", ErrUnsupportedV2},
		{"\x00\x00", ErrUnsupportedV2},
		{"\x03\x01" + strings.Repeat("\x00", SealOverheadV2), ErrUnsupportedV2},
	} {
		_, err := OpenV2(key, "example/grant/v2", nil,
			[]byte(vector.sealed))
		if err != vector.want {
			t.Errorf("OpenV2 of %.4x (%d bytes) gave %v, want %v",
				vector.sealed, len(vector.sealed), err, vector.want)
		}
	}
}

// TestV2RefusesInTheOrderItsDocsGive hands SealV2 and OpenV2 inputs
// that are wrong in more than one way, and requires the refusal that
// their doc comments put first. A twin written from those lists has to
// agree with Go, so the lists are held to the code here.
func TestV2RefusesInTheOrderItsDocsGive(t *testing.T) {
	golden := loadGoldenV2(t)
	vector := golden.sealCase(t, "seal-key")
	key := golden.boxKey(t, vector.Recipient)
	valid, aad := unhex(t, vector.Sealed), unhex(t, vector.AAD)
	context, spaced := vector.Context, "bad context"
	longAAD := make([]byte, maxAADV2+1)
	// One buffer serves as the plaintext that is too long and, with a
	// tag written on it, as every malformed envelope.
	scratch := make([]byte, SealOverheadV2+maxPlaintextV2+1)
	tooLong := maxPlaintextV2 + 1

	notAKey := key.Public()[:100]
	for _, row := range []struct {
		name      string
		context   string
		aad       []byte
		plaintext []byte
		want      error
	}{
		{"a context with a space, and everything after it wrong too",
			spaced, longAAD, scratch[:tooLong], errContextV2},
		{"an AAD too long, a plaintext too long and no box key",
			context, longAAD, scratch[:tooLong], errAADV2},
		{"a plaintext too long and no box key",
			context, aad, scratch[:tooLong], ErrTooLargeV2},
	} {
		sealed, err := SealV2(notAKey, row.context, row.aad, row.plaintext)
		if err != row.want || sealed != nil {
			t.Errorf("SealV2 with %s gave %v, want %v", row.name, err,
				row.want)
		}
	}
	if _, err := SealV2(notAKey, context, aad, nil); err == nil ||
		err == errContextV2 || err == errAADV2 || err == ErrTooLargeV2 {
		t.Errorf("SealV2 with no box key alone gave %v", err)
	}

	const whole = -1
	for _, row := range []struct {
		name    string
		key     *BoxKey
		context string
		aad     []byte
		tag     string
		length  int
		want    error
	}{
		{"no key, and everything after it wrong too",
			nil, spaced, longAAD, "\x03\x01", 1, errNoBoxKeyV2},
		{"a context with a space, an AAD too long and no envelope",
			key, spaced, longAAD, "", 0, errContextV2},
		{"a context with a space and another tag",
			key, spaced, aad, "\x03\x01", len(valid), errContextV2},
		{"no context and an envelope too long",
			key, "", aad, "\x02\x01", len(scratch), errContextV2},
		{"an AAD too long and no envelope",
			key, context, longAAD, "", 0, errAADV2},
		{"an AAD too long and another tag",
			key, context, longAAD, "\x03\x01", len(valid), errAADV2},
		{"an AAD too long and an envelope too long",
			key, context, longAAD, "\x02\x01", len(scratch), errAADV2},
		{"one byte that is not 02",
			key, context, aad, "\x03", 1, errOpenV2},
		{"another tag and nothing after it",
			key, context, aad, "\x03\x01", 2, ErrUnsupportedV2},
		{"another tag and an envelope too long",
			key, context, aad, "\x03\x01", len(scratch), ErrUnsupportedV2},
		{"the right tag and an envelope too short",
			key, context, aad, "\x02\x01", SealOverheadV2 - 1, errOpenV2},
		{"the right tag and an envelope too long",
			key, context, aad, "\x02\x01", len(scratch), ErrTooLargeV2},
		{"a well-formed context that it was not sealed with",
			key, context + "x", aad, "", whole, errOpenV2},
		{"an AAD that it was not sealed with",
			key, context, aad[1:], "", whole, errOpenV2},
		{"another key",
			golden.boxKey(t, "box-b"), context, aad, "", whole, errOpenV2},
	} {
		sealed := valid
		if row.length != whole {
			copy(scratch, row.tag)
			sealed = scratch[:row.length]
		}
		opened, err := OpenV2(row.key, row.context, row.aad, sealed)
		if err != row.want || opened != nil {
			t.Errorf("OpenV2 with %s gave %v, want %v", row.name, err,
				row.want)
		}
	}
	if _, err := OpenV2(key, context, aad, valid); err != nil {
		t.Errorf("OpenV2 of the envelope itself: %v", err)
	}
}

// A v1 envelope begins with its ephemeral point's 0x04, so OpenV2 calls
// it unsupported, and an app holding both kinds can tell them apart.
// Open (v1) refuses a v2 envelope: 0x02 begins no uncompressed point.
func TestV1AndV2EnvelopesAreNeverMistakenForEachOther(t *testing.T) {
	golden := loadGoldenV2(t)
	old, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := Seal(old.BoxPub(), "example/grant/v1",
		make([]byte, 2000))
	if err != nil {
		t.Fatal(err)
	}
	_, err = OpenV2(golden.boxKey(t, "box-a"), "example/grant/v1", nil,
		sealed)
	if !errors.Is(err, ErrUnsupportedV2) {
		t.Errorf("OpenV2 of a v1 envelope gave %v", err)
	}
	vector := golden.sealCase(t, "seal-key")
	if _, err := Open(old, vector.Context, unhex(t, vector.Sealed)); err ==
		nil {
		t.Error("Open (v1) opened a v2 envelope")
	}
}

func TestEveryV2ErrorCarriesThePackagePrefix(t *testing.T) {
	golden := loadGoldenV2(t)
	key := golden.boxKey(t, "box-a")
	sign := golden.signKey(t, "sign-a")
	sealed := unhex(t, golden.sealCase(t, "seal-key").Sealed)
	context := "example/grant/v2"
	errs := map[string]error{
		"unsupported": ErrUnsupportedV2,
		"too large":   ErrTooLargeV2,
	}
	_, errs["a bad context"] = SealV2(key.Public(), "a b", nil, nil)
	_, errs["a long AAD"] = SealV2(key.Public(), context,
		make([]byte, maxAADV2+1), nil)
	_, errs["a sign key to seal to"] = SealV2(sign.Public(), context, nil,
		nil)
	_, errs["an ML-KEM key over q"] = SealV2(
		unhex(t, golden.PublicKeysRefused[0].Public), context, nil, nil)
	_, errs["no key to open with"] = OpenV2(nil, context, nil, sealed)
	_, errs["the wrong context"] = OpenV2(key, "example/other/v2", nil,
		sealed)
	_, errs["no key to sign with"] = SignV2(nil, context, nil)
	_, errs["a box key for a key id"] = KeyID(key.Public()[:100])
	_, errs["no tag for a key id"] = KeyID([]byte("neither kind"))
	_, errs["a sign key for a key id"] = KeyID(sign.Public()[:100])
	_, errs["a short seed"] = BoxKeyFromSeed(make([]byte, 31))
	_, errs["a long seed"] = SignKeyFromSeed(make([]byte, 33))
	_, errs["no keypair"] = MarshalKeypairV2(nil)
	_, errs["no document"] = UnmarshalKeypairV2(nil)
	_, errs["a v1 document"] = UnmarshalKeypairV2(
		[]byte(`{"sign_priv_d":"01","box_priv_d":"01"}`))
	for name, err := range errs {
		if err == nil ||
			!strings.HasPrefix(err.Error(), "rastrillo/crypto: ") {
			t.Errorf("%s: the error is %v", name, err)
		}
	}
}
