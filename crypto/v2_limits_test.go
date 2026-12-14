package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hpke"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/hex"
	"sync"
	"testing"
)

// fixtureV2 is the file's rule for every seed, message and random
// value in it: the first length bytes of SHAKE256 over a fixed prefix
// and the label.
func fixtureV2(label string, length int) []byte {
	shake := sha3.NewSHAKE256()
	shake.Write([]byte("rastrillo/crypto/v2/vectors/" + label))
	fixture := make([]byte, length)
	shake.Read(fixture)
	return fixture
}

// goldenLargeValuesV2 keeps each large value once built: five of them
// are 16 MiB or a little more, and several tests want the same ones.
var goldenLargeValuesV2 sync.Map

// large builds the file's large value of that name as its recipe says,
// and refuses one whose length or SHA-256 is not the file's. A value
// this test built wrong therefore never reaches the code under test.
func (golden *goldenV2) large(t testing.TB, name string) []byte {
	t.Helper()
	if built, ok := goldenLargeValuesV2.Load(name); ok {
		return built.([]byte)
	}
	for _, vector := range golden.Large {
		if vector.Name != name {
			continue
		}
		built := golden.buildLarge(t, vector)
		sum := sha256.Sum256(built)
		if len(built) != vector.Length ||
			hex.EncodeToString(sum[:]) != vector.SHA256 {
			t.Fatalf("large value %s: built %d bytes with SHA-256 %x, "+
				"and the file has %d bytes with %s", name, len(built),
				sum, vector.Length, vector.SHA256)
		}
		goldenLargeValuesV2.Store(name, built)
		return built
	}
	t.Fatalf("golden-v2.json has no large value %q", name)
	return nil
}

func (golden *goldenV2) buildLarge(
	t testing.TB, vector goldenLargeV2,
) []byte {
	t.Helper()
	switch {
	case vector.Fixture != "":
		return fixtureV2(vector.Fixture, vector.Length)
	case vector.Sealed != nil:
		recipe := vector.Sealed
		block, err := aes.NewCipher(unhex(t, recipe.Key))
		if err != nil {
			t.Fatal(err)
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			t.Fatal(err)
		}
		sealed := append([]byte{VersionV2, SuiteSeal},
			unhex(t, recipe.Enc)...)
		return gcm.Seal(sealed, unhex(t, recipe.BaseNonce),
			golden.large(t, recipe.Plaintext), unhex(t, recipe.AEADAAD))
	case vector.Retagged != nil:
		retagged := bytes.Clone(golden.large(t, vector.Retagged.Of))
		copy(retagged, unhex(t, vector.Retagged.Tag))
		return retagged
	}
	t.Fatalf("large value %s has no recipe", vector.Name)
	return nil
}

// value is a member that the file gives whole, as hex, or by the name
// of a large value.
func (golden *goldenV2) value(t testing.TB, whole, large string) []byte {
	t.Helper()
	if large != "" {
		if whole != "" {
			t.Fatalf("a member is given whole and as %q", large)
		}
		return golden.large(t, large)
	}
	return unhex(t, whole)
}

// isGoldenErrorV2 reports whether err is the error the file calls by
// that name. "recipient" is SealV2's refusal of a key, which has no
// value of its own: an error, and none of the named ones.
func isGoldenErrorV2(t testing.TB, name string, err error) bool {
	t.Helper()
	named := map[string]error{
		"context":     errContextV2,
		"aad":         errAADV2,
		"too_large":   ErrTooLargeV2,
		"unsupported": ErrUnsupportedV2,
		"refused":     errOpenV2,
	}
	if want, ok := named[name]; ok {
		return err == want
	}
	if name != "recipient" {
		t.Fatalf("the file names an error %q", name)
	}
	for _, other := range named {
		if err == other {
			return false
		}
	}
	return err != nil
}

func TestGoldenLargeValuesAreWhatTheirRecipesBuild(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Large {
		recipes := 0
		if vector.Fixture != "" {
			recipes++
		}
		if vector.Sealed != nil {
			recipes++
		}
		if vector.Retagged != nil {
			recipes++
		}
		if recipes != 1 {
			t.Errorf("%s has %d recipes, want one", vector.Name, recipes)
			continue
		}
		golden.large(t, vector.Name)
	}
}

// TestV2SealsAndOpensAtEveryGoldenLimit: an AAD of 65,536 bytes and a
// plaintext of 16 MiB are the most there may be, and both work.
func TestV2SealsAndOpensAtEveryGoldenLimit(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Limits {
		key := golden.boxKey(t, vector.Recipient)
		aad := golden.value(t, vector.AAD, vector.AADLarge)
		plaintext := golden.value(t, vector.Plaintext,
			vector.PlaintextLarge)
		sealed := golden.value(t, vector.Sealed, vector.SealedLarge)
		opened, err := OpenV2(key, vector.Context, aad, sealed)
		if err != nil || !bytes.Equal(opened, plaintext) {
			t.Errorf("%s: OpenV2 of the golden envelope: %v", vector.Name,
				err)
		}
		schedule := newHPKEScheduleV2(t, unhex(t, vector.SharedSecret),
			sealInfoV2(vector.Context, key.Public()))
		if !bytes.Equal(schedule.key, unhex(t, vector.Key)) ||
			!bytes.Equal(schedule.baseNonce, unhex(t, vector.BaseNonce)) {
			t.Errorf("%s: the schedule over shared_secret does not give "+
				"the vector's key and base_nonce", vector.Name)
		}
		fresh, err := SealV2(key.Public(), vector.Context, aad, plaintext)
		if err != nil {
			t.Errorf("%s: SealV2: %v", vector.Name, err)
			continue
		}
		opened, err = OpenV2(key, vector.Context, aad, fresh)
		if err != nil || !bytes.Equal(opened, plaintext) {
			t.Errorf("%s: OpenV2 of a fresh envelope: %v", vector.Name, err)
		}
	}
}

// TestOnlyTheCeilingRefusesTheGoldenEnvelopeOverIt shows that the
// envelope over the ceiling is a valid one: crypto/hpke, which has no
// ceiling, opens it to its plaintext. So OpenV2's ErrTooLargeV2 is the
// ceiling's doing, where an envelope with a byte added would have been
// refused whatever the ceiling was.
func TestOnlyTheCeilingRefusesTheGoldenEnvelopeOverIt(t *testing.T) {
	golden := loadGoldenV2(t)
	if len(golden.RefusalOrder.Open) == 0 ||
		golden.RefusalOrder.Open[0].SealedLarge != "sealed-over-ceiling" {
		t.Fatal("the file's first case of opening is not the envelope " +
			"over the ceiling")
	}
	vector := golden.RefusalOrder.Open[0]
	key := golden.boxKey(t, vector.Recipient)
	aad := unhex(t, vector.AAD)
	sealed := golden.large(t, vector.SealedLarge)
	if len(sealed) != SealOverheadV2+maxPlaintextV2+1 {
		t.Fatalf("the envelope is %d bytes", len(sealed))
	}
	enc, ciphertext := sealed[2:2+encLenV2], sealed[2+encLenV2:]
	recipient, err := hpke.NewRecipient(enc, key.private,
		hpke.HKDFSHA256(), hpke.AES256GCM(),
		sealInfoV2(vector.Context, key.Public()))
	if err != nil {
		t.Fatalf("NewRecipient: %v", err)
	}
	opened, err := recipient.Open(sealAADV2(enc, aad), ciphertext)
	want := golden.large(t, "plaintext-over-ceiling")
	if err != nil || !bytes.Equal(opened, want) {
		t.Fatalf("crypto/hpke does not open the envelope over the "+
			"ceiling to its plaintext: %v", err)
	}
	if _, err := OpenV2(key, vector.Context, aad, sealed); err !=
		ErrTooLargeV2 {
		t.Errorf("OpenV2 gave %v, want ErrTooLargeV2", err)
	}
}

// TestSealV2RefusesFirstWhatTheGoldenOrderPutsFirst and its twin for
// OpenV2 hold Go to the vectors' order of refusal, which every other
// implementation is held to as well.
func TestSealV2RefusesFirstWhatTheGoldenOrderPutsFirst(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.RefusalOrder.Seal {
		sealed, err := SealV2(unhex(t, vector.Public), vector.Context,
			golden.value(t, vector.AAD, vector.AADLarge),
			golden.value(t, vector.Plaintext, vector.PlaintextLarge))
		if sealed != nil || !isGoldenErrorV2(t, vector.Error, err) {
			t.Errorf("%s: SealV2 gave %d bytes and %v, want the error "+
				"the file calls %s", vector.Why, len(sealed), err,
				vector.Error)
		}
	}
}

func TestOpenV2RefusesFirstWhatTheGoldenOrderPutsFirst(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.RefusalOrder.Open {
		key := golden.boxKey(t, vector.Recipient)
		opened, err := OpenV2(key, vector.Context,
			golden.value(t, vector.AAD, vector.AADLarge),
			golden.value(t, vector.Sealed, vector.SealedLarge))
		if opened != nil || !isGoldenErrorV2(t, vector.Error, err) {
			t.Errorf("%s: OpenV2 gave %d bytes and %v, want the error "+
				"the file calls %s", vector.Why, len(opened), err,
				vector.Error)
		}
	}
}
