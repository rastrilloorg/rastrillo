package skillreference_test

import (
	"go/ast"
	"go/doc"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// root is the checkout, from this directory.
const root = "../.."

const referencePath = "skill/reference.md"

// onThePage are the page's packages and types, so that none leaves it
// unseen: the other tests start from the headings that are still there.
var onThePage = strings.Fields(`
	action.Visit action.Form action.Path action.Routes
	form.Field form.Parsed form form.MoneyInput
	op.Invalid op.Conflict op.Forbidden op.NotFound
	db db.DB scope
	sessions sessions.Config sessions.Session sessions.Sessions csrf
	rastrillo rastrillo.Assets rastrillo.Options background.Group
	migrate.Data dbtest dbtest.Template
	pow.Guard pow.Admission pow.Want pow/powtest
	perf/perftest.ScreenConfig harness harness.Rig`)

// leftOffThePage are the exported methods of the types on the reference
// page that an ordinary app has no call for. A new method is added to the
// page or here, so somebody decides.
var leftOffThePage = map[string][]string{
	"form.Parsed": {"Cents", "NumberInput"},
	"db.DB":       {"Exclusive", "Reader"},
	"sessions.Sessions": {"Adopt", "CookieEpoch", "CookieName",
		"FromContext", "Hash", "List", "Mint", "MintFor", "Refresh",
		"RefreshIfExpired", "RequireFresh", "Revoke", "RevokeAll", "Signed",
		"TrySignOut", "WithSession"},
	"rastrillo.Assets": {"Has", "ReadFile", "Stylesheet",
		"StylesheetWith"},
	"background.Group": {"Done", "Running", "Shutdown", "Stop"},
	"dbtest.Template":  {"CopyTo", "Open", "Remove"},
	"pow.Guard":        {"Bound", "FollowOn", "Issue", "Sweep", "Verify"},
	"pow.Admission":    {"Recovered"},
	"harness.Rig":      {"AllowText", "Context"},
}

// heading is one unindented line of the page's signatures and the lines
// under it.
type heading struct {
	name  string
	lines []string
}

func referencePage(t *testing.T) string {
	t.Helper()
	page, err := os.ReadFile(filepath.Join(root, referencePath))
	if err != nil {
		t.Fatal(err)
	}
	return string(page)
}

// fenced is the page's first code block in this language, without the
// indent it has inside a list.
func fenced(t *testing.T, language string) string {
	t.Helper()
	_, rest, found := strings.Cut(referencePage(t), "```"+language+"\n")
	block, _, closed := strings.Cut(rest, "```")
	if !found || !closed {
		t.Fatalf("%s has no %s block", referencePath, language)
	}
	return block
}

func headings(t *testing.T) []heading {
	t.Helper()
	var all []heading
	for line := range strings.Lines(fenced(t, "text")) {
		code, _, _ := strings.Cut(line, "//")
		if strings.TrimSpace(code) == "" {
			continue
		}
		if !strings.HasPrefix(code, "  ") {
			all = append(all, heading{name: strings.TrimSpace(code)})
			continue
		}
		last := &all[len(all)-1]
		last.lines = append(last.lines, squeezed(code))
	}
	return all
}

// squeezed puts one space between Go's tokens, so a signature reads the
// same on one line and over several.
func squeezed(code string) string {
	var reader scanner.Scanner
	reader.Init(token.NewFileSet().AddFile("", -1, len(code)),
		[]byte(code), nil, 0)
	var words []string
	for {
		_, kind, text := reader.Scan()
		if kind == token.EOF {
			return strings.ReplaceAll(strings.Join(words, " "), ", )", " )")
		}
		if text == "" {
			text = kind.String()
		}
		if text != "\n" {
			words = append(words, text)
		}
	}
}

// source is what a package or one of its types exports, each squeezed.
type source struct {
	members []string
	methods []string
}

// packageOf reads a package without building it, so the browser rig is
// read too.
func packageOf(t *testing.T, directory string) *doc.Package {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(root, directory, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fileSet := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	exported, err := doc.NewFromFiles(fileSet, files,
		"amadan.net/rastrillo/rastrillo/"+directory)
	if err != nil {
		t.Fatal(err)
	}
	return exported
}

// sourceOf looks a heading up: "form" is a package, "form.Field" a type.
func sourceOf(t *testing.T, name string) source {
	t.Helper()
	directory, typeName, _ := strings.Cut(name, ".")
	if directory == "rastrillo" {
		directory = "."
	}
	exported := packageOf(t, directory)
	if typeName == "" {
		return source{members: functions(t, exported.Funcs, exported.Types)}
	}
	for _, found := range exported.Types {
		if found.Name != typeName {
			continue
		}
		var from source
		for _, method := range found.Methods {
			if method.Name == "Error" {
				continue // every refusal has it, and no app calls it
			}
			from.methods = append(from.methods, method.Name)
			from.members = append(from.members, signature(t, method.Decl))
		}
		for _, spec := range found.Decl.Specs {
			from.members = append(from.members,
				membersOf(t, spec.(*ast.TypeSpec))...)
		}
		return from
	}
	t.Fatalf("%s names %s, which is not in the source", referencePath, name)
	return source{}
}

// functions are the package's own and the ones go/doc files under the
// type they return.
func functions(
	t *testing.T, own []*doc.Func, types []*doc.Type,
) []string {
	t.Helper()
	for _, found := range types {
		own = append(own, found.Funcs...)
	}
	signatures := make([]string, 0, len(own))
	for _, function := range own {
		signatures = append(signatures, signature(t, function.Decl))
	}
	return signatures
}

func signature(t *testing.T, function *ast.FuncDecl) string {
	t.Helper()
	return function.Name.Name +
		strings.TrimPrefix(printed(t, function.Type), "func")
}

// membersOf are a struct's fields or an interface's methods.
func membersOf(t *testing.T, spec *ast.TypeSpec) []string {
	t.Helper()
	var fields *ast.FieldList
	switch kind := spec.Type.(type) {
	case *ast.StructType:
		fields = kind.Fields
	case *ast.InterfaceType:
		fields = kind.Methods
	default:
		return nil
	}
	var members []string
	for _, field := range fields.List {
		written := strings.TrimPrefix(printed(t, field.Type), "func")
		if _, isStruct := spec.Type.(*ast.StructType); isStruct {
			written = " " + printed(t, field.Type)
		}
		names := make([]string, 0, len(field.Names))
		for _, name := range field.Names {
			names = append(names, name.Name)
			members = append(members, name.Name+written)
		}
		members = append(members, strings.Join(names, " , ")+written)
	}
	return members
}

func printed(t *testing.T, node ast.Node) string {
	t.Helper()
	var text strings.Builder
	if err := printer.Fprint(&text, token.NewFileSet(), node); err != nil {
		t.Fatal(err)
	}
	return squeezed(text.String())
}

func TestEverySignatureOnTheReferencePageIsInTheSource(t *testing.T) {
	t.Parallel()
	var names []string
	for _, section := range headings(t) {
		names = append(names, section.name)
		from := sourceOf(t, section.name)
		for _, line := range section.lines {
			if !slices.Contains(from.members, line) {
				t.Errorf("%s: not in the source: %s", section.name, line)
			}
		}
	}
	if !slices.Equal(names, onThePage) {
		t.Errorf("%s has the sections %q, want %q",
			referencePath, names, onThePage)
	}
}

func TestEveryMethodIsOnTheReferencePageOrLeftOff(t *testing.T) {
	t.Parallel()
	for _, section := range headings(t) {
		leftOff := leftOffThePage[section.name]
		methods := sourceOf(t, section.name).methods
		for _, method := range methods {
			listed := slices.ContainsFunc(section.lines,
				func(line string) bool {
					return strings.HasPrefix(line, method+" (")
				})
			if listed == slices.Contains(leftOff, method) {
				t.Errorf("%s.%s: put it on %s or in leftOffThePage, "+
					"not both", section.name, method, referencePath)
			}
		}
		for _, method := range leftOff {
			if !slices.Contains(methods, method) {
				t.Errorf("%s.%s is left off but not in the source",
					section.name, method)
			}
		}
	}
}
