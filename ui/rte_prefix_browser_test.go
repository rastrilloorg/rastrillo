//go:build browser

package ui_test

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/locales"
	"amadan.net/rastrillo/rastrillo/rte"
	"amadan.net/rastrillo/rastrillo/ui"
)

// Use Pages and the real prefix middleware. A fixture served at the
// root would keep working if an asset or a form left the app's path.
const draftLayout = `{{define "layout"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Write a message</title>
<link rel="stylesheet" href="{{path $ pageStylesheet}}">
<link rel="stylesheet" href="{{path $ (asset "static/theme.css")}}">
<link rel="stylesheet" href="{{path $ (editorAsset "rte.css")}}">
<script type="module" src="{{path $ (editorAsset "rte-field.js")}}"></script>
</head><body><main>{{template "content" .}}</main></body></html>{{end}}`

const draftContent = `{{define "content"}}
<form rst-form method="post" action="{{path $ "/save"}}">
{{template "rte-field" dict "L" .L "Base" .Base
  "Name" "body" "Label" "Message" "Editor" .Editor "Value" .Body
  "HTMLSource" .Source}}
<div>
<button rst-btn type="submit" id="save">Save</button>
<button rst-btn type="submit" id="preview"
  formaction="{{path $ "/preview"}}">Preview</button>
</div>
</form>
{{end}}`

type draftPage struct {
	ui.Localized
	Editor rte.Field
	Body   string
	Source any
}

type draftPost struct {
	Action, Body, Format string
}

type draftApp struct {
	editor  rte.Field
	body    string
	source  any
	delay   <-chan struct{}
	routes  func(*http.ServeMux)
	receive func(*http.Request)
}

func (app draftApp) open(t *testing.T, opts ...harness.Option) (
	*harness.Rig, <-chan draftPost,
) {
	t.Helper()
	theme, _ := ui.ThemeCSS("day")
	files := fstest.MapFS{
		"layout.html":       {Data: []byte(draftLayout)},
		"write.html":        {Data: []byte(draftContent)},
		"static/core.css":   {Data: ui.CoreCSS()},
		"static/extras.css": {Data: ui.ExtrasCSS()},
		"static/theme.css":  {Data: theme},
	}
	assets := rastrillo.NewAssets(files)
	editor := rastrillo.NewAssets(rte.Assets())
	cfg, err := locales.CheckConfig("en", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ui.NewPages(ui.PagesConfig{
		App: files, Layout: "layout.html", Assets: assets,
		Pages:  map[string]ui.PageFile{"write": {Path: "write.html"}},
		Locale: cfg, LocaleFS: files,
		Funcs: template.FuncMap{
			"asset": assets.Path,
			"editorAsset": func(name string) string {
				return "/editor" + editor.Path(name)
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	posts := make(chan draftPost, 4)
	rig := harness.New(t, func(origin string) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("GET /static/", assets.Handler())
		modules := http.StripPrefix("/editor/", editor.Handler())
		mux.HandleFunc("GET /editor/", func(response http.ResponseWriter,
			request *http.Request) {
			if app.delay != nil && strings.HasSuffix(request.URL.Path, ".js") {
				select {
				case <-app.delay:
				case <-request.Context().Done():
					return
				}
			}
			modules.ServeHTTP(response, request)
		})
		mux.Handle("GET /{$}", pages.Middleware(http.HandlerFunc(
			func(response http.ResponseWriter, request *http.Request) {
				if app.editor.Pictures != nil {
					http.SetCookie(response, &http.Cookie{
						Name: "writer", Value: "one", Path: "/team/",
						HttpOnly: true,
					})
				}
				data := draftPage{ui.ForRequest(request), app.editor,
					app.body, app.source}
				if err := pages.Execute(response, "write", data); err != nil {
					t.Errorf("writing draft: %v", err)
				}
			})))
		for _, action := range []string{"/save", "/preview"} {
			mux.HandleFunc("POST "+action, func(response http.ResponseWriter,
				request *http.Request) {
				if app.receive != nil {
					app.receive(request)
				}
				posts <- draftPost{request.URL.Path,
					request.PostFormValue("body"),
					request.PostFormValue("body.rte")}
				fmt.Fprint(response, `<!doctype html><title>Saved</title>`+
					`<main id="saved">Saved</main>`)
			})
		}
		if app.routes != nil {
			app.routes(mux)
		}
		handler, closeAll, err := rastrillo.Handler(rastrillo.Options{
			CSP: "default-src 'self'; script-src 'self'; style-src 'self'; " +
				"img-src 'self'; connect-src 'self'; object-src 'none'; " +
				"base-uri 'none'; form-action 'self'",
			Mux: mux, BasePath: basepath.Config{Origin: origin, Slug: "team"},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { closeAll() })
		return handler
	}, opts...)
	return rig, posts
}

func TestRTEFieldWorksBelowTheAppsBasePath(t *testing.T) {
	rig, posts := (draftApp{}).open(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/team/"))
	rig.Screen("#body-editor", "editor under /team")
	rig.Run(chromedp.Click(chromedp.CSS("#body-editor")), typeText("Words"))
	waitValue(t, rig, "body", "<p>Words</p>")
	paths := harness.Evaluate[[]string](rig, `performance
        .getEntriesByType("resource")
        .map(entry => new URL(entry.name).pathname)`)
	bundle, style := false, false
	for _, path := range paths {
		if path == "/favicon.ico" {
			continue
		}
		if !strings.HasPrefix(path, "/team/") {
			t.Errorf("request left the app's base path: %s", path)
		}
		bundle = bundle || path == "/team/editor/prosemirror/prosemirror.js"
		style = style || strings.HasPrefix(path, "/team/static/core.")
	}
	if !bundle || !style {
		t.Errorf("missing ProseMirror or the page stylesheet in %q", paths)
	}
	rig.Run(chromedp.Click(chromedp.CSS("#preview")))
	rig.Screen("#saved", "preview under /team")
	if got := <-posts; got != (draftPost{"/preview", "<p>Words</p>", "1"}) {
		t.Errorf("preview received %+v, want the marked HTML", got)
	}
}
