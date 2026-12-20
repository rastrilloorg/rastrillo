package rte

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// entryFile is the one file exempt from the relative-import rule below,
// because it is the build INPUT for the vendored bundle (Task 2.2) rather
// than something this package serves: esbuild resolves its bare npm
// specifiers, and only its OUTPUT (copied by vendor-prosemirror.sh into
// static/prosemirror/) ever ships. It lives under build/, not vendor/, because
// Go's module zip drops anything nested under a directory named vendor and the
// bundle would never reach an app. It gets the INVERSE rule instead — see the
// walk below.
const entryFile = "build/prosemirror-entry.js"

// vendoredBundle is the one file exempt from every check below apart from
// the vocabulary one: it is upstream's generated code, fenced on its own
// terms by TestVendoredProseMirrorMatchesItsManifest. The exemption is this
// SINGLE file, not a directory prefix — an extra .js or .css hand-added
// anywhere under static/prosemirror/ is still scanned and still fails, which is
// what stops a stray file from riding in unexamined beside the real bundle.
const vendoredBundle = "static/prosemirror/prosemirror.js"

// manifestPackageNames reads static/prosemirror/manifest.txt (vendorDir
// is declared in vendor_test.go, same package) and returns the set of
// package names it pins — the closed list entryFile's own specifiers must
// resolve to, since nothing else says what esbuild is allowed to bundle in.
// The "esbuild" line pins the bundler itself, not a bundled package, so it is
// excluded.
func manifestPackageNames(t *testing.T) map[string]bool {
	t.Helper()
	body, err := os.ReadFile(vendorDir + "manifest.txt")
	if err != nil {
		t.Fatalf("reading manifest.txt: %v", err)
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") ||
			fields[0] == "esbuild" {
			continue
		}
		names[fields[0]] = true
	}
	return names
}

// testTooling is every non-standard import a _test.go file here may carry:
// Rastrillo's Node runner and browser harness, and chromedp, which drives the
// editor's own test page. None is the app being built on rte. Lifting the
// package elsewhere means swapping in that home's own runner.
var testTooling = []string{
	"amadan.net/rastrillo/rastrillo/nodetest",
	"amadan.net/rastrillo/rastrillo/harness",
	"github.com/chromedp/chromedp",
	"github.com/chromedp/chromedp/kb",
	"github.com/chromedp/cdproto/input",
	// The file dialog: intercepting it and choosing a file for it.
	"github.com/chromedp/cdproto/cdp",
	"github.com/chromedp/cdproto/dom",
	"github.com/chromedp/cdproto/page",
	// Awaiting a promise the page resolves: a key waits for its
	// selectionchange to reach the editor (browser_test.go).
	"github.com/chromedp/cdproto/runtime",
}

// nonTestAllowed is every import outside the standard library that non-test Go
// here may carry. The HTML codecs parse stored markup with it; adding a second
// entry is a decision to make in review, not a line to slip in, because every
// app that imports rte inherits it.
var nonTestAllowed = []string{
	"golang.org/x/net/html",
}

// TestRTEImportsNothingFromTheApp keeps this package liftable. Its Go may
// import only the standard library and nonTestAllowed; its JavaScript may
// import only its own
// files by relative path; and none of its code or CSS may name titogo's
// vocabulary, because a word from the app is a dependency on the app that no
// import statement shows.
func TestRTEImportsNothingFromTheApp(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	goFiles, _ := filepath.Glob("*.go")
	for _, filename := range goFiles {
		file, err := parser.ParseFile(fset, filename, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			// A test may run its JavaScript through the Node harness runner
			// or drive a browser, which is test tooling rather than the app.
			// Each package is named, and only for _test.go files, so nothing
			// else rides in beside them.
			if strings.HasSuffix(filename, "_test.go") &&
				slices.Contains(testTooling, path) {
				continue
			}
			if slices.Contains(nonTestAllowed, path) {
				continue
			}
			first := strings.SplitN(path, "/", 2)[0]
			if strings.Contains(first, ".") {
				t.Errorf("%s imports %s: rte may import only the standard "+
					"library and %v", filename, path, nonTestAllowed)
			}
		}
	}

	vocab := regexp.MustCompile(`(?i)\bfigh\b|\btito\b|titogo|mark\.(bold|` +
		`italic|link|bullet|number|heading)|block\.(ticket|button|picture|` +
		`order)|internal/instance`)
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry,
		err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		ext := filepath.Ext(path)
		if ext != ".js" && ext != ".mjs" && ext != ".css" && ext != ".go" &&
			ext != ".sh" {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		slash := filepath.ToSlash(path)
		// The vendored bundle is upstream's code, fenced on its own terms by
		// TestVendoredProseMirrorMatchesItsManifest — but ONLY that one file:
		// an extra .js/.css hand-added anywhere else under static/prosemirror/
		// still reaches the vocab and import checks below.
		if slash == vendoredBundle {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if match := vocab.Find(body); match != nil {
			t.Errorf("%s names the app (%q): rte must not know who uses it",
				path, match)
		}
		if ext != ".js" && ext != ".mjs" {
			return nil
		}
		// build/prosemirror-entry.js is the build INPUT for the vendored
		// bundle (Task 2.2), not something this package serves, so the
		// relative-import rule below does not apply to it — but the INVERSE
		// does, and "not starting with . or /" is not narrow enough: a data:
		// URI (esbuild inlines it) and a relative-looking package-internal
		// path (prosemirror-model/../../foo) both pass that check while
		// still reaching outside the named package. Every specifier here
		// must resolve to a package actually pinned in manifest.txt, with no
		// ".." segment and no ":" anywhere in it (which alone rules out
		// every URI scheme, data: included).
		if slash == entryFile {
			pkgs := manifestPackageNames(t)
			// importSpecifiers reads this file as raw bytes, never as
			// evaluated JS — so a JS string escape inside the quotes
			// (\x2e\x2e, \u{2e}, a line continuation) that DECODES to ".."
			// at runtime looks nothing like ".." in the source text the
			// ".." segment check below scans, and sails straight through
			// it. Reimplementing JS string-literal decoding to catch every
			// such escape is not worth doing when the set of characters a
			// real npm specifier ever needs is this small: every specifier
			// must match this charset in full BEFORE any other check runs,
			// or it is rejected outright — decoded or not, escaped or not.
			specCharset := regexp.MustCompile(`^(@[a-z0-9._-]+/)?[a-z0-9.` +
				`_-]+(/[a-z0-9._-]+)*$`)
			for _, spec := range importSpecifiers(body) {
				if !specCharset.MatchString(spec) {
					t.Errorf("%s imports %q: a build-input specifier must "+
						"match %s", path, spec, specCharset)
					continue
				}
				if strings.Contains(spec, ":") {
					t.Errorf("%s imports %q: the build input may only name "+
						"bare npm packages, never a URI scheme", path, spec)
					continue
				}
				if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec,
					"/") {
					t.Errorf("%s imports %q: the build input may only name "+
						"bare npm packages, so nothing here can smuggle "+
						"the app into the bundle", path, spec)
					continue
				}
				segs := strings.Split(spec, "/")
				dotdot := false
				for _, seg := range segs {
					if seg == ".." {
						dotdot = true
						break
					}
				}
				if dotdot {
					t.Errorf("%s imports %q: a \"..\" segment could reach "+
						"outside the named package", path, spec)
					continue
				}
				pkg := segs[0]
				if strings.HasPrefix(pkg, "@") && len(segs) >= 2 {
					pkg = segs[0] + "/" + segs[1]
				}
				if !pkgs[pkg] {
					t.Errorf("%s imports %q: %q is not a package pinned "+
						"in static/prosemirror/manifest.txt", path, spec, pkg)
				}
			}
			return nil
		}
		for _, spec := range importSpecifiers(body) {
			if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec,
				"../") {
				t.Errorf("%s imports %q: rte modules import only their "+
					"own files, by relative path", path, spec)
				continue
			}
			target := filepath.Clean(filepath.Join(filepath.Dir(path), spec))
			if strings.HasPrefix(target, "..") {
				t.Errorf("%s imports %q, which is outside rte", path, spec)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestNoVendorDirectory keeps the bundle shippable. Go's module zip
// (golang.org/x/mod/zip, isVendoredPackage) drops every file nested under a
// directory named vendor, so a bundle kept in one would build here and be
// missing from the module an app downloads: the editor would 404 its own
// ProseMirror in production only.
func TestNoVendorDirectory(t *testing.T) {
	t.Parallel()
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry,
		err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "vendor" {
			t.Errorf("%s: a directory named vendor is dropped from the "+
				"module zip (x/mod/zip isVendoredPackage), so its files "+
				"would not reach apps; name it something else", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
