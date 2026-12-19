package crypto

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// goldenV2SHA256 is the SHA-256 of testdata/golden-v2.json as it was
// reviewed. Hub CI's golden-v2-check already holds the file to its
// generator, byte for byte; this second guard means the bytes that
// define the two suites cannot change without a Go test changing too.
const goldenV2SHA256 = "13f03cc6a10f0d9ddfc01b4a38090f52" +
	"e701d3bcc64997e383d98f286e89cbfd"

// goldenV2 is testdata/golden-v2.json. It is decoded with every member
// named, so a section the generator adds fails here until a test reads
// it, and a misspelt tag cannot leave a section silently empty.
type goldenV2 struct {
	About    string            `json:"about"`
	Version  string            `json:"version"`
	Sections map[string]string `json:"sections"`
	Suites   struct {
		Seal map[string]string `json:"seal"`
		Sign map[string]string `json:"sign"`
	} `json:"suites"`
	CheckedAgainst json.RawMessage   `json:"checked_against"`
	Fixtures       map[string]string `json:"fixtures"`
	Keys           struct {
		Box  []goldenBoxKeyV2  `json:"box"`
		Sign []goldenSignKeyV2 `json:"sign"`
	} `json:"keys"`
	KeypairJSON struct {
		Valid []struct {
			Sign string `json:"sign"`
			Box  string `json:"box"`
			JSON string `json:"json"`
		} `json:"valid"`
		Refused []struct {
			Why  string `json:"why"`
			JSON string `json:"json"`
		} `json:"refused"`
	} `json:"keypair_json"`
	ContextsRefused []struct {
		Why     string `json:"why"`
		Context string `json:"context"`
	} `json:"contexts_refused"`
	PublicKeysAccepted []struct {
		Why    string `json:"why"`
		Public string `json:"public"`
		KeyID  string `json:"key_id"`
	} `json:"public_keys_accepted"`
	PublicKeysRefused []goldenRefusedKeyV2    `json:"public_keys_refused"`
	SealRefused       []goldenRefusedKeyV2    `json:"seal_refused"`
	Seal              []goldenSealV2          `json:"seal"`
	OpenRefused       []goldenOpenRefusedV2   `json:"open_refused"`
	Sign              []goldenSignV2          `json:"sign"`
	VerifyRefused     []goldenVerifyRefusedV2 `json:"verify_refused"`
	KEM               []goldenKEMV2           `json:"kem"`
	ScalarRejection   []goldenScalarV2        `json:"scalar_rejection"`
	Large             []goldenLargeV2         `json:"large"`
	Limits            []goldenLimitV2         `json:"limits"`
	RefusalOrder      struct {
		Seal []goldenSealOrderV2 `json:"seal"`
		Open []goldenOpenOrderV2 `json:"open"`
	} `json:"refusal_order"`
}

type goldenBoxKeyV2 struct {
	Name       string `json:"name"`
	Seed       string `json:"seed"`
	MLKEMSeed  string `json:"mlkem_seed"`
	P384Scalar string `json:"p384_scalar"`
	Public     string `json:"public"`
	KeyID      string `json:"key_id"`
}

type goldenSignKeyV2 struct {
	Name   string `json:"name"`
	Seed   string `json:"seed"`
	Public string `json:"public"`
	KeyID  string `json:"key_id"`
}

type goldenRefusedKeyV2 struct {
	Why    string `json:"why"`
	Public string `json:"public"`
}

type goldenSealV2 struct {
	Name         string `json:"name"`
	Recipient    string `json:"recipient"`
	Context      string `json:"context"`
	AAD          string `json:"aad"`
	Plaintext    string `json:"plaintext"`
	IKME         string `json:"ikm_e"`
	Enc          string `json:"enc"`
	SharedSecret string `json:"shared_secret"`
	Info         string `json:"info"`
	AEADAAD      string `json:"aead_aad"`
	Key          string `json:"key"`
	BaseNonce    string `json:"base_nonce"`
	Ciphertext   string `json:"ciphertext"`
	Sealed       string `json:"sealed"`
}

type goldenOpenRefusedV2 struct {
	Why       string `json:"why"`
	Base      string `json:"base"`
	Recipient string `json:"recipient"`
	Context   string `json:"context"`
	AAD       string `json:"aad"`
	Sealed    string `json:"sealed"`
	Error     string `json:"error"`
}

type goldenSignV2 struct {
	Name      string `json:"name"`
	Key       string `json:"key"`
	Context   string `json:"context"`
	Message   string `json:"message"`
	Signature string `json:"signature"`
}

type goldenVerifyRefusedV2 struct {
	Why       string `json:"why"`
	Base      string `json:"base"`
	Public    string `json:"public"`
	Context   string `json:"context"`
	Message   string `json:"message"`
	Signature string `json:"signature"`
}

type goldenKEMV2 struct {
	Name              string `json:"name"`
	Seed              string `json:"seed"`
	MLKEMSeed         string `json:"mlkem_seed"`
	P384Scalar        string `json:"p384_scalar"`
	Public            string `json:"public"`
	IKME              string `json:"ikm_e"`
	Enc               string `json:"enc"`
	MLKEMSharedSecret string `json:"mlkem_shared_secret"`
	P384SharedSecret  string `json:"p384_shared_secret"`
	SharedSecret      string `json:"shared_secret"`
	Decapsulate       []struct {
		Why          string `json:"why"`
		Enc          string `json:"enc"`
		SharedSecret string `json:"shared_secret"`
		Error        bool   `json:"error"`
	} `json:"decapsulate"`
}

type goldenScalarV2 struct {
	Name       string `json:"name"`
	Why        string `json:"why"`
	Stream     string `json:"stream"`
	Rejected   int    `json:"rejected"`
	MLKEMSeed  string `json:"mlkem_seed"`
	P384Scalar string `json:"p384_scalar"`
	Public     string `json:"public"`
}

// goldenLargeV2 is a value too long for the file to carry whole. One of
// Fixture, Sealed and Retagged says how it is built, and the file holds
// what is built to Length and SHA256.
type goldenLargeV2 struct {
	Name    string `json:"name"`
	Length  int    `json:"length"`
	SHA256  string `json:"sha256"`
	Fixture string `json:"fixture"`
	Sealed  *struct {
		Enc       string `json:"enc"`
		Key       string `json:"key"`
		BaseNonce string `json:"base_nonce"`
		AEADAAD   string `json:"aead_aad"`
		Plaintext string `json:"plaintext"`
	} `json:"sealed"`
	Retagged *struct {
		Of  string `json:"of"`
		Tag string `json:"tag"`
	} `json:"retagged"`
}

// goldenLimitV2 is a seal case at a limit. Each of AAD, Plaintext and
// Sealed is given whole, as hex, or by its name among the large values.
type goldenLimitV2 struct {
	Name           string `json:"name"`
	Why            string `json:"why"`
	Recipient      string `json:"recipient"`
	Context        string `json:"context"`
	AAD            string `json:"aad"`
	AADLarge       string `json:"aad_large"`
	Plaintext      string `json:"plaintext"`
	PlaintextLarge string `json:"plaintext_large"`
	IKME           string `json:"ikm_e"`
	Enc            string `json:"enc"`
	SharedSecret   string `json:"shared_secret"`
	Info           string `json:"info"`
	AEADAAD        string `json:"aead_aad"`
	Key            string `json:"key"`
	BaseNonce      string `json:"base_nonce"`
	Sealed         string `json:"sealed"`
	SealedLarge    string `json:"sealed_large"`
}

type goldenSealOrderV2 struct {
	Why            string `json:"why"`
	Public         string `json:"public"`
	Context        string `json:"context"`
	AAD            string `json:"aad"`
	AADLarge       string `json:"aad_large"`
	Plaintext      string `json:"plaintext"`
	PlaintextLarge string `json:"plaintext_large"`
	Error          string `json:"error"`
}

type goldenOpenOrderV2 struct {
	Why         string `json:"why"`
	Recipient   string `json:"recipient"`
	Context     string `json:"context"`
	AAD         string `json:"aad"`
	AADLarge    string `json:"aad_large"`
	Sealed      string `json:"sealed"`
	SealedLarge string `json:"sealed_large"`
	Error       string `json:"error"`
}

var goldenV2Once = sync.OnceValues(func() (*goldenV2, error) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden-v2.json"))
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	golden := new(goldenV2)
	if err := decoder.Decode(golden); err != nil {
		return nil, err
	}
	return golden, nil
})

func loadGoldenV2(t testing.TB) *goldenV2 {
	t.Helper()
	golden, err := goldenV2Once()
	if err != nil {
		t.Fatalf("testdata/golden-v2.json: %v", err)
	}
	return golden
}

func unhex(t testing.TB, text string) []byte {
	t.Helper()
	decoded, err := hex.DecodeString(text)
	if err != nil {
		t.Fatalf("hex %.16q…: %v", text, err)
	}
	return decoded
}

// boxKey is the golden box key of that name, through BoxKeyFromSeed.
func (golden *goldenV2) boxKey(t testing.TB, name string) *BoxKey {
	t.Helper()
	for _, vector := range golden.Keys.Box {
		if vector.Name != name {
			continue
		}
		key, err := BoxKeyFromSeed(unhex(t, vector.Seed))
		if err != nil {
			t.Fatalf("BoxKeyFromSeed(%s): %v", name, err)
		}
		return key
	}
	t.Fatalf("golden-v2.json has no box key %q", name)
	return nil
}

// signKey is the golden sign key of that name, through SignKeyFromSeed.
func (golden *goldenV2) signKey(t testing.TB, name string) *SignKey {
	t.Helper()
	for _, vector := range golden.Keys.Sign {
		if vector.Name != name {
			continue
		}
		key, err := SignKeyFromSeed(unhex(t, vector.Seed))
		if err != nil {
			t.Fatalf("SignKeyFromSeed(%s): %v", name, err)
		}
		return key
	}
	t.Fatalf("golden-v2.json has no sign key %q", name)
	return nil
}

func (golden *goldenV2) sealCase(t testing.TB, name string) goldenSealV2 {
	t.Helper()
	for _, vector := range golden.Seal {
		if vector.Name == name {
			return vector
		}
	}
	t.Fatalf("golden-v2.json has no seal case %q", name)
	return goldenSealV2{}
}

func (golden *goldenV2) signCase(t testing.TB, name string) goldenSignV2 {
	t.Helper()
	for _, vector := range golden.Sign {
		if vector.Name == name {
			return vector
		}
	}
	t.Fatalf("golden-v2.json has no sign case %q", name)
	return goldenSignV2{}
}

// TestGoldenV2IsTheFileThatWasReviewed is the second guard of the
// spec's section 6: the file's bytes, and how many cases each section
// holds, so that a dropped negative fails here as well as in hub CI.
func TestGoldenV2IsTheFileThatWasReviewed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != goldenV2SHA256 {
		t.Fatalf("testdata/golden-v2.json has SHA-256 %s, and the "+
			"reviewed file has %s. If the generator changed on "+
			"purpose, have the new vectors reviewed and pin their "+
			"hash here.", got, goldenV2SHA256)
	}
	golden := loadGoldenV2(t)
	counts := map[string][2]int{
		"keys.box":             {len(golden.Keys.Box), 3},
		"keys.sign":            {len(golden.Keys.Sign), 3},
		"keypair_json.valid":   {len(golden.KeypairJSON.Valid), 1},
		"keypair_json.refused": {len(golden.KeypairJSON.Refused), 44},
		"contexts_refused":     {len(golden.ContextsRefused), 8},
		"public_keys_accepted": {len(golden.PublicKeysAccepted), 1},
		"public_keys_refused":  {len(golden.PublicKeysRefused), 30},
		"seal_refused":         {len(golden.SealRefused), 1},
		"seal":                 {len(golden.Seal), 7},
		"open_refused":         {len(golden.OpenRefused), 46},
		"sign":                 {len(golden.Sign), 5},
		"verify_refused":       {len(golden.VerifyRefused), 29},
		"kem":                  {len(golden.KEM), 2},
		"scalar_rejection":     {len(golden.ScalarRejection), 5},
		"large":                {len(golden.Large), 7},
		"limits":               {len(golden.Limits), 2},
		"refusal_order.seal":   {len(golden.RefusalOrder.Seal), 7},
		"refusal_order.open":   {len(golden.RefusalOrder.Open), 15},
	}
	counted := map[string]bool{}
	for section, count := range counts {
		if count[0] != count[1] {
			t.Errorf("%s holds %d cases, want %d", section, count[0],
				count[1])
		}
		name, _, _ := strings.Cut(section, ".")
		counted[name] = true
	}
	for name := range golden.Sections {
		if !counted[name] {
			t.Errorf("the file describes a section %q that is not "+
				"counted here", name)
		}
	}
	if len(counted) != len(golden.Sections) {
		t.Errorf("%d sections are counted here, and the file describes "+
			"%d", len(counted), len(golden.Sections))
	}
}

// hpkeScheduleV2 is RFC 9180's key schedule (section 5.1) for base
// mode and suite 0051/0001/0002, written out a second time over HKDF.
// crypto/hpke hands back neither the shared secret nor the key, so the
// tests read both through this: the vectors' key and base_nonce show it
// is right, and its exporter then shows what secret crypto/hpke reached.
type hpkeScheduleV2 struct {
	key, baseNonce, exporterSecret []byte
}

var hpkeSuiteV2 = []byte("HPKE\x00\x51\x00\x01\x00\x02")

func hpkeExtractV2(
	t testing.TB, salt []byte, label string, input []byte,
) []byte {
	t.Helper()
	labeled := slices.Concat([]byte("HPKE-v1"), hpkeSuiteV2,
		[]byte(label), input)
	extracted, err := hkdf.Extract(sha256.New, labeled, salt)
	if err != nil {
		t.Fatal(err)
	}
	return extracted
}

func hpkeExpandV2(
	t testing.TB, secret []byte, label string, info []byte, length int,
) []byte {
	t.Helper()
	labeled := binary.BigEndian.AppendUint16(nil, uint16(length))
	labeled = slices.Concat(labeled, []byte("HPKE-v1"), hpkeSuiteV2,
		[]byte(label), info)
	expanded, err := hkdf.Expand(sha256.New, secret, string(labeled),
		length)
	if err != nil {
		t.Fatal(err)
	}
	return expanded
}

func newHPKEScheduleV2(
	t testing.TB, sharedSecret, info []byte,
) hpkeScheduleV2 {
	t.Helper()
	context := slices.Concat([]byte{0},
		hpkeExtractV2(t, nil, "psk_id_hash", nil),
		hpkeExtractV2(t, nil, "info_hash", info))
	secret := hpkeExtractV2(t, sharedSecret, "secret", nil)
	return hpkeScheduleV2{
		key:            hpkeExpandV2(t, secret, "key", context, 32),
		baseNonce:      hpkeExpandV2(t, secret, "base_nonce", context, 12),
		exporterSecret: hpkeExpandV2(t, secret, "exp", context, 32),
	}
}

// probe is what Sender.Export or Recipient.Export("probe", 32) gives
// when the context was built on this schedule's shared secret.
func (schedule hpkeScheduleV2) probe(t testing.TB) []byte {
	t.Helper()
	return hpkeExpandV2(t, schedule.exporterSecret, "sec",
		[]byte("probe"), 32)
}
