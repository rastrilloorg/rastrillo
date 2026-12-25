package rastrillo

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// releaseFiles is the file list hack/release.sh gives tag's release,
// with SBOM_AFTER and SIGN_AFTER from settings or else the script's own.
func releaseFiles(t *testing.T, tag string, settings ...string) []string {
	t.Helper()
	cmd := exec.Command("sh", "hack/release.sh", "-files", tag)
	cmd.Env = append(os.Environ(), "SBOM_AFTER=", "SIGN_AFTER=")
	cmd.Env = append(cmd.Env, settings...)
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		t.Fatalf("hack/release.sh -files %s: %v: %s", tag, err, exit.Stderr)
	}
	if err != nil {
		t.Fatalf("hack/release.sh -files %s: %v", tag, err)
	}
	return strings.Fields(string(out))
}

func tarballs(tag string) []string {
	var names []string
	for _, target := range []string{
		"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64",
	} {
		names = append(names, "rastrillo_"+tag+"_"+target+".tar.gz")
	}
	return names
}

func sboms(tag string) []string {
	var names []string
	for _, tarball := range tarballs(tag) {
		base := strings.TrimSuffix(tarball, ".tar.gz")
		names = append(names, base+".cdx.json")
	}
	return append(names, "rastrillo_"+tag+"_module.cdx.json")
}

// TestReleaseFilesStartAfterTheCut checks where SBOMs and signatures
// begin. A published release's files cannot be replaced on amadan, and
// its checksums.txt lists only the files it has: if an older tag were
// expected to carry an SBOM, release-check would call every release
// incomplete and release would try to add files that checksums.txt
// does not cover. A later tag that lacks one must be reported.
func TestReleaseFilesStartAfterTheCut(t *testing.T) {
	published := append(tarballs("v0.47.0"), "checksums.txt")
	if got := releaseFiles(t, "v0.47.0"); !slices.Equal(got, published) {
		t.Errorf("v0.47.0, already published, would carry %v", got)
	}
	for _, tag := range []string{"v0.47.1", "v0.48.0", "v0.100.0"} {
		want := append(tarballs(tag), sboms(tag)...)
		want = append(want, "checksums.txt", "checksums.txt.sig")
		if got := releaseFiles(t, tag); !slices.Equal(got, want) {
			t.Errorf("%s carries %v, want %v", tag, got, want)
		}
	}
	got := releaseFiles(t, "v0.48.0", "SIGN_AFTER=v0.48.0")
	if slices.Contains(got, "checksums.txt.sig") {
		t.Errorf("v0.48.0 needs a signature though it is SIGN_AFTER")
	}
	got = releaseFiles(t, "v0.48.1", "SIGN_AFTER=v0.48.0")
	if got[len(got)-1] != "checksums.txt.sig" {
		t.Errorf("v0.48.1, after SIGN_AFTER, carries %v, no signature", got)
	}
}

// A tag name may hold $(...), a backtick or a semicolon, and release
// runs on the machine with the release key. The tag must reach
// release.sh as one value, and release.sh must refuse any name that is
// not a version before it asks a forge or git about it.
func TestReleaseRefusesATagThatIsNotAVersion(t *testing.T) {
	for _, tool := range []string{"make", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	// A release.sh that got past its tag check stops at its first git
	// call here, rather than asking origin.
	env := append(os.Environ(), "GIT_DIR="+t.TempDir())
	for _, tag := range []string{
		"v1.2.3;true", "v1.2.3 v1.2.4", "1.2.3", "v1.2", "v1.2.3-",
		"v1.2.3\nv1.2.4",
	} {
		publish := exec.Command("sh", "hack/release.sh", "-n", tag)
		publish.Env = env
		out, err := publish.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "not a release tag") {
			t.Errorf("release.sh -n %q was not refused as a tag: %v\n%s",
				tag, err, out)
		}
	}
	marker := filepath.Join(t.TempDir(), "ran")
	for _, overrides := range [][]string{
		{"TAG=v9.0.0`touch " + marker + "`"},
		{"TAG=v9.0.0$(shell touch " + marker + ")"},
		{"TAG=-check"},
	} {
		out := makeRelease(t, env, overrides...)
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("make release %q ran shell:\n%s", overrides, out)
		}
		if !strings.Contains(out, "not a release tag") {
			t.Errorf("make release %q was not refused as a tag:\n%s",
				overrides, out)
		}
	}
	out := makeRelease(t, append(env, "TAG=v9.0.0$(shell touch "+marker+")"))
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("make release ran a TAG from the environment:\n%s", out)
	}

	out = makeRelease(t, env, "TAG=v9.0.0")
	if !strings.Contains(out, "v9.0.0 is not on origin") {
		t.Errorf("make release TAG=v9.0.0 did not reach origin's check:\n%s",
			out)
	}
}

func makeRelease(t *testing.T, env []string, overrides ...string) string {
	t.Helper()
	release := exec.Command("make", append([]string{"release"},
		overrides...)...)
	release.Env = env
	out, _ := release.CombinedOutput()
	return string(out)
}

// Every publishing run builds and checks all four platforms, whatever
// the environment says, or a release signed over part of its files
// could never be completed.
func TestReleaseCoversEveryPlatform(t *testing.T) {
	got := releaseFiles(t, "v0.48.1", "PLATFORMS=linux/amd64")
	for _, tarball := range tarballs("v0.48.1") {
		if !slices.Contains(got, tarball) {
			t.Errorf("PLATFORMS=linux/amd64 dropped %s from %v", tarball, got)
		}
	}
}

// releaseSBOM is the head of an SBOM as cyclonedx-gomod v1.12.0 lays it
// out, with toolHash as the hash it records of its own executable.
func releaseSBOM(toolHash string) string {
	return `{
  "metadata": {
    "tools": [
      {
        "vendor": "CycloneDX",
        "name": "cyclonedx-gomod",
        "version": "v1.12.0",
        "hashes": [
          {
            "alg": "SHA-256",
            "content": "` + toolHash + `"
          }
        ],
        "externalReferences": []
      }
    ]
  },
  "components": [
    {
      "name": "std",
      "hashes": [
        {
          "alg": "SHA-256",
          "content": "c0ffee"
        }
      ]
    }
  ]
}
`
}

// TestReleaseSBOMsDoNotDependOnTheReleaseHost checks that the tool's
// hashes of its own executable, which differ between an amd64 and an
// arm64 release host, are dropped, and nothing else is. Otherwise a
// release interrupted on one host fails agree when retried on another.
func TestReleaseSBOMsDoNotDependOnTheReleaseHost(t *testing.T) {
	dir := t.TempDir()
	amd := dir + "/amd64.cdx.json"
	arm := dir + "/arm64.cdx.json"
	for path, hash := range map[string]string{amd: "aaaa", arm: "bbbb"} {
		err := os.WriteFile(path, []byte(releaseSBOM(hash)), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	tidy := exec.Command("sh", "hack/release.sh", "-tidy-sbom", amd, arm)
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("-tidy-sbom: %v: %s", err, out)
	}
	amdSBOM, _ := os.ReadFile(amd)
	armSBOM, _ := os.ReadFile(arm)
	if !bytes.Equal(amdSBOM, armSBOM) {
		t.Errorf("SBOMs from two hosts differ after tidying:\n%s\n%s",
			amdSBOM, armSBOM)
	}
	if !json.Valid(amdSBOM) {
		t.Errorf("tidied SBOM is not JSON:\n%s", amdSBOM)
	}
	if !bytes.Contains(amdSBOM, []byte(`"c0ffee"`)) {
		t.Errorf("tidying dropped a component's hash:\n%s", amdSBOM)
	}
	again := exec.Command("sh", "hack/release.sh", "-tidy-sbom", amd)
	if again.Run() == nil {
		t.Errorf("-tidy-sbom accepted an SBOM with no tool hashes to drop")
	}
}

// fakeSigner writes a signer that logs each step it is asked for to
// log, and whose verify exits with verifyExit.
func fakeSigner(t *testing.T, verifyExit string) (signer, log string) {
	t.Helper()
	dir := t.TempDir()
	signer, log = dir+"/signer", dir+"/log"
	script := "#!/bin/sh\necho \"$1\" >>" + log + "\n" +
		"case $1 in sign) echo sig >\"$3\" ;; verify) exit " +
		verifyExit + " ;; esac\n"
	if err := os.WriteFile(signer, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return signer, log
}

// TestReleaseSignRehearsalRunsTheSigner checks that a rehearsal calls
// both sign and verify, and fails when either does, so a broken signer
// is found before any release needs it.
func TestReleaseSignRehearsalRunsTheSigner(t *testing.T) {
	signer, log := fakeSigner(t, "0")
	try := exec.Command("sh", "hack/release.sh", "-sign", signer, "-try-sign")
	if out, err := try.CombinedOutput(); err != nil {
		t.Fatalf("-try-sign: %v: %s", err, out)
	}
	steps, _ := os.ReadFile(log)
	if string(steps) != "sign\nverify\n" {
		t.Errorf("the signer was asked for %q, want sign then verify", steps)
	}
	bad, _ := fakeSigner(t, "1")
	try = exec.Command("sh", "hack/release.sh", "-sign", bad, "-try-sign")
	if out, err := try.CombinedOutput(); err == nil {
		t.Errorf("-try-sign passed a signature that fails verify: %s", out)
	}
	try = exec.Command("sh", "hack/release.sh",
		"-sign", t.TempDir()+"/missing", "-try-sign")
	if out, err := try.CombinedOutput(); err == nil {
		t.Errorf("-try-sign passed with no signer at all: %s", out)
	}
}

// The committed fixture was signed with the release key itself, so a
// changed allowed_signers or a broken verify step fails here, not in
// front of someone checking a download.
func TestReleaseKeyVerifiesItsFixture(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	verify := func(file string) error {
		return exec.Command("sh", "hack/sign-ssh.sh", "verify", file,
			"testdata/release/signed.txt.sig").Run()
	}
	if err := verify("testdata/release/signed.txt"); err != nil {
		t.Fatalf("the release key's fixture does not verify: %v", err)
	}
	changed := filepath.Join(t.TempDir(), "signed.txt")
	os.WriteFile(changed,
		[]byte("Rastrillo release key test fixture!\n"), 0o644)
	if verify(changed) == nil {
		t.Error("a changed fixture verified against the original signature")
	}
}

// testSigner copies hack/sign-ssh.sh beside an allowed_signers that
// trusts a new key instead of the release key, and returns the copy
// and the key's private half.
func testSigner(t *testing.T) (script, key string) {
	t.Helper()
	for _, tool := range []string{"ssh-keygen", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	dir := t.TempDir()
	key = filepath.Join(dir, "key")
	keygen := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "",
		"-f", key)
	if out, err := keygen.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(public))
	signers := `release@rastrillo.org namespaces="file,git" ` +
		fields[0] + " " + fields[1] + "\n"
	err = os.WriteFile(filepath.Join(dir, "allowed_signers"),
		[]byte(signers), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile("hack/sign-ssh.sh")
	if err != nil {
		t.Fatal(err)
	}
	script = filepath.Join(dir, "sign-ssh.sh")
	if err := os.WriteFile(script, original, 0o755); err != nil {
		t.Fatal(err)
	}
	return script, key
}

// A signed tag vouches for its own name and a commit. Someone who can
// push tags but has no key could otherwise point refs/tags/vNEW at an
// older release's signed tag object and ship the old code as vNEW.
func TestReleaseTagSignatureNamesTheTag(t *testing.T) {
	script, key := testSigner(t)
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		run := exec.Command("git", append([]string{"-c", "user.name=t",
			"-c", "user.email=t@example.org", "-c", "gpg.format=ssh",
			"-c", "user.signingkey=" + key}, args...)...)
		run.Dir = repo
		out, err := run.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("tag", "-s", "-m", "v0.98.0", "v0.98.0")
	git("update-ref", "refs/tags/v0.100.0", git("rev-parse", "v0.98.0"))
	git("tag", "-s", "-m", "v0.101.0", "v0.101.0", "HEAD^{tree}")
	verify := func(tag ...string) ([]byte, error) {
		run := exec.Command("sh", append([]string{script, "verify-tag"},
			tag...)...)
		run.Dir = repo
		return run.CombinedOutput()
	}
	if out, err := verify("v0.98.0"); err != nil {
		t.Fatalf("verify-tag refused a tag the key signed: %v: %s", err, out)
	}
	if out, err := verify("v0.100.0"); err == nil {
		t.Errorf("verify-tag passed v0.100.0, v0.98.0's tag under "+
			"another name: %s", out)
	}
	if out, err := verify("v0.101.0"); err == nil {
		t.Errorf("verify-tag passed a signed tag of a tree: %s", out)
	}
	// release.sh resolves the tag once and hands verify-tag the object.
	object := git("rev-parse", "refs/tags/v0.98.0")
	if out, err := verify("v0.98.0", object); err != nil {
		t.Errorf("verify-tag refused v0.98.0's own object: %v: %s", err, out)
	}
	if out, err := verify("v0.99.0", object); err == nil {
		t.Errorf("verify-tag passed v0.98.0's object as v0.99.0: %s", out)
	}
}

// release.sh publishes a signed release only from a tag the release
// key signed. An unsigned tag and one signed by any other SSH key must
// both be refused; git verify-tag alone would also take a trusted GPG
// signature.
func TestReleaseTagNeedsTheReleaseKey(t *testing.T) {
	for _, tool := range []string{"ssh-keygen", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	script, _ := filepath.Abs("hack/sign-ssh.sh")
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		run := exec.Command("git", append([]string{"-c", "user.name=t",
			"-c", "user.email=t@example.org"}, args...)...)
		run.Dir = repo
		if out, err := run.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "x")
	git("tag", "-a", "-m", "x", "unsigned")
	key := filepath.Join(t.TempDir(), "other")
	keygen := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "",
		"-f", key)
	if out, err := keygen.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	git("-c", "gpg.format=ssh", "-c", "user.signingkey="+key+".pub",
		"tag", "-s", "-m", "x", "other")
	for _, tag := range []string{"unsigned", "other"} {
		verify := exec.Command("sh", script, "verify-tag", tag)
		verify.Dir = repo
		if out, err := verify.CombinedOutput(); err == nil {
			t.Errorf("verify-tag accepted %s: %s", tag, out)
		}
	}
}
