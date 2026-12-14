package crypto

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// jsBundleSHA256V2 is the SHA-256 of js/vendor/noble-pq-0.7.1.mjs, as
// js/vendor/RECORD.md records it and as pq.mjs holds the file to it in
// a page. Hub CI's noble-bundle-check already builds the file again
// from its pinned inputs and compares it, byte for byte; this second
// guard means that the one file of other people's code an app serves
// cannot change without a Go test changing too.
const jsBundleSHA256V2 = "193e9cdeee232b30dd78fad65682c612" +
	"53e2c10299483069a2224847a89e2f82"

// jsTestFilesV2 are the twin's tests and what they need beside the
// twin itself. None of them is served.
var jsTestFilesV2 = []string{
	"golden-v2.test.mjs", "pq.test.mjs", "crypto-v2.test.mjs",
	"v2-vectors.mjs", "v2-fakes.mjs", "cross-v2.mjs",
}

func jsFilesV2(t *testing.T) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(JSV2(), ".", func(
		path string, entry fs.DirEntry, err error,
	) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestJSV2HoldsTheTwinAndItsFallback pins what an app serves: these
// four files and no other, each finding the next by the relative path
// it has here.
func TestJSV2HoldsTheTwinAndItsFallback(t *testing.T) {
	want := []string{"crypto-v2.mjs", "pq-kat.mjs", "pq.mjs", jsBundleV2}
	if got := jsFilesV2(t); !slices.Equal(got, want) {
		t.Fatalf("JSV2 holds %v, want %v", got, want)
	}
	for file, imports := range map[string]string{
		"crypto-v2.mjs": `from "./pq.mjs"`,
		"pq.mjs":        `from "./pq-kat.mjs"`,
	} {
		source, err := fs.ReadFile(JSV2(), file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(source, []byte(imports)) {
			t.Errorf("%s lost its import %s", file, imports)
		}
	}
	loader, err := fs.ReadFile(JSV2(), "pq.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(loader, []byte(`"./`+jsBundleV2+`"`)) {
		t.Errorf("pq.mjs does not fetch ./%s, the file JSV2 holds",
			jsBundleV2)
	}
}

// jsHashInTwinV2 finds the hash pq.mjs holds the fallback file to.
var jsHashInTwinV2 = regexp.MustCompile(
	`\nexport const NOBLE_SHA256 =\s+"([0-9a-f]{64})";\n`)

// TestJSV2TwinHoldsTheFallbackToTheFileServed is what makes the twin's
// check in a page a check of this file: the hash written in pq.mjs is
// the hash of the fallback JSV2 serves beside it. The twin runs a
// fallback only if it has that hash, so a file that changed without
// pq.mjs, or pq.mjs without the file, would stop every page that
// needs the fallback, and fails here first.
func TestJSV2TwinHoldsTheFallbackToTheFileServed(t *testing.T) {
	bundle, err := fs.ReadFile(JSV2(), jsBundleV2)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundle)
	loader, err := fs.ReadFile(JSV2(), "pq.mjs")
	if err != nil {
		t.Fatal(err)
	}
	held := jsHashInTwinV2.FindAllSubmatch(loader, -1)
	if len(held) != 1 {
		t.Fatalf("pq.mjs holds %d hashes as NOBLE_SHA256, want one",
			len(held))
	}
	if got, want := string(held[0][1]), hex.EncodeToString(sum[:]); got !=
		want {
		t.Fatalf("pq.mjs holds the fallback to %s, and JSV2 serves a "+
			"file whose SHA-256 is %s: no page could run it. "+
			"js/vendor/RECORD.md says how to raise a version.", got, want)
	}
}

// TestJSV2BundleIsTheRecordedOne holds the embedded fallback to the
// hash in this file and in RECORD.md. A changed byte fails it, and so
// does a record that was not brought up to date.
func TestJSV2BundleIsTheRecordedOne(t *testing.T) {
	bundle, err := fs.ReadFile(JSV2(), jsBundleV2)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundle)
	if got := hex.EncodeToString(sum[:]); got != jsBundleSHA256V2 {
		t.Fatalf("%s has SHA-256 %s, and the recorded file has %s. "+
			"It is not edited by hand: js/vendor/RECORD.md says how it "+
			"is made, and how to raise a version.", jsBundleV2, got,
			jsBundleSHA256V2)
	}
	record, err := os.ReadFile(filepath.Join("js", "vendor", "RECORD.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(record, []byte(jsBundleSHA256V2)) {
		t.Errorf("js/vendor/RECORD.md does not record the file's "+
			"SHA-256, %s", jsBundleSHA256V2)
	}
}

// jsLayoutV2 builds what an app deploys, in a temporary directory: the
// files of JSV2 under one path, with v1's twin, the twin's tests and
// the vectors beside them. The tests then run against exactly the
// files JSV2 embeds, so a file left out of the embed fails here and
// not in somebody's browser.
func jsLayoutV2(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	served := filepath.Join(root, "js")
	write := func(path string, content []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range jsFilesV2(t) {
		content, err := fs.ReadFile(JSV2(), file)
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(served, filepath.FromSlash(file)), content)
	}
	write(filepath.Join(served, "crypto.mjs"), JS())
	for _, file := range jsTestFilesV2 {
		content, err := os.ReadFile(filepath.Join("js", file))
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(served, file), content)
	}
	vectors, err := os.ReadFile(filepath.Join("testdata", "golden-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, "testdata", "golden-v2.json"), vectors)
	return served
}

// TestJSTwinV2 runs the twin's own tests under node: every vector on
// each backend, the admission of backends and failing closed, and the
// corruption properties. Skipped without node, as TestJSTwin is.
func TestJSTwinV2(t *testing.T) {
	nodetest.Node(t)
	served := jsLayoutV2(t)
	for _, file := range jsTestFilesV2 {
		if !strings.HasSuffix(file, ".test.mjs") {
			continue
		}
		t.Run(file, func(t *testing.T) {
			nodetest.Run(t, nodetest.Cmd{
				Dir: served, Args: []string{"--test", file},
			})
		})
	}
}

// crossCaseV2 is one envelope and one signature that Go made afresh,
// for the JS twin to open and verify, and the inputs for it to seal
// and sign in its turn.
type crossCaseV2 struct {
	Context      string `json:"context"`
	AAD          string `json:"aad"`
	Plaintext    string `json:"plaintext"`
	Message      string `json:"message"`
	GoSealed     string `json:"go_sealed"`
	GoSignature  string `json:"go_signature"`
	GoBoxPublic  string `json:"go_box_public"`
	GoSignPublic string `json:"go_sign_public"`
}

type crossAnswerV2 struct {
	Using      map[string]string `json:"using"`
	BoxPublic  string            `json:"box_public"`
	SignPublic string            `json:"sign_public"`
	Cases      []struct {
		Opened      string `json:"opened"`
		OpenError   string `json:"open_error"`
		Verified    bool   `json:"verified"`
		JSSealed    string `json:"js_sealed"`
		JSSignature string `json:"js_signature"`
	} `json:"cases"`
}

// crossCasesV2 seals each golden plaintext afresh, under its context
// and AAD, and signs a golden message under the same context.
func crossCasesV2(
	t *testing.T, golden *goldenV2, box *BoxKey, sign *SignKey,
) []crossCaseV2 {
	t.Helper()
	var cases []crossCaseV2
	for index, vector := range golden.Seal {
		message := golden.Sign[index%len(golden.Sign)].Message
		sealed, err := SealV2(box.Public(), vector.Context,
			unhex(t, vector.AAD), unhex(t, vector.Plaintext))
		if err != nil {
			t.Fatalf("%s: SealV2: %v", vector.Name, err)
		}
		signature, err := SignV2(sign, vector.Context, unhex(t, message))
		if err != nil {
			t.Fatalf("%s: SignV2: %v", vector.Name, err)
		}
		cases = append(cases, crossCaseV2{
			Context: vector.Context, AAD: vector.AAD,
			Plaintext: vector.Plaintext, Message: message,
			GoSealed:     hex.EncodeToString(sealed),
			GoSignature:  hex.EncodeToString(signature),
			GoBoxPublic:  hex.EncodeToString(box.Public()),
			GoSignPublic: hex.EncodeToString(sign.Public()),
		})
	}
	return cases
}

// TestGoAndTheJSTwinOpenAndVerifyEachOthers is the differential of the
// spec's section 7. Sealing and hedged signing give new bytes each
// time, so no vector can hold them: what Go seals and signs afresh the
// twin must open and verify, and the other way round, on each of the
// twin's backends.
func TestGoAndTheJSTwinOpenAndVerifyEachOthers(t *testing.T) {
	nodetest.Node(t)
	golden := loadGoldenV2(t)
	box := golden.boxKey(t, "box-a")
	sign := golden.signKey(t, "sign-a")
	seeds := map[string]string{
		"box_seed":  hex.EncodeToString(box.Seed()),
		"sign_seed": hex.EncodeToString(sign.Seed()),
	}
	for _, backend := range []string{"native", "fallback"} {
		t.Run(backend, func(t *testing.T) {
			cases := crossCasesV2(t, golden, box, sign)
			asked, err := json.Marshal(map[string]any{
				"backend": backend, "cases": cases,
				"box_seed": seeds["box_seed"], "sign_seed": seeds["sign_seed"],
			})
			if err != nil {
				t.Fatal(err)
			}
			var answer crossAnswerV2
			out := nodetest.Run(t, nodetest.Cmd{
				Dir: "js", Args: []string{"cross-v2.mjs"}, Stdin: asked,
			})
			if err := json.Unmarshal(out, &answer); err != nil {
				t.Fatalf("cross-v2.mjs wrote %q: %v", out, err)
			}
			t.Logf("the twin's backends: %v", answer.Using)
			checkCrossV2(t, backend, cases, answer, box, sign)
		})
	}
}

func checkCrossV2(
	t *testing.T, backend string, cases []crossCaseV2, answer crossAnswerV2,
	box *BoxKey, sign *SignKey,
) {
	t.Helper()
	if backend == "fallback" && (answer.Using["mlkem"] != "noble" ||
		answer.Using["mldsa"] != "noble") {
		t.Fatalf("the fallback was asked for, and the twin used %v",
			answer.Using)
	}
	if answer.BoxPublic != hex.EncodeToString(box.Public()) ||
		answer.SignPublic != hex.EncodeToString(sign.Public()) {
		t.Fatal("the twin's public keys for the two seeds are not Go's")
	}
	if len(answer.Cases) != len(cases) {
		t.Fatalf("the twin answered %d cases of %d", len(answer.Cases),
			len(cases))
	}
	for index, one := range answer.Cases {
		asked := cases[index]
		if one.Opened != asked.Plaintext || one.OpenError != "" {
			t.Errorf("case %d: the twin did not open what Go sealed: %s",
				index, one.OpenError)
		}
		if !one.Verified {
			t.Errorf("case %d: the twin did not verify what Go signed",
				index)
		}
		opened, err := OpenV2(box, asked.Context, unhex(t, asked.AAD),
			unhex(t, one.JSSealed))
		if err != nil || !bytes.Equal(opened, unhex(t, asked.Plaintext)) {
			t.Errorf("case %d: Go did not open what the twin sealed: %v",
				index, err)
		}
		if !VerifyV2(sign.Public(), asked.Context, unhex(t, asked.Message),
			unhex(t, one.JSSignature)) {
			t.Errorf("case %d: Go did not verify what the twin signed",
				index)
		}
	}
}
