package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"
)

// fixtureHeader/fixtureBody split the plan's fixture manifest so tests
// can splice content in at the top level (before any [table]).
const fixtureHeader = `name  = "notes"
route = "/admin/notes"
store = "exclusive"
currency = "USD"
`

const fixtureBody = `
[list]
columns = [{ field = "Title", kind = "text" }, { field = "Price", kind = "money" }]
search  = true
filter  = ["Title"]

[form]
basics   = [{ name = "Title" }, { name = "Body", kind = "textarea" }]
advanced = [{ name = "Price", kind = "money" }]
`

const fixtureTOML = fixtureHeader + fixtureBody

func fixtureResource() rastrillo.Resource {
	return rastrillo.Resource{
		Name:     "notes",
		Route:    "/admin/notes",
		Store:    rastrillo.Exclusive,
		Currency: "USD",
		List: rastrillo.List{
			Columns: []rastrillo.Column{
				{Field: "Title", Kind: rastrillo.Text},
				{Field: "Price", Kind: rastrillo.Money},
			},
			Search: true,
			Filter: []string{"Title"},
		},
		Form: rastrillo.Form{
			Basics: []rastrillo.Field{
				{Name: "Title"},
				{Name: "Body", Kind: rastrillo.Textarea},
			},
			Advanced: []rastrillo.Field{
				{Name: "Price", Kind: rastrillo.Money},
			},
		},
	}
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecodeTOMLFixture(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "notes.toml", fixtureTOML)

	got, err := decodeTOML(path)
	if err != nil {
		t.Fatalf("decodeTOML: %v", err)
	}
	want := fixtureResource()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decodeTOML = %#v, want %#v", got, want)
	}
}

func TestDecodeTOMLUnknownKeyErrors(t *testing.T) {
	dir := t.TempDir()
	src := fixtureHeader + "colour = \"red\"\n" + fixtureBody
	path := writeFile(t, dir, "notes.toml", src)

	_, err := decodeTOML(path)
	if err == nil {
		t.Fatal("decodeTOML accepted an unknown top-level key")
	}
	if !strings.Contains(err.Error(), "colour") {
		t.Errorf("error %q missing %q", err, "colour")
	}
}

func TestLoadRejectsDuplicateNames(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.toml", `name  = "notes"
route = "/admin/notes"

[list]
columns = [{ field = "Title" }]
`)
	writeFile(t, dir, "b.toml", `name  = "notes"
route = "/admin/other-notes"

[list]
columns = [{ field = "Title" }]
`)

	_, err := Load("", dir)
	if err == nil {
		t.Fatal("Load accepted duplicate names")
	}
	if !strings.Contains(err.Error(), "a.toml") || !strings.Contains(err.Error(), "b.toml") {
		t.Errorf("error %q missing both filenames", err)
	}
}

func TestLoadRejectsDuplicateRoutes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.toml", `name  = "notes"
route = "/admin/shared"

[list]
columns = [{ field = "Title" }]
`)
	writeFile(t, dir, "b.toml", `name  = "posts"
route = "/admin/shared"

[list]
columns = [{ field = "Title" }]
`)

	_, err := Load("", dir)
	if err == nil {
		t.Fatal("Load accepted duplicate routes")
	}
	if !strings.Contains(err.Error(), "route") {
		t.Errorf("error %q missing %q", err, "route")
	}
}

// report2s and report_2s are two valid names on two routes, and both
// become Report2s once title-cased, so the parity package declared
// RunReport2s twice and the app no longer built (final review,
// finding 3). Load is where every other duplicate is refused.
func TestLoadRejectsNamesThatCollideWhenTitleCased(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.toml", `name  = "report2s"
route = "/admin/report2s"

[list]
columns = [{ field = "Title" }]
`)
	writeFile(t, dir, "b.toml", `name  = "report_2s"
route = "/admin/report-2s"

[list]
columns = [{ field = "Title" }]
`)

	_, err := Load("", dir)
	if err == nil {
		t.Fatal("Load accepted report2s and report_2s, which both become Report2s in generated code")
	}
	for _, want := range []string{"a.toml", "b.toml", "Report2s", "rename"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestLoadValidates(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "notes.toml", `name  = "notes"
route = "/admin/notes"
store = "weird"

[list]
columns = [{ field = "Title" }]
`)

	_, err := Load("", dir)
	if err == nil {
		t.Fatal("Load accepted an unknown store")
	}
	if !strings.Contains(err.Error(), "store") {
		t.Errorf("error %q missing %q", err, "store")
	}
}

// TestLoadAcceptsMergeable: store = "mergeable" loads now (the
// 2026-08-22 mergeable-manifests spec removed the Validate refusal).
func TestLoadAcceptsMergeable(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "notes.toml", `name  = "notes"
route = "/admin/notes"
store = "mergeable"

[list]
columns = [{ field = "Title" }]
`)

	rs, err := Load("", dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(rs) != 1 || rs[0].Store != rastrillo.Mergeable {
		t.Fatalf("Load = %+v, want one mergeable resource", rs)
	}
}

// TestLoadMoneyCurrency decodes the money keys end to end. The one
// that matters most is [legacy] without scale: decoded into a plain
// int it would read as 0, and every stored 1250 cents would be
// upgraded to 125000.
func TestLoadMoneyCurrency(t *testing.T) {
	for name, c := range map[string]struct {
		extra string // TOML appended after the fixture
		top   string // TOML spliced in at the top level
		err   string
		sep   string // between the file name and the message
	}{
		// No colon: op.generate.no_currency is one sentence, "manifest/
		// <file>.toml has a money field...", not "...toml: has a money
		// field...", which would read as a label introducing a clause.
		"no currency":     {top: "", err: `has a money field but no currency; add currency = "EUR"`, sep: " "},
		"scale omitted":   {top: `currency = "USD"` + "\n", extra: "\n[legacy]\ncurrency = \"USD\"\n", err: "[legacy] needs scale", sep: ": "},
		"currency missed": {top: `currency = "USD"` + "\n", extra: "\n[legacy]\nscale = 2\n", err: "[legacy] needs currency", sep: ": "},
		"bad legacy code": {top: `currency = "USD"` + "\n", extra: "\n[legacy]\ncurrency = \"DEM\"\nscale = 2\n", err: `[legacy] currency "DEM"`, sep: ": "},
	} {
		dir := t.TempDir()
		path := writeFile(t, dir, "notes.toml", `name  = "notes"
route = "/admin/notes"
`+c.top+fixtureBody+c.extra)
		_, err := Load("", dir)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: Load error %v, want %q", name, err, c.err)
			continue
		}
		// Load names the file once; Validate must not name it again.
		if !strings.HasPrefix(err.Error(), path+c.sep) || strings.Count(err.Error(), ".toml") != 1 {
			t.Errorf("%s: %q should name %s exactly once, separated by %q", name, err, path, c.sep)
		}
	}

	dir := t.TempDir()
	writeFile(t, dir, "notes.toml", fixtureHeader+fixtureBody+"\n[legacy]\ncurrency = \"jpy\"\nscale = 0\n")
	writeFile(t, dir, "posts.toml", `name = "posts"
route = "/admin/posts"
currency = " eur "
`+fixtureBody+"\n[legacy]\ncurrency = \"USD\"\nscale = 2\n")
	rs, err := Load("", dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if rs[0].Legacy == nil || rs[0].Legacy.Scale == nil || *rs[0].Legacy.Scale != 0 || rs[0].Legacy.Currency != "JPY" {
		t.Fatalf("notes [legacy] = %+v, want JPY at an explicit scale 0", rs[0].Legacy)
	}
	if rs[1].Currency != "EUR" {
		t.Errorf("posts currency = %q, want the canonical EUR", rs[1].Currency)
	}

	// gen/manifest.json must keep an explicit 0 distinct from omission,
	// or a renderer reading the artifact would refuse a valid manifest.
	art := Artifact(rs)
	if !strings.Contains(string(art), `"scale": 0`) || !strings.Contains(string(art), `"scale": 2`) {
		t.Fatalf("artifact lost a scale:\n%s", art)
	}
	var back []rastrillo.Resource
	if err := json.Unmarshal(art, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, rs) {
		t.Errorf("artifact round trip = %#v, want %#v", back, rs)
	}
}

// TestLoadNoCurrencyMatchesOperatorMessage pins the exact line
// rastrillo generate prints for a resource with a money field but no
// currency against Appendix C.2's op.generate.no_currency: one
// sentence, "manifest/<file>.toml has a money field...", with no colon
// between the file name and the message.
func TestLoadNoCurrencyMatchesOperatorMessage(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("manifest", 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, "manifest", "notes.toml", `name  = "notes"
route = "/admin/notes"
`+fixtureBody)

	_, err := Load("", "manifest")
	want := `manifest/notes.toml has a money field but no currency; add currency = "EUR" (or another ISO 4217 code), the default for new records`
	if err == nil || err.Error() != want {
		t.Errorf("Load error = %v, want %v", err, want)
	}
}

func TestIneligibleDefaults(t *testing.T) {
	got := IneligibleDefaults([]rastrillo.Resource{
		{Name: "fees", Currency: "SLL"},
		{Name: "notes", Currency: "USD"},
		{Name: "posts"},
	})
	want := []string{"warning: manifest/fees.toml: SLL is still accepted for storage but is no longer issued; choose a current currency for new records"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("IneligibleDefaults = %q, want %q", got, want)
	}
}

func TestLoadNoManifestDirIsEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")

	got, err := Load("", dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != nil {
		t.Errorf("Load = %#v, want nil", got)
	}
}

// TestLoadAPIExpose decodes [api] end to end on a scoped resource, so
// absent and true agree and false is visibly an override.
func TestLoadAPIExpose(t *testing.T) {
	for name, c := range map[string]struct {
		extra string
		want  bool
		err   string
	}{
		"absent":      {"", true, ""},
		"true":        {"\n[api]\nexpose = true\n", true, ""},
		"false":       {"\n[api]\nexpose = false\n", false, ""},
		"unknown key": {"\n[api]\nnope = 1\n", false, "api.nope"},
		"not a bool":  {"\n[api]\nexpose = \"yes\"\n", false, "expose"},
	} {
		dir := t.TempDir()
		writeFile(t, dir, "notes.toml", fixtureHeader+"scope = \"user\"\n"+fixtureBody+c.extra)
		rs, err := Load("", dir)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: Load error %v, want one naming %q", name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		if got := rs[0].Exposed(); got != c.want {
			t.Errorf("%s: Exposed() = %v, want %v", name, got, c.want)
		}
	}
}

// An artifact for a resource without [api] must not change: every app
// that regenerates would otherwise see gen/manifest.json move.
func TestArtifactCarriesAPIOnlyWhenSet(t *testing.T) {
	r := fixtureResource()
	if art := string(Artifact([]rastrillo.Resource{r})); strings.Contains(art, `"api"`) {
		t.Fatalf("artifact without [api] mentions it:\n%s", art)
	}
	yes := true
	r.API.Expose = &yes
	if art := string(Artifact([]rastrillo.Resource{r})); !strings.Contains(art, `"expose": true`) {
		t.Fatalf("artifact with [api] expose = true omits it:\n%s", art)
	}
}

// richTextTOML is a resource whose Body is a rich-text field, with
// basics swapped in by each case.
func richTextTOML(basics string) string {
	return `name  = "articles"
route = "/articles"

[form]
basics = [{ name = "Title" }, ` + basics + `]
`
}

// A richtext field's format is "markdown" or left out (HTML); it rides
// on the field into the generator, which builds the one rte.Field from it.
func TestLoadRichTextFormat(t *testing.T) {
	for basics, want := range map[string]string{
		`{ name = "Body", kind = "richtext" }`:                      "",
		`{ name = "Body", kind = "richtext", format = "markdown" }`: "markdown",
	} {
		dir := t.TempDir()
		writeFile(t, dir, "articles.toml", richTextTOML(basics))
		rs, err := Load("", dir)
		if err != nil {
			t.Fatalf("%s: Load: %v", basics, err)
		}
		field := rs[0].Form.Basics[1]
		if field.Kind != rastrillo.RichText || field.Format != want {
			t.Errorf("%s: loaded %+v, want kind richtext, format %q", basics,
				field, want)
		}
	}
}

// format means nothing on any other kind, so a format there is a
// mistake (a kind left as textarea, most likely) and the error names
// the field rather than letting the format quietly do nothing.
func TestLoadRichTextFormatOnlyOnRichText(t *testing.T) {
	for _, basics := range []string{
		`{ name = "Body", kind = "textarea", format = "markdown" }`,
		`{ name = "Body", format = "markdown" }`,
	} {
		dir := t.TempDir()
		writeFile(t, dir, "articles.toml", richTextTOML(basics))
		_, err := Load("", dir)
		if err == nil || !strings.Contains(err.Error(), `"Body"`) ||
			!strings.Contains(err.Error(), "format") {
			t.Errorf("%s: Load error %v, want one naming format and \"Body\"",
				basics, err)
		}
	}
	// A list column is checked the same way.
	dir := t.TempDir()
	writeFile(t, dir, "articles.toml", `name  = "articles"
route = "/articles"

[list]
columns = [{ field = "Summary", format = "markdown" }]
`)
	if _, err := Load("", dir); err == nil || !strings.Contains(err.Error(),
		`"Summary"`) {
		t.Errorf("a format on a text column: Load error %v, want one "+
			"naming \"Summary\"", err)
	}
}

func TestLoadRichTextUnknownFormat(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "articles.toml",
		richTextTOML(`{ name = "Body", kind = "richtext", format = `+
			`"asciidoc" }`))
	_, err := Load("", dir)
	if err == nil || !strings.Contains(err.Error(), "asciidoc") {
		t.Errorf("Load error %v, want one naming the unknown format", err)
	}
}

// A field declared as a list column and as a form field is one column.
// If only one declaration says richtext (or the two name different
// formats), the store and the form would disagree about what it holds,
// and the generated form would refer to an editor the operations never
// declared.
func TestLoadRichTextDeclaredTheSameWayTwice(t *testing.T) {
	for _, testCase := range []struct{ column, field string }{
		{`{ field = "Body" }`, `{ name = "Body", kind = "richtext" }`},
		{`{ field = "Body", kind = "richtext" }`,
			`{ name = "Body", kind = "textarea" }`},
		{`{ field = "Body", kind = "richtext" }`,
			`{ name = "Body", kind = "richtext", format = "markdown" }`},
	} {
		dir := t.TempDir()
		writeFile(t, dir, "articles.toml", `name  = "articles"
route = "/articles"

[list]
columns = [`+testCase.column+`]

[form]
basics = [`+testCase.field+`]
`)
		if _, err := Load("", dir); err == nil || !strings.Contains(err.Error(),
			`"Body"`) {
			t.Errorf("%s / %s: Load error %v, want one naming \"Body\"",
				testCase.column, testCase.field, err)
		}
	}
	dir := t.TempDir()
	writeFile(t, dir, "articles.toml", `name  = "articles"
route = "/articles"

[list]
columns = [{ field = "Body", kind = "richtext", format = "markdown" }]

[form]
basics = [{ name = "Body", kind = "richtext", format = "markdown" }]
`)
	if _, err := Load("", dir); err != nil {
		t.Errorf("the same richtext declaration twice: %v", err)
	}
}

// The artifact gains format only where one is set, so every manifest
// without one regenerates gen/manifest.json byte for byte.
func TestArtifactCarriesRichTextFormatOnlyWhenSet(t *testing.T) {
	resource := fixtureResource()
	art := string(Artifact([]rastrillo.Resource{resource}))
	if strings.Contains(art, `"format"`) {
		t.Fatalf("artifact without a format mentions it:\n%s", art)
	}
	resource.Form.Basics[1] = rastrillo.Field{Name: "Body",
		Kind: rastrillo.RichText, Format: "markdown"}
	art = string(Artifact([]rastrillo.Resource{resource}))
	if !strings.Contains(art, `"format": "markdown"`) {
		t.Fatalf("artifact with a markdown field omits its format:\n%s", art)
	}
}
