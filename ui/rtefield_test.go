package ui

import (
	"html/template"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/rte"
)

var dataCmd = regexp.MustCompile(`data-cmd="([a-zA-Z]+)"`)

// cmds is the toolbar's buttons in the order the page draws them.
func cmds(html string) []string {
	var out []string
	for _, match := range dataCmd.FindAllStringSubmatch(html, -1) {
		out = append(out, match[1])
	}
	return out
}

func TestRTEFieldFullToolbar(t *testing.T) {
	got := render(t, "rte-field", map[string]any{
		"Name": "body", "Label": "Body", "Editor": rte.Field{},
		"Value": `<p>5 < 6 & "ok"</p></textarea><script>`,
	})
	want := []string{"bold", "italic", "link", "heading", "subheading",
		"insertUnorderedList", "insertOrderedList"}
	if buttons := cmds(got); strings.Join(buttons, ",") != strings.Join(want,
		",") {
		t.Errorf("toolbar buttons = %v, want %v\n%s", buttons, want, got)
	}
	for _, want := range []string{
		`<textarea rst-textarea id="body" name="body" data-rst-rte ` +
			`data-rst-rte-format="html" data-rst-rte-off="" ` +
			`data-rst-rte-atoms=""`,
		`<div role="toolbar" data-rst-rte-toolbar="body" ` +
			`aria-label="Formatting" hidden inert>`,
		`<div data-rst-rte-popover="body" data-rte-owned hidden></div>`,
		`data-cmd="bold" aria-label="Bold" title="Bold" aria-pressed="false"`,
		`data-cmd="italic" aria-label="Italic" title="Italic" ` +
			`aria-pressed="false"`,
		`data-cmd="insertOrderedList" aria-label="Numbered list"`,
		`<label rst-field-label for="body">Body`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	// A value is text inside a textarea: it must not end the element.
	if strings.Contains(got, `</textarea><script>`) || strings.Contains(got,
		"<script") {
		t.Errorf("value escaped out of the textarea:\n%s", got)
	}
	if !strings.Contains(got, `&lt;p&gt;5 &lt; 6 &amp; `+
		`&#34;ok&#34;&lt;/p&gt;&lt;/textarea&gt;&lt;script&gt;</textarea>`) {
		t.Errorf("value not escaped inside the textarea:\n%s", got)
	}
	// Only bold and italic are toggles.
	if count := strings.Count(got, `aria-pressed`); count != 2 {
		t.Errorf("%d aria-pressed attributes, want 2 (bold, italic):\n%s",
			count, got)
	}
	// The toolbar comes before the textarea, which the script relies on.
	if strings.Index(got, `role="toolbar"`) > strings.Index(got, `<textarea`) {
		t.Errorf("toolbar must precede the textarea:\n%s", got)
	}
	// Every button is a real, named button with its icon.
	if count := strings.Count(got,
		`<button type="button" data-cmd=`); count != 7 {
		t.Errorf("%d buttons, want 7:\n%s", count, got)
	}
	if count := strings.Count(got, `<svg`); count != 7 {
		t.Errorf("%d icons, want 7:\n%s", count, got)
	}
}

// The checkbox is a successful control without script. A hidden copy of
// the source could overwrite a later edit or give Markdown an HTML mark.
func TestRTEFieldHTMLValue(t *testing.T) {
	data := map[string]any{
		"Name": "body", "Label": "Body", "Editor": rte.Field{},
		"Value": "<h2>Intro</h2>\n<p>use &lt;b&gt; for <strong>bold</strong>" +
			"</p>",
	}
	got := render(t, "rte-field", data)
	const mark = `type="checkbox" name="body.rte" value="1"`
	if !strings.Contains(got, `&lt;h2&gt;Intro&lt;/h2&gt;
&lt;p&gt;use &amp;lt;b&amp;gt; for `+
		`&lt;strong&gt;bold&lt;/strong&gt;&lt;/p&gt;</textarea>`) ||
		!strings.Contains(got, mark+" checked") ||
		strings.Contains(got, "data-rst-rte-value") {
		t.Errorf("expected marked HTML in the textarea:\n%s", got)
	}
	data["HTMLSource"] = false
	if got := render(t, "rte-field", data); !strings.Contains(got, mark+">") {
		t.Errorf("a plain draft was marked as HTML:\n%s", got)
	}
	delete(data, "Value")
	delete(data, "HTMLSource")
	if got := render(t, "rte-field", data); !strings.Contains(got, mark+">") {
		t.Errorf("a new draft was marked as HTML:\n%s", got)
	}
	data["HTMLSource"] = true
	if got := render(t, "rte-field", data); !strings.Contains(got,
		mark+" checked") {
		t.Errorf("the explicit HTML choice was lost:\n%s", got)
	}
	data["Editor"] = rte.Field{Format: rte.Markdown}
	if got := render(t, "rte-field", data); strings.Contains(got, "body.rte") {
		t.Errorf("a Markdown field carries an HTML switch:\n%s", got)
	}
}

func TestRTEFieldRespectsOff(t *testing.T) {
	got := render(t, "rte-field", map[string]any{
		"Name": "body", "Label": "Body",
		"Editor": rte.Field{Off: rte.Heading | rte.Numbers},
	})
	want := []string{"bold", "italic", "link", "subheading",
		"insertUnorderedList"}
	if buttons := cmds(got); strings.Join(buttons, ",") != strings.Join(want,
		",") {
		t.Errorf("toolbar buttons = %v, want %v", buttons, want)
	}
	if !strings.Contains(got, `data-rst-rte-off="heading numbers"`) {
		t.Errorf("off not listed:\n%s", got)
	}

	// A title field offers no line buttons at all.
	single := render(t, "rte-field", map[string]any{
		"Name": "title", "Label": "Title", "Editor": rte.Field{Single: true},
	})
	if buttons := cmds(single); strings.Join(buttons,
		",") != "bold,italic,link" {
		t.Errorf("single toolbar = %v, want bold,italic,link", buttons)
	}
	if !strings.Contains(single, `data-rst-rte-off="heading subheading `+
		`bullets numbers"`) {
		t.Errorf("single off not listed:\n%s", single)
	}
	// The script mounts a one-line editor only where the page says so: a
	// field refusing every line kind still has lines.
	if !strings.Contains(single,
		`data-rst-rte-format="html" data-rst-rte-single data-rst-rte-off=`) {
		t.Errorf("single not marked:\n%s", single)
	}
	if strings.Contains(got, "data-rst-rte-single") {
		t.Errorf("a field with lines is marked single:\n%s", got)
	}
}

func TestRTEFieldMarkdown(t *testing.T) {
	got := render(t, "rte-field", map[string]any{
		"Name": "body", "Label": "Body",
		"Editor": rte.Field{Format: rte.Markdown}, "Value": "**hi**",
	})
	if !strings.Contains(got, `data-rst-rte-format="markdown"`) {
		t.Errorf("format not markdown:\n%s", got)
	}
	if !strings.Contains(got, `**hi**</textarea>`) {
		t.Errorf("markdown value lost:\n%s", got)
	}
}

func TestRTEFieldErrorAndHint(t *testing.T) {
	got := render(t, "rte-field", map[string]any{
		"Name": "body", "Label": "Body", "Editor": rte.Field{}, "Rows": 12,
		"Required": true,
		"Hint":     "Shown on the post.", "Error": "Too long.",
	})
	for _, want := range []string{
		`required aria-invalid="true" aria-describedby="body-hint body-error"`,
		`rows="12"`,
		`<small rst-field-hint id="body-hint">Shown on the post.</small>`,
		`<small rst-field-error id="body-error">Too long.</small>`,
		`<span rst-field-required aria-hidden="true">*</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}

	errOnly := render(t, "rte-field", map[string]any{"Name": "a", "Label": "A",
		"Editor": rte.Field{}, "Error": "e"})
	if !strings.Contains(errOnly, `aria-describedby="a-error"`) {
		t.Errorf("error-only describedby wrong:\n%s", errOnly)
	}
	bare := render(t, "rte-field", map[string]any{"Name": "a", "Label": "A",
		"Editor": rte.Field{}})
	for _, bad := range []string{"aria-describedby", "aria-invalid", "rows=",
		" required"} {
		if strings.Contains(bare, bad) {
			t.Errorf("bare field carries %q:\n%s", bad, bare)
		}
	}
}

func TestRTEFieldWordsTranslate(t *testing.T) {
	es := map[string]string{
		"rastrillo.ui.rte_toolbar":    "Formato",
		"rastrillo.ui.rte_bold":       "Negrita",
		"rastrillo.ui.rte_italic":     "Cursiva",
		"rastrillo.ui.rte_link":       "Enlace",
		"rastrillo.ui.rte_heading":    "Encabezado",
		"rastrillo.ui.rte_subheading": "Subencabezado",
		"rastrillo.ui.rte_bullets":    "Lista con viñetas",
		"rastrillo.ui.rte_numbers":    "Lista numerada",
		"rastrillo.ui.rte_link_label": "Dirección del enlace",
		"rastrillo.ui.rte_link_hint": "Pega o escribe una dirección " +
			"web o de correo",
		"rastrillo.ui.rte_link_add":     "Añadir enlace",
		"rastrillo.ui.rte_link_cancel":  "Cancelar",
		"rastrillo.ui.rte_link_remove":  "Quitar enlace",
		"rastrillo.ui.rte_link_invalid": "Empieza la dirección con <b>x",
	}
	localizer := NewLocalizer("es", "es", func(key string,
		_ ...any) string {
		return es[key]
	})
	got := render(t, "rte-field", map[string]any{"L": localizer, "Name": "body",
		"Label": "Cuerpo", "Editor": rte.Field{}})
	for _, want := range []string{
		`aria-label="Formato"`, `aria-label="Negrita" title="Negrita"`,
		`aria-label="Cursiva"`,
		`aria-label="Enlace"`, `aria-label="Encabezado"`,
		`aria-label="Subencabezado"`,
		`aria-label="Lista con viñetas"`, `aria-label="Lista numerada"`,
		`data-rst-rte-link-label="Dirección del enlace"`,
		`data-rst-rte-link-hint="Pega o escribe una dirección web o de correo"`,
		`data-rst-rte-link-add="Añadir enlace"`,
		`data-rst-rte-link-cancel="Cancelar"`,
		`data-rst-rte-link-remove="Quitar enlace"`,
		// An attribute value is escaped, so a word with markup in it
		// stays a word.
		`data-rst-rte-link-invalid="Empieza la dirección con &lt;b&gt;x"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	for _, english := range []string{"Bold", "Italic", "Formatting",
		"Add link"} {
		if strings.Contains(got, english) {
			t.Errorf("English %q survived the Spanish localizer:\n%s", english,
				got)
		}
	}
}

// The English words come from the framework catalog, so a page with no
// localizer still says them, and the invalid-address sentence (which names
// the three schemes a link may start with) reaches the page as an
// attribute value, not as a URL the page could fetch.
func TestRTEFieldSaysTheCatalogWords(t *testing.T) {
	got := render(t, "rte-field", map[string]any{"Name": "body",
		"Label": "Body", "Editor": rte.Field{}})
	for _, want := range []string{
		`data-rst-rte-link-label="Link address"`,
		`data-rst-rte-link-hint="Paste or type a web or email address"`,
		`data-rst-rte-link-add="Add link"`,
		`data-rst-rte-link-cancel="Cancel"`,
		`data-rst-rte-link-remove="Remove link"`,
		`data-rst-rte-link-invalid="Start the address with https://, ` +
			`http:// or mailto:"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

// Editor is required. A missing key, a nil and a wrong type each stop the
// render with a message that names the partial and the key; without the
// guard the template calls methods on nothing and draws an empty toolbar
// over a textarea whose format nobody chose.
func TestRTEFieldRefusesAMissingEditor(t *testing.T) {
	for name, editor := range map[string]any{
		"missing":      missing{},
		"nil":          nil,
		"a string":     "html",
		"a nil *Field": (*rte.Field)(nil),
	} {
		data := map[string]any{"Name": "body", "Label": "Body"}
		if _, absent := editor.(missing); !absent {
			data["Editor"] = editor
		}
		var buf strings.Builder
		err := parseAll(t).ExecuteTemplate(&buf, "rte-field", data)
		if err == nil {
			t.Errorf("%s Editor: rendered without error:\n%s", name,
				buf.String())
			continue
		}
		if !strings.Contains(err.Error(), "rte-field wants Editor") {
			t.Errorf("%s Editor: error does not say what is wrong: %v", name,
				err)
		}
	}

	// A pointer to a Field is as good as the Field.
	got := render(t, "rte-field", map[string]any{"Name": "body",
		"Label": "Body", "Editor": &rte.Field{Format: rte.Markdown}})
	if !strings.Contains(got, `data-rst-rte-format="markdown"`) {
		t.Errorf("*rte.Field not read:\n%s", got)
	}
}

// TestRTEFieldNamesItsAtoms: the page tells the script which atoms the field
// declares, so the editor builds exactly the ones the server keeps; and a
// declaration the stored form cannot carry is an Execute error, not a field
// that quietly stores its atoms as words.
func TestRTEFieldNamesItsAtoms(t *testing.T) {
	ed := rte.Field{Atoms: []rte.Atom{{Name: "mention", Attrs: []string{"id"}},
		{Name: "card", Block: true}}}
	got := render(t, "rte-field", map[string]any{"Name": "body",
		"Label": "Body", "Editor": ed})
	if !strings.Contains(got, `data-rst-rte-atoms="mention card"`) {
		t.Errorf("atoms not named:\n%s", got)
	}
	for _, bad := range []rte.Atom{{Name: "Mention"}, {Name: "x",
		Attrs: []string{"text"}}} {
		var buf strings.Builder
		err := parseAll(t).ExecuteTemplate(&buf, "rte-field",
			map[string]any{"Name": "body", "Label": "Body",
				"Editor": rte.Field{Atoms: []rte.Atom{bad}}})
		if err == nil {
			t.Errorf("atom %+v: rendered without error:\n%s", bad, buf.String())
		}
	}
}

// missing stands for a key the caller never set.
type missing struct{}

// TestRTEStylesUseRealTokens: rte's rastrillo.css maps the editor onto
// Rastrillo's tokens, and a misspelt token is a silent fallback (a var() of
// nothing), so every --rst-* it reads must be one tokens.css or every theme
// defines. Every --rte-* it sets must be one the editor's stylesheets read.
func TestRTEStylesUseRealTokens(t *testing.T) {
	css, err := fs.ReadFile(rte.Styles(), "rastrillo.css")
	if err != nil {
		t.Fatal(err)
	}
	defined := func(src []byte) map[string]bool {
		out := map[string]bool{}
		for _, match := range regexp.MustCompile(`(--[a-z0-9-]+)\s*:`).
			FindAllSubmatch(src, -1) {
			out[string(match[1])] = true
		}
		return out
	}
	inTokens := defined(CoreCSS())
	var themes []map[string]bool
	for _, name := range ThemeNames() {
		css, _ := ThemeCSS(name)
		themes = append(themes, defined(css))
	}
	for _, match := range regexp.MustCompile(`var\((--rst-[a-z0-9-]+)`).
		FindAllSubmatch(css, -1) {
		name := string(match[1])
		if inTokens[name] {
			continue
		}
		for index, th := range themes {
			if !th[name] {
				t.Errorf("rastrillo.css reads %s, which neither tokens.css "+
					"nor the %s theme defines", name, ThemeNames()[index])
			}
		}
	}

	read := map[string]bool{}
	for _, file := range []string{"editor.css", "popover.css"} {
		css, err := fs.ReadFile(rte.Styles(), file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range regexp.MustCompile(`var\((--rte-[a-z0-9-]+)`).
			FindAllSubmatch(css, -1) {
			read[string(match[1])] = true
		}
	}
	for name := range defined(css) {
		if strings.HasPrefix(name, "--rte-") && !read[name] {
			t.Errorf("rastrillo.css sets %s, which no editor rule reads", name)
		}
	}
}

func TestRTEPictureMarkupBelongsOnlyToConfiguredFields(t *testing.T) {
	data := map[string]any{
		"Name": "body", "Base": "/team", "Label": "Body",
		"Editor": rte.Field{},
		"Value":  `<div data-rst-atom="picture" data-ref="one">Sea</div>`,
	}
	if got := render(t, "rte-field", data); strings.Contains(got,
		"data-rst-rte-pictures") || strings.Contains(got, "body.draft") ||
		strings.Contains(got, `data-cmd="picture"`) {
		t.Error("pictures were enabled without an adapter")
	}
	resolved := 0
	config := &rte.Pictures{
		Draft: `new & "unsaved"`, Upload: "/upload", RequireAlt: true,
		Resolve: func(ref string) (rte.Picture, error) {
			resolved++
			return rte.Picture{Ref: ref, Preview: "/private/one",
				Width: 42, Height: 20, Alt: "Catalogue suggestion"}, nil
		},
		Render: func(rte.Picture) template.HTML { return "" },
	}
	data["Editor"] = rte.Field{Pictures: config}
	got := render(t, "rte-field", data)
	for _, want := range []string{
		`data-cmd="picture"`, `data-rst-rte-pictures="body"`,
		`data-upload="/team/upload"`, `data-base="/team/"`,
		`name="body.draft" value="new &amp; &#34;unsaved&#34;"`,
		`/private/one`, `data-require-alt`, `role="alert"`, `role="status"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing markup %q", want)
		}
	}
	if strings.Contains(got, "Catalogue suggestion") {
		t.Error("the field exposed the catalogue description")
	}
	data["HTMLSource"] = false
	if got := render(t, "rte-field", data); resolved != 1 ||
		strings.Contains(got, "/private/one") {
		t.Errorf("resolved %d times for one HTML and one plain draft", resolved)
	}
}
