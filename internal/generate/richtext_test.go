package generate

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/generate/opsgen"
	"amadan.net/rastrillo/rastrillo/internal/generate/shape"
)

// richTextResource has one rich-text field in each place a field can
// be: Summary a list column, Body a Markdown form field, and Notes an
// HTML field in the Advanced group, so the edit-advanced action and
// both formats are generated.
func richTextResource() rastrillo.Resource {
	return rastrillo.Resource{
		Name:  "articles",
		Route: "/articles",
		Store: rastrillo.Exclusive,
		List: rastrillo.List{
			Columns: []rastrillo.Column{
				{Field: "Title", Kind: rastrillo.Text},
				{Field: "Summary", Kind: rastrillo.RichText},
			},
			Search: true,
		},
		Form: rastrillo.Form{
			Basics: []rastrillo.Field{
				{Name: "Title", Kind: rastrillo.Text, Required: true},
				{Name: "Summary", Kind: rastrillo.RichText},
				{Name: "Body", Kind: rastrillo.RichText, Format: "markdown", Required: true},
			},
			Advanced: []rastrillo.Field{
				{Name: "Notes", Kind: rastrillo.RichText},
			},
		},
	}
}

// emitRichText runs the operation and action emitters for r and
// returns every emitted Go file's text by its path under gen/.
func emitRichText(t *testing.T, resource rastrillo.Resource) map[string]string {
	t.Helper()
	root := newActionsAppRoot(t)
	genDir := filepath.Join(root, "gen")
	if _, _, err := opsgen.Emit(root, genDir, resource); err != nil {
		t.Fatalf("opsgen.Emit: %v", err)
	}
	if _, _, err := EmitActions(root, genDir, resource); err != nil {
		t.Fatalf("EmitActions: %v", err)
	}
	out := map[string]string{}
	err := filepath.WalkDir(genDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(genDir, path)
		out[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantIn(t *testing.T, files map[string]string, path string, parts ...string) {
	t.Helper()
	src, ok := files[path]
	if !ok {
		t.Fatalf("%s was not emitted", path)
	}
	// Whitespace runs collapse, so the parts need not match gofmt's
	// column alignment.
	flat := strings.Join(strings.Fields(src), " ")
	for _, part := range parts {
		if !strings.Contains(flat, strings.Join(strings.Fields(part), " ")) {
			t.Errorf("%s lacks %q:\n%s", path, part, src)
		}
	}
}

// editorMethodGo is formView's Editor method for richTextResource: each
// case is the operations package's var, and an unknown name is an error.
const editorMethodGo = `func (formView) Editor(name string) (rte.Field, error) {
	switch name {
	case "Summary":
		return ops_articles.ArticleSummaryEditor, nil
	case "Body":
		return ops_articles.ArticleBodyEditor, nil
	case "Notes":
		return ops_articles.ArticleNotesEditor, nil
	}
	return rte.Field{}, fmt.Errorf("articles: %q is not a richtext field", name)
}`

// editorRefusal is the one rte.Field literal an action may hold: the zero
// value formView's Editor returns beside its error for an unknown name.
const editorRefusal = "return rte.Field{}, fmt.Errorf("

// strayEditors counts the rte.Field literals in a generated file beyond the
// ones it is allowed: in ops/<name>/types.go, one declaration of each of
// vars (the editors shape.Editors names, each once); in an action, one
// refusal in its Editor method. Anything else, including a second
// declaration of an expected var or an editor under another name, would be
// a second place a field's configuration is written down.
func strayEditors(path, src string, vars []string) int {
	if strings.HasPrefix(path, "ops/") && strings.HasSuffix(path, "/types.go") {
		for _, variable := range vars {
			line := regexp.MustCompile(`(?m)^var ` + regexp.QuoteMeta(variable) + ` = rte\.Field\{[^\n]*\}$`)
			if loc := line.FindStringIndex(src); loc != nil {
				src = src[:loc[0]] + src[loc[1]:]
			}
		}
	}
	if strings.HasPrefix(path, "actions/") {
		src = strings.Replace(src, editorRefusal, "", 1)
	}
	return strings.Count(src, "rte.Field{")
}

// richTextVars is richTextResource's editors, by var name.
func richTextVars() []string {
	var out []string
	for _, editor := range shape.Editors(richTextResource()) {
		out = append(out, editor.Var)
	}
	return out
}

// The guard above must catch a duplicate wherever it hides, including in a
// file that also holds the permitted refusal.
func TestRichTextStrayEditorGuard(t *testing.T) {
	files := emitRichText(t, richTextResource())
	for path, extra := range map[string]string{
		"actions/articles/new_get/new.GET.go":       "\nvar again = rte.Field{Format: rte.Markdown}\n",
		"actions/articles/index_post/index.POST.go": "\nfunc other() (rte.Field, error) { return rte.Field{}, fmt.Errorf(\"x\") }\n",
		"ops/articles/types.go":                     "\nvar AnotherBodyEditor = rte.Field{Format: rte.Markdown}\n",
		"ops/articles/create.go":                    "\nvar x = rte.Field{}\n",
	} {
		src, ok := files[path]
		if !ok {
			t.Fatalf("%s was not emitted", path)
		}
		if strayEditors(path, src, richTextVars()) != 0 {
			t.Fatalf("%s is stray before the duplicate is added", path)
		}
		if strayEditors(path, src+extra, richTextVars()) != 1 {
			t.Errorf("%s: a duplicated rte.Field went unnoticed", path)
		}
	}
	// An expected editor declared twice is one too many.
	types := files["ops/articles/types.go"]
	again := types + "\nvar ArticleBodyEditor = rte.Field{}\n"
	if strayEditors("ops/articles/types.go", again, richTextVars()) != 1 {
		t.Error("a second declaration of an expected editor went unnoticed")
	}
}

// One rte.Field per rich-text column, declared once in the operations
// package: Create and Update normalise through it, the form actions
// parse with it, and the form template hands it to rte-field. There is
// no second place the field's format is written down.
func TestRichTextColumnGeneratesEditor(t *testing.T) {
	resource := richTextResource()
	files := emitRichText(t, resource)

	wantIn(t, files, "ops/articles/types.go",
		`"amadan.net/rastrillo/rastrillo/rte"`,
		`var ArticleSummaryEditor = rte.Field{}`,
		`var ArticleBodyEditor = rte.Field{Format: rte.Markdown}`,
		`var ArticleNotesEditor = rte.Field{}`,
		// Required asks what Normalize would store: "<p></p>" is not a
		// body, and neither is a lone direction mark.
		`if ArticleBodyEditor.Normalize(in.Body.Value) == "" {`,
	)
	for path, src := range files {
		if stray := strayEditors(path, src, richTextVars()); stray != 0 {
			t.Errorf("%s spells %d rte.Field values of its own:\n%s", path, stray, src)
		}
	}
	wantIn(t, files, "ops/articles/create.go",
		`Body: ArticleBodyEditor.Normalize(in.Body.Value),`,
		`Notes: ArticleNotesEditor.Normalize(in.Notes.Value),`)
	wantIn(t, files, "ops/articles/update.go",
		`arg.Body = ArticleBodyEditor.Normalize(in.Body.Value)`)

	wantIn(t, files, "actions/articles/index_post/index.POST.go",
		`form.Field{Name: "Body", Kind: form.Textarea, Normalize: ops_articles.ArticleBodyEditor.NormalizeFor(r, "Body")},`,
		editorMethodGo)
	wantIn(t, files, "actions/articles/id/edit_advanced_post/edit-advanced.POST.go",
		`form.Field{Name: "Notes", Kind: form.Textarea, Normalize: ops_articles.ArticleNotesEditor.NormalizeFor(r, "Notes")},`)
	for _, path := range []string{
		"actions/articles/new_get/new.GET.go",
		"actions/articles/id/edit_get/edit.GET.go",
		"actions/articles/id/edit_basics_post/edit-basics.POST.go",
	} {
		wantIn(t, files, path, editorMethodGo)
	}
	// The editor is handed what the field would store, never the
	// stored bytes, so an old row's style attribute never reaches the
	// page as markup the CSP then refuses.
	wantIn(t, files, "actions/articles/id/edit_get/edit.GET.go",
		`"Body": ops_articles.ArticleBodyEditor.Normalize(n.Body),`)
	// A page that shows the value as text shows its words, not tags.
	wantIn(t, files, "actions/articles/id/index_get/index.GET.go",
		`"Body": ops_articles.ArticleBodyEditor.Text(n.Body),`)
	wantIn(t, files, "actions/articles/index_get/index.GET.go",
		`Sub: ops_articles.ArticleSummaryEditor.Text(n.Summary),`)

	form := string(formHTML(resource))
	for _, want := range []string{
		`{{template "rte-field" dict "L" $L "Name" "Body" "Label" (T $L "resource.articles.field.body") "Value" .Fields.Body "Editor" (.Editor "Body") "Error" (Tf $L (index .Errors "Body") (index .ErrorArgs "Body")) "Required" true}}`,
		`{{template "rte-field" dict "L" $L "Name" "Notes" `,
	} {
		if !strings.Contains(form, want) {
			t.Errorf("form.html lacks %q:\n%s", want, form)
		}
	}
	if strings.Contains(form, `"field-textarea"`) {
		t.Errorf("form.html draws a rich-text field as a plain textarea:\n%s", form)
	}
}

// A rich-text column stores markup, so a LIKE over it would match tag
// and attribute names: a search for "strong" would find every post with
// bold in it. It is left out of the search clause.
func TestRichTextIsNotSearched(t *testing.T) {
	queries := string(queriesSQL(richTextResource()))
	if strings.Contains(queries, "summary LIKE") {
		t.Errorf("queries.sql searches the rich-text column:\n%s", queries)
	}
	if !strings.Contains(queries, "title LIKE") {
		t.Errorf("queries.sql no longer searches the text column:\n%s", queries)
	}
	if got := sqlColumnType(rastrillo.RichText); got != "TEXT NOT NULL DEFAULT ''" {
		t.Errorf("sqlColumnType(RichText) = %q", got)
	}
}

// richTextTOML is richTextResource as a manifest, for the generated app.
const richTextTOML = `name  = "articles"
route = "/articles"
store = "exclusive"

[list]
columns = [{ field = "Title" }, { field = "Summary", kind = "richtext" }]
search  = true

[form]
basics   = [{ name = "Title", required = true }, { name = "Summary", kind = "richtext" }, { name = "Body", kind = "richtext", format = "markdown", required = true }]
advanced = [{ name = "Notes", kind = "richtext" }]
`

// richTextJournalsTOML is a mergeable store with a rich-text field, so
// the event store's update path is generated and built too. Its only
// required field is the rich-text one, so the build also proves the
// operations import nothing that check no longer needs.
const richTextJournalsTOML = `name  = "journals"
route = "/journals"
store = "mergeable"

[list]
columns = [{ field = "Title" }]

[form]
basics = [{ name = "Title" }, { name = "Entry", kind = "richtext", required = true }]
`

const richTextFlows = `
func stored(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	var v string
	if err := db.QueryRow(q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func TestFlows(t *testing.T) {
	h, db := start(t, append(append([]string(nil), articlesstore.Migrations...), journalsstore.Migrations...), nil)

	t.Run("new form", func(t *testing.T) {
		want(t, do(t, h, "GET", "/articles/new", nil), 200,
			` + "`" + `name="Body"` + "`" + `, ` + "`" + `data-rst-rte-format="markdown"` + "`" + `,
			` + "`" + `name="Summary"` + "`" + `, ` + "`" + `data-rst-rte-format="html"` + "`" + `)
	})

	t.Run("hostile create", func(t *testing.T) {
		form := url.Values{
			"Title":   {"T"},
			"Summary": {` + "`" + `<p onclick="x()">Hi <b>there</b></p><script>alert(1)</script>` + "`" + `},
			"Body":    {"# Head\n\n**bold**"},
			// What the mounted editor posts beside an HTML field: its
			// value is read as HTML (and still normalised).
			"Summary.rte": {"1"},
		}
		want(t, do(t, h, "POST", "/articles", form), 303)
		if got := stored(t, db, "SELECT summary FROM articles"); got != "<p>Hi <strong>there</strong></p>" {
			t.Errorf("summary stored %q", got)
		}
		// A Markdown "#" is the field's heading, which it writes as "##".
		if got := stored(t, db, "SELECT body FROM articles"); got != "## Head\n\n**bold**" {
			t.Errorf("body stored %q", got)
		}
	})

	t.Run("scriptless create", func(t *testing.T) {
		// Typed into the bare textarea: no mark, so plain text, every
		// character kept.
		want(t, do(t, h, "POST", "/articles", url.Values{"Title": {"S"}, "Summary": {"x<y\r\nuse <b> for bold"}, "Body": {"b"}}), 303)
		if got := stored(t, db, "SELECT summary FROM articles WHERE title = 'S'"); got != "<p>x&lt;y</p>\n<p>use &lt;b&gt; for bold</p>" {
			t.Errorf("summary stored %q", got)
		}
	})

	t.Run("markup with no words is not a required body", func(t *testing.T) {
		want(t, do(t, h, "POST", "/journals", url.Values{"Title": {"T"}, "Entry": {"<p></p><p> </p>"}, "Entry.rte": {"1"}}), 400, "Entry is required")
	})

	t.Run("operation required is what normalize stores", func(t *testing.T) {
		// The operation's own check, reached without a form (as the API
		// door reaches it): a value Normalize stores as "" is not a body,
		// though Text gives it a direction mark or a soft hyphen.
		check := func(v string) map[string]string {
			return ops_journals.ValidateCreate(ops_journals.CreateInput{Title: op.Some("J"), Entry: op.Some(v)})
		}
		for _, v := range []string{"<p></p>", "<p>\u200e</p>", "<p>&shy;</p>", "<p>\u00a0\u200b</p>"} {
			if errs := check(v); errs["Entry"] != "Entry is required" {
				t.Errorf("Entry %q, which Normalize stores as %q, passed Required: %v", v, ops_journals.JournalEntryEditor.Normalize(v), errs)
			}
		}
		if errs := check("<p>\u200ea</p>"); len(errs) != 0 {
			t.Errorf("a word after a direction mark failed: %v", errs)
		}
	})

	t.Run("edit shows what would be stored", func(t *testing.T) {
		exec(t, db, ` + "`" + `UPDATE articles SET summary = '<p style="color:red">old</p>'` + "`" + `)
		// The editor's copy is the normalised value; the textarea, for a
		// person without the editor, holds its words.
		body := want(t, do(t, h, "GET", "/articles/1/edit", nil), 200, ` + "`" + `data-rst-rte-value="&lt;p&gt;old&lt;/p&gt;">old</textarea>` + "`" + `)
		if strings.Contains(body, "style") {
			t.Errorf("the edit form carries the stored style attribute:\n%s", body)
		}
	})

	t.Run("show reads as words", func(t *testing.T) {
		body := want(t, do(t, h, "GET", "/articles/1", nil), 200, "Head")
		if strings.Contains(body, "**bold**") || strings.Contains(body, "&lt;p&gt;") {
			t.Errorf("the show page shows stored markup:\n%s", body)
		}
	})

	t.Run("edit advanced", func(t *testing.T) {
		want(t, do(t, h, "POST", "/articles/1/edit-advanced", url.Values{"Notes": {"<p>n<iframe></iframe></p>"}, "Notes.rte": {"1"}}), 303)
		if got := stored(t, db, "SELECT notes FROM articles WHERE id = 1"); got != "<p>n</p>" {
			t.Errorf("notes stored %q", got)
		}
	})

	t.Run("mergeable", func(t *testing.T) {
		want(t, do(t, h, "POST", "/journals", url.Values{"Title": {"J"}, "Entry": {"<p onclick=x>a</p>"}, "Entry.rte": {"1"}}), 303)
		want(t, do(t, h, "POST", "/journals/1/edit-basics", url.Values{"Title": {"J"}, "Entry": {"<h2 style=x>b</h2>"}, "Entry.rte": {"1"}}), 303)
		// A mergeable store keeps each change as an event, so the
		// events are what must hold only normalised values.
		events := stored(t, db, "SELECT group_concat(payload, ' ') FROM eventlog")
		if !strings.Contains(events, "h2") || strings.Contains(events, "style") || strings.Contains(events, "onclick") {
			t.Errorf("the events hold %s", events)
		}
	})
}
`

// A generated app with rich-text fields builds, renders its forms
// through ui.Pages' own function map (rteEditor included), and stores
// only normalised values whichever way they arrive.
func TestRichTextGeneratedAppFlows(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a generated app")
	}
	app := scratchApp(t, map[string]string{"manifest/articles.toml": richTextTOML, "manifest/journals.toml": richTextJournalsTOML})
	mustGenerate(t, app)
	writeSteps(t, app, true, "\n\t\"amadan.net/rastrillo/rastrillo/op\"\n\tops_journals \"scratch/gen/ops/journals\"\n\tarticlesstore \"scratch/gen/store/articles\"\n\tjournalsstore \"scratch/gen/store/journals\"\n", richTextFlows)
	out, err := runSteps(app, "TestFlows", "DB="+filepath.Join(app, "articles.db"))
	if err != nil {
		t.Fatalf("the rich-text flows failed: %v\n%s", err, out)
	}
	for _, flow := range []string{"new_form", "hostile_create", "scriptless_create", "markup_with_no_words_is_not_a_required_body", "operation_required_is_what_normalize_stores", "edit_shows_what_would_be_stored", "show_reads_as_words", "edit_advanced", "mergeable"} {
		if !strings.Contains(out, "--- PASS: TestFlows/"+flow+" ") {
			t.Errorf("flow %s did not run:\n%s", flow, out)
		}
	}
}
