// Package conformance says which conformance profile each part of
// Rastrillo belongs to. coverage.txt is the list, and the test here keeps
// it whole.
package conformance

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const list = "conformance/coverage.txt"

// profiles are what a port can claim. goOnly marks a part that no port has
// to match, so its line has to say why.
var profiles = []string{
	"core", "sign-in", "ui", "live", "agents", "sealed", "platform",
}

const goOnly = "go-only"

// outside are the directories that no app links, so no port copies them.
var outside = []string{"examples", "bench", "hack", "tour"}

func TestEveryPackageHasAProfile(t *testing.T) {
	coverage, err := os.ReadFile("coverage.txt")
	if err != nil {
		t.Fatalf("%s has to list every package: %v", list, err)
	}
	tree := os.DirFS("..")
	packages := packagesIn(t, tree, ".")
	packages = append(packages, packagesIn(t, tree, "money")...)
	for _, problem := range uncovered(string(coverage), packages, tree) {
		t.Error(problem)
	}
}

func TestPackagesAreFoundUnderAnyBuildTag(t *testing.T) {
	tree := fstest.MapFS{
		"go.mod":                 {},
		"serve.go":               {},
		"csrf/csrf.go":           {},
		"ui/sweep/sweep.go":      {Data: []byte("//go:build browser\n")},
		"live/live_plan9.go":     {},
		"history/back_test.go":   {},
		"docs/readme.md":         {},
		"scratch/.old.go":        {},
		"scratch/_old.go":        {},
		".build/tmp/gen.go":      {},
		"_old/old.go":            {},
		"csrf/testdata/page.go":  {},
		"vendor/other/other.go":  {},
		"money/go.mod":           {},
		"money/money.go":         {},
		"money/coins/coins.go":   {},
		"conformance/a/go.mod":   {},
		"conformance/a/a.go":     {},
		"conformance/a/b/b.go":   {},
		"examples/notes/main.go": {},
	}
	want := []string{".", "csrf", "history", "live", "ui/sweep"}
	if got := packagesIn(t, tree, "."); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
	want = []string{"money", "money/coins"}
	if got := packagesIn(t, tree, "money"); !slices.Equal(got, want) {
		t.Errorf("in money found %q, want %q", got, want)
	}
}

func TestAGapInTheCoverageIsFound(t *testing.T) {
	tree := fstest.MapFS{
		"serve.go": {}, "serve_test.go": {}, "README.md": {},
		"csrf/csrf.go":            {},
		"sessions/sessions.go":    {},
		"sessions/signed_unix.go": {},
		"sessions/.scratch.go":    {},
		"sessions/_scratch.go":    {},
	}
	packages := []string{".", "csrf", "sessions"}
	whole := []string{
		"core serve.go", "core csrf",
		"core sessions/sessions.go", "platform sessions/signed_unix.go",
	}
	for _, test := range []struct{ name, line, replacement, want string }{
		{"nothing wrong", "", "", ""},
		{"a package with no line", "core csrf", "",
			"csrf has no line in conformance/coverage.txt: add " +
				`"<profile> csrf" or "go-only csrf <reason>"`},
		{"a file with no line", "platform sessions/signed_unix.go", "",
			"sessions/signed_unix.go has no line in " +
				`conformance/coverage.txt: add "<profile> ` +
				`sessions/signed_unix.go" or "go-only ` +
				`sessions/signed_unix.go <reason>"`},
		{"an unknown profile", "core csrf", "cores csrf",
			`conformance/coverage.txt:2: "cores" is not a profile`},
		{"no path", "core csrf", "core",
			"conformance/coverage.txt:2: there is no path"},
		{"go-only with no reason", "core csrf", "go-only csrf",
			"conformance/coverage.txt:2: csrf is go-only with no reason"},
		{"a package that is gone", "core csrf", "core csrf\nui chart",
			"conformance/coverage.txt lists chart, which is not a package"},
		{"a file that is gone", "core serve.go", "core serve.go\nui gone.go",
			"conformance/coverage.txt lists gone.go, which is not"},
		{"a test file", "core serve.go", "core serve.go\nui serve_test.go",
			"conformance/coverage.txt lists serve_test.go, which is not"},
		{"two lines for one path", "core csrf", "core csrf\nui csrf",
			"conformance/coverage.txt:3: csrf has two lines"},
		{"listed whole and by file", "core serve.go", "core serve.go\ncore .",
			". is listed whole and by file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			coverage := strings.Join(whole, "\n") + "\n"
			if test.line != "" {
				coverage = strings.Replace(
					coverage, test.line+"\n", test.replacement+"\n", 1)
			}
			found := strings.Join(uncovered(coverage, packages, tree), "\n")
			if test.want == "" && found != "" {
				t.Errorf("found %q in a list with nothing wrong", found)
			}
			if !strings.Contains(found, test.want) {
				t.Errorf("found %q, want %q", found, test.want)
			}
		})
	}
}

// packagesIn finds the packages of the module at top, as "go list ./..."
// would if every build tag and system were on: go list itself leaves out a
// package whose files are all for another one.
func packagesIn(t *testing.T, tree fs.FS, top string) []string {
	t.Helper()
	var packages []string
	err := fs.WalkDir(tree, top, func(
		name string, entry fs.DirEntry, err error,
	) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		if name != top && notInModule(tree, name) {
			return fs.SkipDir
		}
		if len(goFiles(tree, name)) > 0 {
			packages = append(packages, name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("look for packages in %s: %v", top, err)
	}
	return packages
}

func notInModule(tree fs.FS, name string) bool {
	base := path.Base(name)
	if ignored(base) || base == "testdata" || base == "vendor" ||
		slices.Contains(outside, name) {
		return true
	}
	_, err := fs.Stat(tree, path.Join(name, "go.mod"))
	return err == nil
}

// ignored is Go's own rule for the names of files and directories.
func ignored(base string) bool {
	return strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")
}

// uncovered says what is wrong with the list, one problem each.
func uncovered(coverage string, packages []string, tree fs.FS) []string {
	listed, problems := readCoverage(coverage)
	files := map[string][]string{}
	for _, name := range packages {
		files[name] = sources(tree, name)
	}
	split := map[string]bool{}
	for _, name := range listed {
		directory := path.Dir(name)
		switch {
		case !strings.HasSuffix(name, ".go"):
			if !slices.Contains(packages, name) {
				problems = append(problems, fmt.Sprintf(
					"%s lists %s, which is not a package: "+
						"take the line out", list, name))
			}
		case slices.Contains(files[directory], name):
			split[directory] = true
		default:
			problems = append(problems, fmt.Sprintf(
				"%s lists %s, which is not one of the package's files, "+
					"tests apart: take the line out", list, name))
		}
	}
	for _, name := range packages {
		problems = append(problems,
			missing(name, files[name], listed, split[name])...)
	}
	return problems
}

// missing judges one package, listed whole or by file.
func missing(name string, files, listed []string, split bool) []string {
	whole := slices.Contains(listed, name)
	switch {
	case whole && split:
		return []string{fmt.Sprintf("%s: %s is listed whole and by file: "+
			"keep the one line, or a line for each file", list, name)}
	case whole:
		return nil
	case !split:
		return []string{noLine(name)}
	}
	var problems []string
	for _, file := range files {
		if !slices.Contains(listed, file) {
			problems = append(problems, noLine(file))
		}
	}
	return problems
}

func noLine(name string) string {
	return fmt.Sprintf("%[1]s has no line in %[2]s: add "+
		`"<profile> %[1]s" or "go-only %[1]s <reason>", as the top of `+
		"that file explains", name, list)
}

// readCoverage reads "<profile> <path> [reason]" lines.
func readCoverage(coverage string) (listed, problems []string) {
	for index, line := range strings.Split(coverage, "\n") {
		words := strings.Fields(line)
		if len(words) == 0 || strings.HasPrefix(words[0], "#") {
			continue
		}
		fault := faultIn(words)
		if len(words) > 1 {
			if slices.Contains(listed, words[1]) {
				fault = words[1] + " has two lines: keep one"
			}
			listed = append(listed, words[1])
		}
		if fault != "" {
			problems = append(problems,
				fmt.Sprintf("%s:%d: %s", list, index+1, fault))
		}
	}
	return listed, problems
}

func faultIn(words []string) string {
	profile := words[0]
	switch {
	case len(words) == 1:
		return `there is no path: write "<profile> <path>" or ` +
			`"go-only <path> <reason>"`
	case profile == goOnly && len(words) == 2:
		return words[1] + " is go-only with no reason: say why no other " +
			"language has to match it"
	case profile != goOnly && !slices.Contains(profiles, profile):
		return fmt.Sprintf("%q is not a profile: use go-only or one of %s",
			profile, strings.Join(profiles, ", "))
	}
	return ""
}

// sources are the files of a package that need a line.
func sources(tree fs.FS, name string) []string {
	return slices.DeleteFunc(goFiles(tree, name), func(file string) bool {
		return strings.HasSuffix(file, "_test.go")
	})
}

// goFiles are the files that Go would build under some tag or system.
func goFiles(tree fs.FS, name string) []string {
	files, err := fs.Glob(tree, path.Join(name, "*.go"))
	if err != nil {
		return nil // only a malformed pattern fails, and a path is not one
	}
	return slices.DeleteFunc(files, func(file string) bool {
		return ignored(path.Base(file))
	})
}
