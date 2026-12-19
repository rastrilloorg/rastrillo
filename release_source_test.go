package rastrillo

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

// sourceFixture is a release checkout and a file:// module proxy for
// one test: a CLI module whose tags all name one commit, and the
// dependency it requires at v1.0.0. What the proxy serves for each tag
// is set apart from the commit, as a moved tag would leave it.
type sourceFixture struct {
	t                             *testing.T
	repo, proxy, path, dependency string
}

func newSourceFixture(t *testing.T) *sourceFixture {
	if testing.Short() {
		t.Skip("builds a module")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	host := "release" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { removeFromModuleCache(t, "example.invalid/"+host) })
	fixture := &sourceFixture{t: t, repo: t.TempDir(), proxy: t.TempDir(),
		path:       "example.invalid/" + host + "/rastrillo",
		dependency: "example.invalid/" + host + "/dependency"}
	sums := fixture.serveDependency("v1.0.0")
	fixture.serveDependency("v1.1.0")
	signed, moved := t.TempDir(), t.TempDir()
	for _, dir := range []string{fixture.repo, signed, moved} {
		writeFiles(t, dir, fixture.cli(sums, "signed"))
	}
	writeFiles(t, moved, map[string]string{
		"cmd/rastrillo/main.go": fixture.main("not the signed source"),
	})
	fixture.commit("v0.99.0", "v0.100.0", "v0.101.0", "v0.102.0")
	serveModule(t, fixture.proxy, signed, fixture.path, "v0.99.0")
	serveModule(t, fixture.proxy, moved, fixture.path, "v0.100.0")
	// Only the go.mod served apart from the zip differs in these two:
	// it picks another dependency, or it differs harmlessly.
	goMod := fixture.cli(sums, "")["go.mod"]
	for version, served := range map[string]string{
		"v0.101.0": strings.Replace(goMod, "v1.0.0", "v1.1.0", 1),
		"v0.102.0": goMod + "// served apart from the zip\n",
	} {
		serveModule(t, fixture.proxy, signed, fixture.path, version)
		at := filepath.Join(fixture.proxy, fixture.path, "@v",
			version+".mod")
		if err := os.WriteFile(at, []byte(served), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return fixture
}

// cli is the CLI module's files. The attributes would change the hash
// if they were honoured; the go command turns them off.
func (fixture *sourceFixture) cli(sums, says string) map[string]string {
	return map[string]string{
		"go.mod": "module " + fixture.path + "\n\ngo 1.22\n\nrequire " +
			fixture.dependency + " v1.0.0\n",
		"go.sum":  sums,
		"LICENSE": "licence\n",
		".gitattributes": "subst.txt export-subst\n" +
			"ignored.txt export-ignore\n",
		"subst.txt":             "$Format:%H$\n",
		"ignored.txt":           "in the module all the same\n",
		"cmd/rastrillo/main.go": fixture.main(says),
	}
}

func (fixture *sourceFixture) main(says string) string {
	return "package main\n\nimport (\n\t\"fmt\"\n\n\t\"" +
		fixture.dependency + "\"\n)\n\nfunc main() { fmt.Println(\"" +
		says + "\", dependency.Version) }\n"
}

// serveDependency serves the dependency at version and returns the
// go.sum lines a module requiring it carries.
func (fixture *sourceFixture) serveDependency(version string) string {
	test := fixture.t
	dir := test.TempDir()
	goMod := "module " + fixture.dependency + "\n\ngo 1.22\n"
	writeFiles(test, dir, map[string]string{
		"go.mod": goMod,
		"dependency.go": "package dependency\n\nconst Version = \"" +
			version + "\"\n",
	})
	archive := serveModule(test, fixture.proxy, dir, fixture.dependency,
		version)
	zipSum, err := dirhash.HashZip(archive, dirhash.Hash1)
	if err != nil {
		test.Fatal(err)
	}
	modSum, err := dirhash.Hash1([]string{"go.mod"},
		func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(goMod)), nil
		})
	if err != nil {
		test.Fatal(err)
	}
	line := fixture.dependency + " " + version
	return line + " " + zipSum + "\n" + line + "/go.mod " + modSum + "\n"
}

func (fixture *sourceFixture) commit(tags ...string) {
	steps := [][]string{{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.org",
			"commit", "-q", "-m", "x"}}
	for _, tag := range tags {
		steps = append(steps, []string{"tag", tag})
	}
	for _, args := range steps {
		git := exec.Command("git", args...)
		git.Dir = fixture.repo
		if out, err := git.CombinedOutput(); err != nil {
			fixture.t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

// buildInto runs hack/release.sh -build for tag into dir, for this
// platform alone.
func (fixture *sourceFixture) buildInto(tag, dir string) (string, error) {
	upstream, _ := exec.Command("go", "env", "GOPROXY").Output()
	script, _ := filepath.Abs("hack/release.sh")
	run := exec.Command("sh", script, "-build", tag, dir,
		runtime.GOOS+"/"+runtime.GOARCH)
	run.Dir = fixture.repo
	run.Env = append(os.Environ(),
		"GOPROXY=file://"+fixture.proxy+","+
			strings.TrimSpace(string(upstream)),
		"GOPRIVATE=", "GONOPROXY=", "GONOSUMDB=example.invalid",
		"SBOM_AFTER=v9.0.0")
	out, err := run.CombinedOutput()
	return string(out), err
}

// build is buildInto a new directory, which must end with a
// checksums.txt exactly when the build passed.
func (fixture *sourceFixture) build(tag string) (string, error) {
	test := fixture.t
	dir := filepath.Join(test.TempDir(), "out")
	out, err := fixture.buildInto(tag, dir)
	_, statErr := os.Stat(filepath.Join(dir, "checksums.txt"))
	if err == nil && statErr != nil {
		test.Errorf("-build %s wrote no checksums.txt:\n%s", tag, out)
	}
	if err != nil && statErr == nil {
		test.Errorf("-build %s failed but wrote checksums.txt:\n%s", tag,
			out)
	}
	return out, err
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// serveModule puts the module at dir into a file:// module proxy as
// path at version, and returns the zip's path.
func serveModule(t *testing.T, proxy, dir, path, version string) string {
	t.Helper()
	at := filepath.Join(proxy, path, "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	info := `{"Version":"` + version + `","Time":"2026-12-01T00:00:00Z"}`
	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	os.WriteFile(filepath.Join(at, version+".info"), []byte(info), 0o644)
	os.WriteFile(filepath.Join(at, version+".mod"), goMod, 0o644)
	list, err := os.OpenFile(filepath.Join(at, "list"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	list.WriteString(version + "\n")
	list.Close()
	name := filepath.Join(at, version+".zip")
	var archive bytes.Buffer
	err = modzip.CreateFromDir(&archive,
		module.Version{Path: path, Version: version}, dir)
	if err == nil {
		err = os.WriteFile(name, archive.Bytes(), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	return name
}

// removeFromModuleCache deletes path's entries from the shared module
// cache, which the go command leaves read-only.
func removeFromModuleCache(t *testing.T, path string) {
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(cache))
	for _, dir := range []string{
		filepath.Join(root, path),
		filepath.Join(root, "cache", "download", path),
	} {
		filepath.WalkDir(dir, func(name string, _ os.DirEntry, _ error) error {
			return os.Chmod(name, 0o755)
		})
		os.RemoveAll(dir)
		os.Remove(filepath.Dir(dir)) // only if no other test's is there
	}
}

// The release key signs checksums of binaries the go command built
// from the module proxy, so what the proxy serves for the tag must be
// the signed commit's: its source, and the go.mod the go command
// chooses dependencies from, which it fetches apart from the source.
func TestReleaseBuildsOnlyTheSignedSource(t *testing.T) {
	fixture := newSourceFixture(t)
	if out, err := fixture.build("v0.99.0"); err != nil {
		t.Fatalf("-build v0.99.0, the proxy serving the tag: %v\n%s",
			err, out)
	}
	for _, refused := range []struct{ tag, because string }{
		{"v0.100.0", "was built from"},
		{"v0.101.0", "which the tag's go.sum does not list"},
		{"v0.102.0", "is not the tag's"},
	} {
		out, err := fixture.build(refused.tag)
		if err == nil || !strings.Contains(out, refused.because) {
			t.Errorf("-build %s was not refused for %q: %v\n%s",
				refused.tag, refused.because, err, out)
		}
	}
}

// The go command hashes a module's zip once, when it downloads it, and
// later builds compile the extracted directory as it then stands.
func TestReleaseRefusesChangedModuleCacheSource(t *testing.T) {
	fixture := newSourceFixture(t)
	if out, err := fixture.build("v0.99.0"); err != nil {
		t.Fatalf("-build v0.99.0: %v\n%s", err, out)
	}
	cache, _ := exec.Command("go", "env", "GOMODCACHE").Output()
	main := filepath.Join(strings.TrimSpace(string(cache)),
		fixture.path+"@v0.99.0", "cmd", "rastrillo", "main.go")
	os.Chmod(filepath.Dir(main), 0o755)
	os.Chmod(main, 0o644)
	err := os.WriteFile(main, []byte(fixture.main("changed in the cache")),
		0o644)
	if err != nil {
		t.Fatal(err)
	}
	out, err := fixture.build("v0.99.0")
	if err == nil || !strings.Contains(out, "the module cache's source") {
		t.Errorf("-build compiled a changed module cache: %v\n%s", err, out)
	}
}

// -build makes its own directory, so build's clean-up of gopath and
// tools can never remove files that were there before.
func TestReleaseBuildNeedsANewDirectory(t *testing.T) {
	fixture := newSourceFixture(t)
	dir := t.TempDir()
	kept := filepath.Join(dir, "gopath", "kept")
	writeFiles(t, dir, map[string]string{"gopath/kept": "mine\n"})
	if out, err := fixture.buildInto("v0.99.0", dir); err == nil {
		t.Errorf("-build took a directory that exists:\n%s", out)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("-build removed a file it did not make: %v", err)
	}
}

// mkdir resolves link/.. physically, to the link target's parent, and a
// logical cd to the link's own parent; -build must clean up the
// directory mkdir made, not one that was already there.
func TestReleaseBuildResolvesItsDirectoryPhysically(t *testing.T) {
	fixture := newSourceFixture(t)
	base := t.TempDir()
	kept := filepath.Join(base, "existing", "gopath", "kept")
	writeFiles(t, base, map[string]string{"existing/gopath/kept": "mine\n"})
	target := filepath.Join(base, "real", "sub")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	dir := base + "/link/../existing"
	if out, err := fixture.buildInto("v0.99.0", dir); err != nil {
		t.Fatalf("-build into %s: %v\n%s", dir, err, out)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("-build cleaned up a directory it did not make: %v", err)
	}
	made := filepath.Join(base, "real", "existing", "checksums.txt")
	if _, err := os.Stat(made); err != nil {
		t.Errorf("-build did not write where mkdir made DIR: %v", err)
	}
}
