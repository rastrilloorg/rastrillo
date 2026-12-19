package rastrillo

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// recovery is a signed tag whose release amadan holds in full and
// GitHub not at all, so hack/release.sh -n copies amadan's files
// across. The scripts are copies that trust a test key, and curl and gh
// are stand-ins that serve the forge directory.
type recovery struct {
	t                           *testing.T
	script, repo, forge, binDir string
	// linked names platforms whose tarball holds its directory as a
	// symlink to the directory given, rather than as a directory.
	linked map[string]string
}

const recoveryTag = "v0.99.0"

func newRecovery(t *testing.T) *recovery {
	signer, key := testSigner(t)
	hack := filepath.Dir(signer)
	original, err := os.ReadFile("hack/release.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(hack, "release.sh")
	if err := os.WriteFile(script, original, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := &recovery{t: t, script: script, repo: t.TempDir(),
		forge: t.TempDir(), binDir: t.TempDir()}
	origin := t.TempDir()
	fixture.git(origin, "init", "-q", "--bare")
	writeFiles(t, fixture.repo, map[string]string{
		"CHANGELOG.md": "## " + recoveryTag + "\n\nNotes.\n",
	})
	fixture.git(fixture.repo, "init", "-q", "-b", "main")
	fixture.git(fixture.repo, "add", "-A")
	fixture.git(fixture.repo, "commit", "-q", "-m", "x")
	fixture.git(fixture.repo, "-c", "gpg.format=ssh",
		"-c", "user.signingkey="+key, "tag", "-s", "-m", recoveryTag,
		recoveryTag)
	fixture.git(fixture.repo, "remote", "add", "origin", origin)
	fixture.git(fixture.repo, "push", "-q", "origin", "main", recoveryTag)
	fixture.standIns()
	return fixture
}

func (fixture *recovery) git(dir string, args ...string) {
	fixture.t.Helper()
	run := exec.Command("git", append([]string{"-c", "user.name=t",
		"-c", "user.email=t@example.org"}, args...)...)
	run.Dir = dir
	if out, err := run.CombinedOutput(); err != nil {
		fixture.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// standIns writes a curl that serves the forge directory as amadan's
// release page and files, and a gh that finds no release on GitHub.
func (fixture *recovery) standIns() {
	curl := `#!/bin/sh
out=
while [ $# -gt 1 ]; do
	case $1 in -o) out=$2; shift ;; esac
	shift
done
if [ -n "$out" ]; then cp "` + fixture.forge + `/${1##*/}" "$out"; exit; fi
for f in ` + fixture.forge + `/*; do
	echo "<a href=\"/-/releases/` + recoveryTag + `/${f##*/}\">"
done
printf '\n200'
`
	gh := "#!/bin/sh\necho 'release not found'\nexit 1\n"
	for name, script := range map[string]string{"curl": curl, "gh": gh} {
		err := os.WriteFile(filepath.Join(fixture.binDir, name),
			[]byte(script), 0o755)
		if err != nil {
			fixture.t.Fatal(err)
		}
	}
}

// hold puts a tarball per platform on the forge, each holding the file
// binaries names for it (none when absent), and a checksums.txt over
// them, less any named in unlisted, with a signature beside it.
func (fixture *recovery) hold(binaries map[string]string,
	unlisted ...string) {
	test := fixture.t
	var sums strings.Builder
	for _, target := range []string{
		"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64",
	} {
		name := "rastrillo_" + recoveryTag + "_" + target
		files := map[string]string{name + "/LICENSE": "licence\n"}
		if binary, ok := binaries[target]; ok {
			content, err := os.ReadFile(binary)
			if err != nil {
				test.Fatal(err)
			}
			files[name+"/rastrillo"] = string(content)
		}
		staged := test.TempDir()
		writeFiles(test, staged, files)
		if outside, ok := fixture.linked[target]; ok {
			os.RemoveAll(filepath.Join(staged, name))
			err := os.Symlink(outside, filepath.Join(staged, name))
			if err != nil {
				test.Fatal(err)
			}
		}
		tarball := filepath.Join(fixture.forge, name+".tar.gz")
		tar := exec.Command("tar", "-C", staged, "-czf", tarball, name)
		if out, err := tar.CombinedOutput(); err != nil {
			test.Fatalf("tar: %v: %s", err, out)
		}
		content, _ := os.ReadFile(tarball)
		if !strings.Contains(strings.Join(unlisted, " "), target) {
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(content),
				name+".tar.gz")
		}
	}
	writeFiles(test, fixture.forge, map[string]string{
		"checksums.txt": sums.String(), "checksums.txt.sig": "sig\n",
	})
}

// copyAcross runs the rehearsal that copies amadan's release to GitHub,
// with a signer whose verify exits with verifyExit. A rehearsal keeps
// its scratch directory for reading, so the run's TMPDIR is the test's
// own and goes with it.
func (fixture *recovery) copyAcross(verifyExit string) string {
	signer, _ := fakeSigner(fixture.t, verifyExit)
	run := exec.Command("sh", fixture.script, "-n", "-sign", signer,
		recoveryTag)
	run.Dir = fixture.repo
	run.Env = append(os.Environ(), "MIRROR_REMOTE=origin",
		"SBOM_AFTER=v9.0.0", "TMPDIR="+fixture.t.TempDir(),
		"PATH="+fixture.binDir+string(os.PathListSeparator)+
			os.Getenv("PATH"))
	out, _ := run.CombinedOutput()
	return string(out)
}

// A release copied from one forge to the other is checked against the
// signature and the checksums it covers before anything in it is
// unpacked, so a forge's archive is never opened unauthenticated.
func TestReleaseRecoveryChecksTheSignatureFirst(t *testing.T) {
	for _, tool := range []string{"git", "tar", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	fixture := newRecovery(t)
	fixture.hold(nil)
	out := fixture.copyAcross("1")
	if !strings.Contains(out, "does not verify against its checksums.txt") {
		t.Errorf("a bad signature was not the refusal:\n%s", out)
	}
	fixture.hold(nil, "linux_arm64")
	out = fixture.copyAcross("0")
	if !strings.Contains(out, "checksums.txt does not list "+
		"rastrillo_"+recoveryTag+"_linux_arm64.tar.gz") {
		t.Errorf("a tarball the signed checksums miss was not refused:\n%s",
			out)
	}
}

// Each copied tarball unpacks alone and must hold its own platform's
// binary, so one archive cannot stand in for another's.
func TestReleaseRecoveryChecksEachPlatformsBinary(t *testing.T) {
	for _, tool := range []string{"git", "tar", "sha256sum", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	fixture := newRecovery(t)
	fixture.hold(nil)
	out := fixture.copyAcross("0")
	missing := "rastrillo_" + recoveryTag + "_darwin_amd64.tar.gz has no " +
		"binary"
	if !strings.Contains(out, missing) {
		t.Errorf("a tarball with no binary was not refused:\n%s", out)
	}
	linux := tinyBinary(t, "linux", runtime.GOARCH)
	fixture.hold(map[string]string{"darwin_amd64": linux})
	out = fixture.copyAcross("0")
	if !strings.Contains(out, "holds a binary for linux/"+runtime.GOARCH+
		", not darwin/amd64") {
		t.Errorf("another platform's binary was not refused:\n%s", out)
	}
	// A right-platform binary, reached through a symlink in the archive.
	outside := t.TempDir()
	darwin := tinyBinary(t, "darwin", "amd64")
	content, err := os.ReadFile(darwin)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, outside, map[string]string{"rastrillo": string(content)})
	fixture.linked = map[string]string{"darwin_amd64": outside}
	fixture.hold(nil)
	out = fixture.copyAcross("0")
	if !strings.Contains(out, "rastrillo_"+recoveryTag+"_darwin_amd64 "+
		"directory leads outside the archive") {
		t.Errorf("a binary outside its archive was not refused:\n%s", out)
	}
}

// tinyBinary builds a program that does nothing, for goos and goarch.
func tinyBinary(t *testing.T, goos, goarch string) string {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"main.go": "package main\n\n" +
		"func main() {}\n"})
	build := exec.Command("go", "build", "-o", "tiny", "main.go")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch,
		"CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	return filepath.Join(dir, "tiny")
}
