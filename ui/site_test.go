package ui

import (
	"bytes"
	"fmt"
	"html/template"
	"image"
	"image/png"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/basepath/basepathtest"
	"amadan.net/rastrillo/rastrillo/locales"
)

const notesOrigin = "https://notes.example"

var notes = Site{Name: "Notes", Description: "Shared notes."}

// iconFiles is an app's static tree with every file the head links.
func iconFiles() *rastrillo.Assets {
	theme := ":root{--rst-accent:light-dark(#111111,#222222);" +
		"--rst-bg:light-dark(#fafafa,#0a0a0a)}"
	files := fstest.MapFS{"static/theme.css": {Data: []byte(theme)}}
	for _, name := range []string{"favicon.svg", "favicon.ico",
		"apple-touch-icon.png", "icon-192.png", "icon-512.png",
		"site.webmanifest", "launch.png"} {
		files["static/"+name] = &fstest.MapFile{Data: []byte(name)}
	}
	files["static/og.png"] = &fstest.MapFile{Data: pictureOf(1200, 630)}
	return rastrillo.NewAssets(files)
}

func pictureOf(width, height int) []byte {
	var written bytes.Buffer
	blank := image.NewGray(image.Rect(0, 0, width, height))
	if err := png.Encode(&written, blank); err != nil {
		panic(err)
	}
	return written.Bytes()
}

// headCase is one page in one shell: the app's settings, the page's own
// blocks and what its handler passes.
type headCase struct {
	shell  string // column when empty
	site   Site
	assets *rastrillo.Assets
	blocks string
	data   map[string]any
}

// pages builds the app around the one page.
func (head headCase) pages(t *testing.T) *Pages {
	t.Helper()
	if head.shell == "" {
		head.shell = "column"
	}
	layout, ok := Layout(head.shell)
	if !ok {
		t.Fatalf("no %s layout", head.shell)
	}
	config, err := locales.CheckConfig("en", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	page := `{{define "content"}}<p>x</p>{{end}}` + head.blocks
	app := fstest.MapFS{
		"layout.html": {Data: layout}, "page.html": {Data: []byte(page)},
	}
	built, err := NewPages(PagesConfig{
		App: app, Layout: "layout.html", Locale: config,
		Pages:  map[string]PageFile{"page": {Path: "page.html"}},
		Assets: head.assets, Site: head.site,
		Funcs: template.FuncMap{
			"asset": func(name string) string { return "/" + name },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// render is the page's <head>.
func (head headCase) render(t *testing.T) string {
	t.Helper()
	pages := head.pages(t)
	data := map[string]any{"L": pages.Localizer("en")}
	for key, value := range head.data {
		data[key] = value
	}
	page, err := runPage(pages, "page", data)
	if err != nil {
		t.Fatalf("%s: %v", head.shell, err)
	}
	written, _, _ := strings.Cut(page, "</head>")
	return written
}

// atHome is the data of a request for / at notesOrigin.
func atHome() map[string]any {
	return map[string]any{"Origin": notesOrigin, "Return": "/"}
}

func wantIn(t *testing.T, where, head string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(head, want) {
			t.Errorf("%s: no %s in\n%s", where, want, head)
		}
	}
}

func wantNotIn(t *testing.T, where, head string, refused ...string) {
	t.Helper()
	for _, text := range refused {
		if strings.Contains(head, text) {
			t.Errorf("%s: has %s in\n%s", where, text, head)
		}
	}
}

func TestSiteHeadWritesEveryTag(t *testing.T) {
	linked := regexp.MustCompile(`(?:href|content)="(?:` + notesOrigin +
		`)?/static/(favicon|apple-touch-icon|site|og)\.[0-9a-f]{16}\.`)
	for _, shell := range LayoutNames() {
		page := headCase{
			shell: shell, site: notes, assets: iconFiles(), data: atHome(),
		}
		page.data["L"] = NewLocalizer("en", "en-IE", defaultTf)
		head := page.render(t)
		wantIn(t, shell, head, `<title>Notes</title>`,
			`<meta name="description" content="Shared notes.">`,
			`<link rel="icon" type="image/svg+xml" href="/static/favicon.`,
			`<link rel="icon" sizes="32x32" href="/static/favicon.`,
			`<link rel="apple-touch-icon" href="/static/apple-touch-icon.`,
			`<link rel="manifest" href="/static/site.`,
			`<meta name="theme-color" content="#fafafa" `+
				`media="(prefers-color-scheme: light)">`,
			`<meta name="theme-color" content="#0a0a0a" `+
				`media="(prefers-color-scheme: dark)">`,
			`<meta property="og:type" content="website">`,
			`<meta property="og:site_name" content="Notes">`,
			`<meta property="og:title" content="Notes">`,
			`<meta property="og:description" content="Shared notes.">`,
			`<meta property="og:url" content="https://notes.example/">`,
			`<meta property="og:image" `+
				`content="https://notes.example/static/og.`,
			`<meta property="og:image:width" content="1200">`,
			`<meta property="og:image:height" content="630">`,
			`<meta property="og:image:alt" content="Notes">`,
			`<meta property="og:locale" content="en_IE">`,
			`<meta name="twitter:card" content="summary_large_image">`)
		if got := len(linked.FindAllString(head, -1)); got != 5 {
			t.Errorf("%s: %d fingerprinted files, want 5 in\n%s", shell,
				got, head)
		}
	}
}

func TestSiteHeadLeavesOutWhatTheAppLacks(t *testing.T) {
	for _, shell := range LayoutNames() {
		for name, assets := range map[string]*rastrillo.Assets{
			"no Assets": nil,
			"no files":  rastrillo.NewAssets(fstest.MapFS{}),
		} {
			head := headCase{shell: shell, assets: assets}.render(t)
			wantIn(t, shell+", "+name, head, `<title>Hello</title>`)
			wantNotIn(t, shell+", "+name, head, `rel="icon"`,
				`apple-touch-icon`, `manifest`, `theme-color`, `og:`,
				`twitter:`, `name="description"`, `content=""`, `href=""`)
		}
	}
}

// An address the request does not know is left out, never written
// relative, and the rest of the preview stays.
func TestSiteHeadNeedsAnOriginForAbsoluteURLs(t *testing.T) {
	head := headCase{
		site: notes, assets: iconFiles(), data: map[string]any{"Return": "/"},
	}.render(t)
	wantIn(t, "no Origin", head, `og:title`, `rel="icon"`)
	wantNotIn(t, "no Origin", head, `og:url`, `og:image`)
}

func TestSiteHeadEscapesTheName(t *testing.T) {
	head := headCase{
		site: Site{Name: `Tom & Jerry's "Café"`}, data: atHome(),
	}.render(t)
	escaped := `Tom &amp; Jerry&#39;s &#34;Café&#34;`
	wantIn(t, "name", head, `<title>`+escaped+`</title>`,
		`og:site_name" content="`+escaped+`"`,
		`og:title" content="`+escaped+`"`)
}

func TestShareURLCarriesBaseAndLocaleNotQuery(t *testing.T) {
	head := headCase{site: notes, assets: iconFiles(), data: map[string]any{
		"Origin": "https://hub.example", "Base": "/acme",
		"Return": "/fr/orders?return_to=%2Fx#top",
	}}.render(t)
	wantIn(t, "base", head,
		`og:url" content="https://hub.example/acme/fr/orders"`,
		`og:image" content="https://hub.example/acme/static/og.`,
		`rel="manifest" href="/acme/static/site.`)
	wantNotIn(t, "base", head, "return_to")
	if leaks := basepathtest.Leaks([]byte(head), "/acme"); leaks != nil {
		t.Errorf("outside the base: %s", leaks)
	}
}

// ShareURL joins an origin only to a root-absolute path: anything else
// would change the host.
func TestShareURLRefusesARelativePath(t *testing.T) {
	data := map[string]any{"Origin": notesOrigin}
	for path, want := range map[string]string{
		"/a": notesOrigin + "/a", "": "", "a": "", ".evil.example/": "",
	} {
		if got := (SiteHead{}).ShareURL(data, path); got != want {
			t.Errorf("ShareURL(%q) = %q, want %q", path, got, want)
		}
	}
	if got := (SiteHead{}).ShareURL(nil, "/a"); got != "" {
		t.Errorf("ShareURL with no Origin = %q, want none", got)
	}
}

func TestPageOverridesTheCard(t *testing.T) {
	blocks := `{{define "description"}}The "new" one & more.{{end}}` +
		`{{define "image"}}https://cdn.example/a.png{{end}}` +
		`{{define "image-alt"}}A launch{{end}}`
	// The second app has no description or card of its own to replace.
	for name, head := range map[string]headCase{
		"over the app's": {site: notes, assets: iconFiles()},
		"over nothing":   {site: Site{Name: "Notes"}},
	} {
		head.blocks, head.data = blocks, atHome()
		written := head.render(t)
		said := `content="The &#34;new&#34; one &amp; more."`
		wantIn(t, name, written, `name="description" `+said,
			`og:description" `+said,
			`og:image" content="https://cdn.example/a.png"`,
			`og:image:alt" content="A launch"`)
		wantNotIn(t, name, written, "og:image:width", "og:image:height",
			"Shared notes.")
	}
}

func TestPageNamesALocalImage(t *testing.T) {
	const address = "https://notes.example/b/static/launch."
	hashed := regexp.MustCompile(`og:image" content="` +
		regexp.QuoteMeta(address) + `[0-9a-f]{16}\.png"`)
	head := headCase{site: notes, assets: iconFiles(),
		blocks: `{{define "image"}}
  static/{{.File}}
{{end}}`,
		data: map[string]any{
			"File": "launch.png", "Origin": notesOrigin, "Base": "/b",
		}}
	written := head.render(t)
	if !hashed.MatchString(written) {
		t.Errorf("no fingerprinted %s*.png in\n%s", address, written)
	}
	wantNotIn(t, "local image", written, "og:image:width")
	delete(head.data, "Origin")
	wantNotIn(t, "no Origin", head.render(t), "og:image")
}

// A path taken straight from the request can hold a live token.
func TestShareURLDropsAnOverridesQuery(t *testing.T) {
	head := headCase{site: notes,
		blocks: `{{define "share-path"}}{{opt $ "Return"}}{{end}}`,
		data:   map[string]any{"Origin": notesOrigin}}
	for _, address := range []string{
		"/confirm?token=secret", "/confirm#secret", "/confirm?a=1#secret",
	} {
		head.data["Return"] = address
		written := head.render(t)
		wantIn(t, address, written,
			`og:url" content="https://notes.example/confirm"`)
		wantNotIn(t, address, written, "secret")
	}
}

// Every way to write a file the app has reaches the one fingerprinted
// address, and an address elsewhere is left as the page wrote it.
func TestSiteHeadResolvesEveryImageForm(t *testing.T) {
	assets := iconFiles()
	launch := notesOrigin + assets.Path("static/launch.png")
	const signed = "https://cdn.example/a.png?size=2&sig=x"
	for image, want := range map[string]string{
		"static/launch.png":              launch,
		"/static/launch.png":             launch,
		assets.Path("static/launch.png"): launch,
		signed:                           signed,
		"https://cdn.example:8443/a.png": "https://cdn.example:8443/a.png",
	} {
		head := headCase{
			site: notes, assets: assets, data: atHome(),
			blocks: `{{define "image"}}` + image + `{{end}}`,
		}.render(t)
		wantIn(t, image, head, `og:image" content="`+
			template.HTMLEscapeString(want)+`"`)
	}
}

// What an image block gives that a preview cannot show is left out: a
// file the app lacks, and any address but https.
func TestSiteHeadLeavesOutAnImageItCannotLink(t *testing.T) {
	for _, image := range []string{"static/gone.png", "/static/gone.png",
		"/static/launch.0123456789abcdef.png", "//cdn.example/a.png",
		"http://cdn.example/a.png", "data:image/png;base64,AA",
		"https://", "https:///a.png", "https://:443/a.png",
		"https://bad host/a.png", `{{""}}`} {
		for name, assets := range map[string]*rastrillo.Assets{
			"files": iconFiles(), "no Assets": nil,
		} {
			head := headCase{
				site: notes, assets: assets, data: atHome(),
				blocks: `{{define "image"}}` + image + `{{end}}`,
			}.render(t)
			wantNotIn(t, image+", "+name, head, "og:image")
		}
	}
}

func TestShareTitleOverride(t *testing.T) {
	step := `{{define "title"}}Step 2{{end}}`
	head := headCase{site: notes, data: atHome(), blocks: step}
	wantIn(t, "title", head.render(t), `<title>Step 2</title>`,
		`og:title" content="Step 2"`)
	head.blocks = step + `{{define "share-title"}}{{(siteHead).Name}}{{end}}` +
		`{{define "share-path"}}/{{end}}`
	head.data["Return"] = "/signin?return_to=%2Fx"
	wantIn(t, "share-title", head.render(t), `<title>Step 2</title>`,
		`og:title" content="Notes"`,
		`og:url" content="https://notes.example/"`)
}

// A title's own quotes would end an attribute it was written into.
func TestATitleMayHoldQuotes(t *testing.T) {
	head := headCase{
		site: notes,
		data: map[string]any{"Query": `a<b`},
		blocks: `{{define "title"}}Results for "{{.Query}}" &amp; more` +
			`{{end}}`,
	}.render(t)
	wantIn(t, "quotes", head, `og:title" content="Results for `+
		`&#34;a&lt;b&#34; &amp; more"`)
}

func TestColourSchemeMetaOnlyWithoutScheme(t *testing.T) {
	const tag = `<meta name="color-scheme" content="light dark">`
	for _, shell := range LayoutNames() {
		wantIn(t, shell, headCase{shell: shell}.render(t), tag)
		dark := headCase{
			shell: shell, data: map[string]any{"Scheme": "dark"},
		}.render(t)
		wantNotIn(t, shell+", dark", dark, `name="color-scheme"`)
	}
}

// The language is the one the page is written in, as lang says. The
// number format only adds a region the identity does not have. og:locale
// is a language and a territory, so with no region it is left out.
func TestSiteHeadSpellsTheLocaleForPreviews(t *testing.T) {
	for _, locale := range []struct{ identity, format, want string }{
		{"en-GB", "en-GB", "en_GB"},
		{"en-GB", "en-US", "en_GB"},
		{"en", "en-IE", "en_IE"},
		{"en", "en", ""},
		{"ga", "en-IE", ""},
		{"yue", "zh-HK", ""},
		{"zh-Hant-TW", "zh-Hant-TW", "zh_TW"},
		{"zh-Hant", "en-US", ""},
		{"zh-Hant", "zh-Hant", ""},
	} {
		localizer := NewLocalizer(locale.identity, locale.format, defaultTf)
		where := locale.identity + " as " + locale.format
		head := headCase{site: notes,
			data: map[string]any{"L": localizer}}.render(t)
		if locale.want == "" {
			wantNotIn(t, where, head, "og:locale")
			continue
		}
		wantIn(t, where, head, `og:locale" content="`+locale.want+`"`)
	}
}

// The blocks run inside the page's own render, so the first requests
// meet html/template escaping them. The -race lane runs TestPages*.
func TestPagesFillTheSiteHeadConcurrently(t *testing.T) {
	pages := headCase{site: notes, assets: iconFiles(),
		blocks: `{{define "title"}}{{.Who}}{{end}}` +
			`{{define "image"}}static/launch.png{{end}}`}.pages(t)
	var requests sync.WaitGroup
	for index := range 16 {
		requests.Go(func() {
			who := fmt.Sprintf("Reader %d", index)
			page, err := runPage(pages, "page", map[string]any{
				"L": pages.Localizer("en"), "Origin": notesOrigin,
				"Who": who,
			})
			if err != nil {
				t.Error(err)
			}
			wantIn(t, who, page, `<title>`+who+`</title>`,
				`og:title" content="`+who+`"`, `/static/launch.`)
		})
	}
	requests.Wait()
}

func TestPagesSiteGivesTheIconsToGo(t *testing.T) {
	head := headCase{site: notes, assets: iconFiles()}.pages(t).Site()
	icon := regexp.MustCompile(`^/static/favicon\.[0-9a-f]{16}\.svg$`)
	if head.Name != "Notes" || !icon.MatchString(head.Icon) {
		t.Errorf("Site() = %+v, want Notes and a fingerprinted icon", head)
	}
}

// The card is the app's own file, and a person may put any picture there.
func TestSiteHeadMeasuresTheCard(t *testing.T) {
	for name, card := range map[string]struct {
		body []byte
		want string
	}{
		"handmade": {pictureOf(800, 400),
			`width" content="800">` + "\n" +
				`<meta property="og:image:height" content="400">`},
		"unreadable": {[]byte("not a picture"), ""},
	} {
		assets := rastrillo.NewAssets(fstest.MapFS{
			"static/og.png": {Data: card.body}})
		head := headCase{
			site: notes, assets: assets, data: atHome(),
		}.render(t)
		wantIn(t, name, head, `og:image" content="`, card.want)
		if card.want == "" {
			wantNotIn(t, name, head, "og:image:width", "og:image:height")
		}
	}
}

// An app from before site-head may have its own template under one of
// its names, for other data. Loading today's shell must not run it: only
// Site.Name says that the app has moved.
func TestSiteHeadRunsNoBlockWithoutAName(t *testing.T) {
	var blocks strings.Builder
	for _, name := range []string{"description", "image", "image-alt",
		"share-title", "share-path"} {
		fmt.Fprintf(&blocks, "{{define %q}}{{.Order.Total.Boom}}{{end}}",
			name)
	}
	head := headCase{assets: iconFiles(), blocks: blocks.String(),
		data: map[string]any{"Origin": notesOrigin, "Order": 7}}
	wantNotIn(t, "no name", head.render(t), `name="description"`, "og:")
	head.site.Description = "Shared notes."
	wantIn(t, "a description", head.render(t),
		`name="description" content="Shared notes."`)
}

// These were names of the head's funcs for a while, and are common ones.
func TestAnAppMayNameItsFuncsAsItLikes(t *testing.T) {
	own := func(id int) string { return fmt.Sprintf("/share/%d", id) }
	for _, name := range []string{"site", "shareURL", "sharePath"} {
		_, err := scriptPages(t,
			map[string]string{"page": content(`{{` + name + ` 7}}`)},
			template.FuncMap{name: own})
		if err != nil {
			t.Errorf("an app's own %s: %v", name, err)
		}
		if _, taken := Funcs()[name]; taken {
			t.Errorf("Funcs has %s, which an app may use", name)
		}
	}
}

// An app overrides these by name, so a rename would silently stop its
// own from being called.
func TestTheSiteHeadKeepsItsOverridableBlockNames(t *testing.T) {
	source, err := partialsFS.ReadFile("partials/site-head.html")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	defined := regexp.MustCompile(`{{define "([^"]+)"`)
	for _, match := range defined.FindAllSubmatch(source, -1) {
		if name := string(match[1]); name != "site-head" {
			got = append(got, name)
		}
	}
	want := []string{"description", "image", "image-alt", "share-title",
		"share-path"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("site-head's blocks are %v, want %v", got, want)
	}
}
