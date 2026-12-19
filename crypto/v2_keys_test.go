package crypto

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestV2SeedsGiveTheGoldenPublicKeysAndKeyIDs(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Keys.Box {
		key := golden.boxKey(t, vector.Name)
		checkGoldenKeyV2(t, vector.Name, key.Public(), key.Seed(),
			vector.Public, vector.Seed, vector.KeyID)
		if len(key.Public()) != BoxPublicKeyLenV2 {
			t.Errorf("%s: public key is %d bytes, want %d", vector.Name,
				len(key.Public()), BoxPublicKeyLenV2)
		}
	}
	for _, vector := range golden.Keys.Sign {
		key := golden.signKey(t, vector.Name)
		checkGoldenKeyV2(t, vector.Name, key.Public(), key.Seed(),
			vector.Public, vector.Seed, vector.KeyID)
		if len(key.Public()) != SignPublicKeyLenV2 {
			t.Errorf("%s: public key is %d bytes, want %d", vector.Name,
				len(key.Public()), SignPublicKeyLenV2)
		}
	}
}

func checkGoldenKeyV2(
	t *testing.T, name string, public, seed []byte,
	wantPublic, wantSeed, wantID string,
) {
	t.Helper()
	if got := hex.EncodeToString(public); got != wantPublic {
		t.Errorf("%s: the seed gives public key %.24s…, want %.24s…",
			name, got, wantPublic)
	}
	if got := hex.EncodeToString(seed); got != wantSeed {
		t.Errorf("%s: Seed does not give back the seed", name)
	}
	id, err := KeyID(public)
	if err != nil {
		t.Fatalf("%s: KeyID: %v", name, err)
	}
	if got := hex.EncodeToString(id[:]); got != wantID {
		t.Errorf("%s: key id %s, want %s", name, got, wantID)
	}
}

func TestKeyIDTakesEveryGoldenAcceptedKeyAndSealV2SealsToIt(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.PublicKeysAccepted {
		public := unhex(t, vector.Public)
		id, err := KeyID(public)
		if err != nil {
			t.Fatalf("%s: KeyID: %v", vector.Why, err)
		}
		if got := hex.EncodeToString(id[:]); got != vector.KeyID {
			t.Errorf("%s: key id %s, want %s", vector.Why, got,
				vector.KeyID)
		}
		if _, err := SealV2(public, "example/grant/v2", nil, nil); err != nil {
			t.Errorf("%s: SealV2: %v", vector.Why, err)
		}
	}
}

// TestNoGoldenRefusedPublicKeyIsUsable holds each refused key to the
// file's three claims: it has no key id, nothing is sealed to it and
// nothing verifies under it. The ML-KEM keys with a coefficient of q or
// more are FIPS 203's modulus check.
func TestNoGoldenRefusedPublicKeyIsUsable(t *testing.T) {
	golden := loadGoldenV2(t)
	signed := golden.signCase(t, "sign-short")
	message := unhex(t, signed.Message)
	signature := unhex(t, signed.Signature)
	for _, vector := range golden.PublicKeysRefused {
		public := unhex(t, vector.Public)
		if id, err := KeyID(public); err == nil {
			t.Errorf("%s: KeyID gives %x", vector.Why, id)
		}
		if _, err := SealV2(public, signed.Context, nil, nil); err == nil {
			t.Errorf("%s: SealV2 sealed to it", vector.Why)
		}
		if VerifyV2(public, signed.Context, message, signature) {
			t.Errorf("%s: VerifyV2 verified under it", vector.Why)
		}
	}
}

func TestSealV2RefusesASignKeyAsRecipient(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.SealRefused {
		public := unhex(t, vector.Public)
		if _, err := KeyID(public); err != nil {
			t.Errorf("%s: not a public key at all: %v", vector.Why, err)
		}
		_, err := SealV2(public, "example/grant/v2", nil, []byte("x"))
		if err == nil {
			t.Errorf("%s: SealV2 sealed to it", vector.Why)
		}
	}
}

func TestUnmarshalKeypairV2LoadsTheGoldenDocumentAndWritesItBack(
	t *testing.T,
) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.KeypairJSON.Valid {
		keypair, err := UnmarshalKeypairV2([]byte(vector.JSON))
		if err != nil {
			t.Fatalf("UnmarshalKeypairV2: %v", err)
		}
		wantSign := golden.signKey(t, vector.Sign).Public()
		wantBox := golden.boxKey(t, vector.Box).Public()
		if !bytes.Equal(keypair.Sign.Public(), wantSign) {
			t.Errorf("the document does not load as %s", vector.Sign)
		}
		if !bytes.Equal(keypair.Box.Public(), wantBox) {
			t.Errorf("the document does not load as %s", vector.Box)
		}
		written, err := MarshalKeypairV2(keypair)
		if err != nil {
			t.Fatalf("MarshalKeypairV2: %v", err)
		}
		if string(written) != vector.JSON {
			t.Errorf("MarshalKeypairV2 wrote\n%s\nwant\n%s", written,
				vector.JSON)
		}
	}
}

// TestUnmarshalKeypairV2RefusesEveryGoldenRefusedDocument is the S3
// row of the spec's section 12: the generator held these documents
// only to section 3's rule read at its loosest, never to this parser.
func TestUnmarshalKeypairV2RefusesEveryGoldenRefusedDocument(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.KeypairJSON.Refused {
		keypair, err := UnmarshalKeypairV2([]byte(vector.JSON))
		if err == nil || keypair != nil {
			t.Errorf("%s: the document loads", vector.Why)
		}
	}
}

// keypairVariantsV2 are spellings of the golden document that a JSON
// reader would load as the same keypair, and one that it would not.
// The spec's section 3 left white space, member order and a lone
// member in another case open; S3 settled them: one spelling only.
// S4 put each of them among the file's refused documents, which every
// twin runs, and TestUnmarshalKeypairV2TakesOneSpellingOnly checks
// that they are still there.
func keypairVariantsV2(valid string) map[string]string {
	signSeed, boxSeed := valid[20:84], valid[98:162]
	return map[string]string{
		"a space after the opening brace": "{ " + valid[1:],
		"a space after a colon": strings.Replace(valid, `"v":2`,
			`"v": 2`, 1),
		"a space after a comma": strings.Replace(valid, `,"box`,
			`, "box`, 1),
		"a space before the closing brace": valid[:163] + " }",
		"a space at the start":             " " + valid,
		"a newline at the end":             valid + "\n",
		"a carriage return and a newline":  valid + "\r\n",
		"a tab at the end":                 valid + "\t",
		"a byte order mark at the start":   "\xef\xbb\xbf" + valid,
		"a NUL at the end":                 valid + "\x00",
		"box_seed before sign_seed": `{"v":2,"box_seed":"` + boxSeed +
			`","sign_seed":"` + signSeed + `"}`,
		"v last": `{"sign_seed":"` + signSeed + `","box_seed":"` +
			boxSeed + `","v":2}`,
		"Sign_Seed alone, in another case": strings.Replace(valid,
			"sign_seed", "Sign_Seed", 1),
		"BOX_SEED alone, in upper case": strings.Replace(valid,
			"box_seed", "BOX_SEED", 1),
		"V alone, in upper case": strings.Replace(valid, `"v"`, `"V"`, 1),
		"v as 2.0":               strings.Replace(valid, `:2,`, `:2.0,`, 1),
		"v as 2e0":               strings.Replace(valid, `:2,`, `:2e0,`, 1),
		"v as 02":                strings.Replace(valid, `:2,`, `:02,`, 1),
		"a member name with an escaped letter": strings.Replace(valid,
			`"v"`, `"`+escapedV2("v")+`"`, 1),
		"a seed with an escaped digit": strings.Replace(valid,
			signSeed, escapedV2(signSeed[:1])+signSeed[1:], 1),
		"the two seeds swapped into each other's length": `{"v":2,` +
			`"sign_seed":"` + signSeed + boxSeed + `","box_seed":""}`,
	}
}

// escapedV2 writes one ASCII character as JSON's six-character escape,
// which a JSON reader takes for the character itself.
func escapedV2(character string) string {
	return string(rune(0x5c)) + "u00" +
		hex.EncodeToString([]byte(character))
}

func TestUnmarshalKeypairV2TakesOneSpellingOnly(t *testing.T) {
	golden := loadGoldenV2(t)
	valid := golden.KeypairJSON.Valid[0].JSON
	if _, err := UnmarshalKeypairV2([]byte(valid)); err != nil {
		t.Fatalf("the golden document itself: %v", err)
	}
	refused := map[string]bool{}
	for _, vector := range golden.KeypairJSON.Refused {
		refused[vector.JSON] = true
	}
	for name, document := range keypairVariantsV2(valid) {
		if document == valid {
			t.Fatalf("%s: the variant is the golden document", name)
		}
		if _, err := UnmarshalKeypairV2([]byte(document)); err == nil {
			t.Errorf("%s: the document loads, so one keypair has two "+
				"spellings", name)
		}
		if !refused[document] {
			t.Errorf("%s: the spelling is not among the file's refused "+
				"documents, so no other twin is held to it", name)
		}
	}
}

// A refused document may hold real seeds, and errors reach logs.
func TestUnmarshalKeypairV2NeverQuotesTheDocument(t *testing.T) {
	golden := loadGoldenV2(t)
	valid := golden.KeypairJSON.Valid[0].JSON
	documents := keypairVariantsV2(valid)
	for _, vector := range golden.KeypairJSON.Refused {
		documents[vector.Why] = vector.JSON
	}
	for name, document := range documents {
		_, err := UnmarshalKeypairV2([]byte(document))
		if err == nil {
			continue
		}
		for _, seed := range []string{valid[20:84], valid[98:162]} {
			if strings.Contains(strings.ToLower(err.Error()), seed[:8]) {
				t.Errorf("%s: the error quotes a seed: %v", name, err)
			}
		}
	}
}

func TestEachKeypairReaderNamesTheOtherVersionsDocument(t *testing.T) {
	golden := loadGoldenV2(t)
	valid := golden.KeypairJSON.Valid[0].JSON
	_, err := UnmarshalKeypair([]byte(valid))
	want := "rastrillo/crypto: a v2 keypair: use UnmarshalKeypairV2"
	if err == nil || err.Error() != want {
		t.Errorf("UnmarshalKeypair of a v2 document: %v, want %q", err,
			want)
	}
	old, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := MarshalKeypair(old)
	if err != nil {
		t.Fatal(err)
	}
	_, err = UnmarshalKeypairV2(stored)
	want = "rastrillo/crypto: v1 keypair: use UnmarshalKeypair"
	if err == nil || err.Error() != want {
		t.Errorf("UnmarshalKeypairV2 of a v1 document: %v, want %q", err,
			want)
	}
	if _, err := UnmarshalKeypair(stored); err != nil {
		t.Errorf("a v1 document no longer loads: %v", err)
	}
	if strings.Contains(string(stored), `"v"`) {
		t.Errorf("MarshalKeypair now writes a v member: %s", stored)
	}
}

func TestGenerateV2MakesFreshKeysThatStoreAndLoad(t *testing.T) {
	first, err := GenerateV2()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateV2()
	if err != nil {
		t.Fatal(err)
	}
	seeds := [][]byte{first.Sign.Seed(), first.Box.Seed(),
		second.Sign.Seed(), second.Box.Seed()}
	for index, seed := range seeds {
		if len(seed) != SeedLenV2 {
			t.Fatalf("seed %d is %d bytes", index, len(seed))
		}
		for _, other := range seeds[:index] {
			if bytes.Equal(seed, other) {
				t.Fatal("two generated seeds are the same")
			}
		}
	}
	stored, err := MarshalKeypairV2(first)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := UnmarshalKeypairV2(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(loaded.Sign.Public(), first.Sign.Public()) ||
		!bytes.Equal(loaded.Box.Public(), first.Box.Public()) {
		t.Fatal("a stored keypair loads as other keys")
	}
}

func TestAV2SeedIsExactly32Bytes(t *testing.T) {
	for _, length := range []int{0, 31, 33, 64} {
		seed := make([]byte, length)
		if key, err := SignKeyFromSeed(seed); err == nil || key != nil {
			t.Errorf("SignKeyFromSeed took %d bytes", length)
		}
		if key, err := BoxKeyFromSeed(seed); err == nil || key != nil {
			t.Errorf("BoxKeyFromSeed took %d bytes", length)
		}
	}
}

// A key hands out copies, so a caller that changes one cannot change
// the key id OpenV2 binds or the seed a later Seed returns.
func TestAV2KeyHandsOutCopies(t *testing.T) {
	golden := loadGoldenV2(t)
	box := golden.boxKey(t, "box-a")
	sign := golden.signKey(t, "sign-a")
	for _, read := range []func() []byte{
		box.Public, box.Seed, sign.Public, sign.Seed,
	} {
		first := read()
		want := bytes.Clone(first)
		first[0] ^= 0xff
		first[len(first)-1] ^= 0xff
		if !bytes.Equal(read(), want) {
			t.Fatal("changing a returned slice changed the key")
		}
	}
}

// A key nobody made answers with nil and errors, never a panic.
func TestAV2KeyNobodyMadeIsRefused(t *testing.T) {
	var noSign *SignKey
	var noBox *BoxKey
	for _, got := range [][]byte{
		noSign.Seed(), noSign.Public(), noBox.Seed(), noBox.Public(),
		new(SignKey).Seed(), new(SignKey).Public(),
		new(BoxKey).Seed(), new(BoxKey).Public(),
	} {
		if got != nil {
			t.Fatalf("a key nobody made gave %x", got)
		}
	}
	whole, err := GenerateV2()
	if err != nil {
		t.Fatal(err)
	}
	for name, keypair := range map[string]*KeypairV2{
		"no keypair":   nil,
		"no keys":      {},
		"no sign key":  {Box: whole.Box},
		"no box key":   {Sign: whole.Sign},
		"an empty key": {Sign: new(SignKey), Box: whole.Box},
	} {
		if _, err := MarshalKeypairV2(keypair); err == nil {
			t.Errorf("%s: MarshalKeypairV2 wrote a document", name)
		}
	}
	if _, err := SignV2(noSign, "example/login/v2", nil); err == nil {
		t.Error("SignV2 signed with no key")
	}
	if _, err := OpenV2(noBox, "example/grant/v2", nil, nil); err == nil {
		t.Error("OpenV2 opened with no key")
	}
}
