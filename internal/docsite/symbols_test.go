package docsite

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// referencePages maps a package directory (relative to the repo root)
// to the reference page that must document it.
//
// This map is the claim "everything you can do with Rastrillo is
// documented" made mechanical, in two halves: this test requires every
// symbol of a mapped package to appear on its page, and
// TestEveryPackageHasAReferencePage requires every package of the
// framework to be mapped. Neither half is enough alone — the first
// would let a package go undocumented by staying out of the map, and
// the second would accept an empty page.
var referencePages = map[string]string{
	"action":        "reference/action",
	"assertion":     "reference/assertion",
	"scope":         "reference/scope",
	"table":         "reference/table",
	"xlsx":          "reference/xlsx",
	"db":            "reference/db",
	"dbtest":        "reference/dbtest",
	"dialect":       "reference/dialect",
	"migrate":       "reference/migrate",
	"nodetest":      "reference/nodetest",
	"view":          "reference/view",
	"form":          "reference/form",
	"money":         "reference/money",
	"flash":         "reference/flash",
	"csrf":          "reference/csrf",
	"sessions":      "reference/sessions",
	"password":      "reference/password",
	"auth":          "reference/auth",
	"clientip":      "reference/clientip",
	"background":    "reference/background",
	"oidc":          "reference/oidc",
	"oauth":         "reference/oauth",
	"basepath":      "reference/basepath",
	"passkey":       "reference/passkey",
	"secondfactor":  "reference/secondfactor",
	"totp":          "reference/totp",
	"perf":          "reference/perf",
	"perf/perftest": "reference/perftest",
	"budget":        "reference/budget",
	"pow":           "reference/pow",
	"ratelimit":     "reference/ratelimit",
	"webauthn":      "reference/webauthn",
	"jobs":          "reference/jobs",
	"live":          "reference/live",
	"tmpl":          "reference/tmpl",
	"ui":            "reference/ui",
	"crypto":        "reference/crypto",
	"keyring":       "reference/keyring",
	"blobs":         "reference/blobs",
	"objrec":        "reference/objrec",
	"provision":     "reference/provision",
	"carlos":        "reference/carlos",
	"eventlog":      "reference/eventlog",
	"mail":          "reference/mail",
	"outbox":        "reference/outbox",
	"gormlite":      "reference/gormlite",
	"granttoken":    "reference/granttoken",
	"vault":         "reference/vault",
	"vectors":       "reference/vectors",
	"harness":       "reference/harness",
	"lastsignin":    "reference/lastsignin",
	"signin":        "reference/signin",
	"op":            "reference/op",
	"pdf":           "reference/pdf",
	"addresses":     "reference/addresses",
	"api":           "reference/api",
	"apitoken":      "reference/apitoken",
	"mcp":           "reference/mcp",
	"route":         "reference/route",
	"paritytest":    "reference/paritytest",
	"currency":      "reference/currency",
	"number":        "reference/number",
	"names":         "reference/names",
	"dates":         "reference/dates",
	"locales":       "reference/locales",
	"handoff":       "reference/handoff",
	"instance":      "reference/instance",
	"roster":        "reference/roster",
	"rootcall":      "reference/rootcall",
	"rte":           "reference/rte",
	".":             "reference/rastrillo",

	// Its own gofmt block: a key this long would realign every line above.
	"provision/provisiontest": "reference/provisiontest",
	"basepath/basepathtest":   "reference/basepathtest",
	"handoff/handofftest":     "reference/handofftest",
}

// TestExportedSymbolsAreDocumented is the completeness gate.
//
// For each package above, every exported top-level declaration must be
// named somewhere on its reference page. A symbol that genuinely does
// not merit prose opts out with a marker carrying a reason:
//
//	<!-- docs:ignore LegacyRPID superseded by Config.RPIDs, kept for hostname moves -->
//
// The marker is deliberately ugly and greppable, and the reason is
// required, so opting out is a decision someone reads in review rather
// than a silent gap.
func TestExportedSymbolsAreDocumented(t *testing.T) {
	site, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	dirs := make([]string, 0, len(referencePages))
	for dir := range referencePages {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		slug := referencePages[dir]
		page, ok := site.BySlug[slug]
		if !ok {
			t.Errorf("package %s: no %s page", dir, slug)
			continue
		}
		symbols, err := exportedSymbols("../../" + dir)
		if err != nil {
			t.Errorf("package %s: %v", dir, err)
			continue
		}
		if len(symbols) == 0 {
			t.Errorf("package %s: found no exported symbols — the scanner is broken, not the docs", dir)
			continue
		}

		var missing []string
		for _, sym := range symbols {
			if reason, ignored := page.Ignores[sym]; ignored {
				if reason == "" {
					t.Errorf("%s.md: docs:ignore for %s gives no reason", slug, sym)
				}
				continue
			}
			if !documents(page.Body, sym) {
				missing = append(missing, sym)
			}
		}
		if len(missing) > 0 {
			t.Errorf("%s.md does not document %d of package %s's %d exported symbols:\n\t%s",
				slug, len(missing), dir, len(symbols), strings.Join(missing, ", "))
		}
	}
}

// TestIgnoreMarkersNameRealSymbols stops a docs:ignore outliving the
// symbol it excused — otherwise a page accumulates apologies for things
// that no longer exist, and the next reader cannot tell which are live.
func TestIgnoreMarkersNameRealSymbols(t *testing.T) {
	site, err := Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for dir, slug := range referencePages {
		page, ok := site.BySlug[slug]
		if !ok || len(page.Ignores) == 0 {
			continue
		}
		symbols, err := exportedSymbols("../../" + dir)
		if err != nil {
			continue
		}
		have := map[string]bool{}
		for _, s := range symbols {
			have[s] = true
		}
		for name := range page.Ignores {
			if !have[name] {
				t.Errorf("%s.md: docs:ignore names %s, which package %s does not export", slug, name, dir)
			}
		}
	}
}

// documents reports whether a page documents a symbol.
//
// A plain symbol must appear as a whole word. A method — "Sessions.Require"
// — is satisfied either by that qualified spelling in prose or by its Go
// declaration with a matching receiver, since a page quoting
//
//	func (s *Sessions) Require(next http.Handler) http.Handler
//
// has plainly documented it. The receiver type has to match: accepting a
// bare ") Require(" would let a method on one type satisfy the same name
// on another, which is exactly the confusion a reference page exists to
// prevent.
func documents(body, symbol string) bool {
	if mentions(body, symbol) {
		return true
	}
	recv, method, isMethod := strings.Cut(symbol, ".")
	if !isMethod {
		return false
	}
	decl := regexp.MustCompile(
		`func\s*\(\s*\w+\s+\*?` + regexp.QuoteMeta(recv) + `\s*\)\s*` +
			regexp.QuoteMeta(method) + `\s*[(\[]`)
	return decl.MatchString(body)
}

// mentions reports whether a page names a symbol as a whole word.
// Substring matching would let "New" be satisfied by "NewHandlers".
func mentions(body, symbol string) bool {
	for i := 0; ; {
		j := strings.Index(body[i:], symbol)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(symbol)
		if !identByte(byteAt(body, start-1)) && !identByte(byteAt(body, end)) {
			return true
		}
		i = start + 1
	}
}

func byteAt(s string, i int) byte {
	if i < 0 || i >= len(s) {
		return ' '
	}
	return s[i]
}

func identByte(b byte) bool {
	return b == '_' ||
		(b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9')
}

// exportedSymbols returns every exported top-level declaration in a
// package directory: funcs (including methods, named Type.Method),
// types, constants and variables.
func exportedSymbols(dir string) ([]string, error) {
	fset := token.NewFileSet()
	// ParseDir is deprecated for ignoring build tags, and here that is
	// the point: harness declares most of its API in browser-tagged
	// files, and its reference page has to cover them. go/packages
	// loads one build configuration and would silently drop them.
	//lint:ignore SA1019 reading every file regardless of build tags is what this check needs
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name == "" || !ast.IsExported(strings.TrimPrefix(name, "*")) || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}

	for name, pkg := range pkgs {
		if strings.HasSuffix(name, "_test") {
			continue
		}
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil {
						add(d.Name.Name)
						continue
					}
					// A method counts only when its receiver is
					// exported: an exported method on an unexported
					// type is unreachable from outside the package.
					recv := receiverName(d.Recv)
					if ast.IsExported(recv) && ast.IsExported(d.Name.Name) {
						add(recv + "." + d.Name.Name)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							add(s.Name.Name)
						case *ast.ValueSpec:
							for _, n := range s.Names {
								add(n.Name)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func receiverName(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	switch t := recv.List[0].Type.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.IndexExpr: // generic receiver, e.g. Set[T]
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.IndexListExpr: // generic receiver with several params
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

// coveredElsewhere lists importable packages that deliberately have no
// reference page of their own, each with the page that covers them.
//
// Both are support packages for a parent whose page is the right place
// to describe them: splitting them out would give a reader two pages to
// hold in their head for one idea. The map exists so that decision is
// recorded and reviewable rather than an omission nobody notices.
var coveredElsewhere = map[string]string{
	"webauthn/authtest":             "reference/webauthn",
	"migrate/dump":                  "reference/migrate",
	"migrate/gormfn":                "reference/migrate",
	"migrate/modeldiff":             "reference/migrate",
	"pow/powtest":                   "reference/pow",
	"currency/normalizeprop":        "reference/currency",
	"currency/replay":               "reference/currency",
	"currency/sqlmoney":             "reference/currency",
	"locales/localestest/crosspack": "reference/locales",
	"locales/localestest/gallery":   "reference/locales",
	// Compiled-code support for tmpl: generated code calls these, and
	// the tmpl page covers what an app sees.
	"tmpl/tmplrt": "reference/tmpl",
	// The compiled path's test corpus, the command that captures it for
	// rastrillo generate, and the hook its tests listen on; nothing
	// outside tmpl's tests uses them.
	"tmpl/internal/corpus":                   "reference/tmpl",
	"tmpl/internal/corpus/cmd/corpuscapture": "reference/tmpl",
	"tmpl/internal/tmplhook":                 "reference/tmpl",
	// rastrillo.org's tours and their replay: the site renders them from
	// cmd/tourgen's output, and the chat tour is their documentation.
	"tour": "getting-started",
	// The ways to open MySQL and Postgres, which the page about those
	// databases starts with.
	"db/mysqldb":      "reference/dialect",
	"db/mysqlpool":    "reference/dialect",
	"db/postgresdb":   "reference/dialect",
	"db/postgrespool": "reference/dialect",
	// Table declarations: the checker and the identity type belong with
	// the page about declaring tables.
	"audit":   "audit",
	"privacy": "audit",
	// The model behind the data partials: an app reaches it through
	// their dicts, and the templates page's Tables and charts covers it.
	"chart": "templates",
}

// localePackCoverage maps every generated CLDR locale pack under
// locales/ (one directory per language, plus locales/modern) to the
// locales reference page, the same way coveredElsewhere maps a support
// package to its parent's page. It is computed rather than listed
// alongside coveredElsewhere because there are over a hundred packs and
// listing them would just be `ls locales` pasted into Go; reading the
// directory keeps this in step with cmd/gen's output automatically.
// locales/localestest is test-only support code for the locales
// package's own tests, not an importable pack, so it is excluded.
func localePackCoverage(repo string) (map[string]string, error) {
	entries, err := os.ReadDir(filepath.Join(repo, "locales"))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "localestest" {
			continue
		}
		out["locales/"+e.Name()] = "reference/locales"
	}
	return out, nil
}

// TestEveryPackageHasAReferencePage is the other half of the
// completeness claim.
//
// TestExportedSymbolsAreDocumented proves every symbol of a MAPPED
// package appears on its page. On its own that is satisfiable by
// leaving a package out of the map, so this test walks the repository
// for importable packages and requires each to be either mapped or
// explicitly covered elsewhere. Together the two mean: no package goes
// undocumented, and no page is empty.
func TestEveryPackageHasAReferencePage(t *testing.T) {
	const repo = "../.."
	// bench is the agent benchmark's own module: a tool for measuring
	// the framework, imported by no app, like hack. conformance is the
	// probe, also a module of its own, and a test.
	skip := map[string]bool{
		"internal": true, "cmd": true, "examples": true, "hack": true,
		"docs": true, "bench": true, "conformance": true,
	}

	packs, err := localePackCoverage(repo)
	if err != nil {
		t.Fatalf("locale pack coverage: %v", err)
	}

	err = filepath.WalkDir(repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(repo, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			base := d.Name()
			if strings.HasPrefix(base, ".") && rel != "." {
				return filepath.SkipDir
			}
			// The go command never treats testdata, or a directory
			// starting with _, as a package: fixtures live there, and
			// nothing can import them to need a page.
			if base == "testdata" || strings.HasPrefix(base, "_") {
				return filepath.SkipDir
			}
			if skip[strings.SplitN(rel, "/", 2)[0]] && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		dir := path.Dir(rel)
		if _, mapped := referencePages[dir]; mapped {
			return nil
		}
		if page, covered := coveredElsewhere[dir]; covered {
			if page == "" {
				t.Errorf("package %s is listed as covered elsewhere but names no page", dir)
			}
			return nil
		}
		if page, covered := packs[dir]; covered {
			if page == "" {
				t.Errorf("package %s is listed as covered elsewhere but names no page", dir)
			}
			return nil
		}
		t.Errorf("package %s has no reference page: add it to referencePages, or to coveredElsewhere with the page that covers it", dir)
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}
