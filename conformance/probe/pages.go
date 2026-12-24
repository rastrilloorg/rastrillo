package main

import (
	"embed"
	"html/template"
	"io/fs"
	"maps"
	"net/http"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/locales"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
	"amadan.net/rastrillo/rastrillo/ui"
	"amadan.net/rastrillo/spec/shared"
)

const locale = "en"

//go:embed templates
var templateFS embed.FS

// assets serves the shared fixtures, whose tree starts at static/.
var assets = rastrillo.NewAssets(fixtures())

var pages, pagesErr = newPages()

func fixtures() fs.FS {
	tree, err := fs.Sub(shared.Files, "fixtures")
	if err != nil {
		panic(err) // only a malformed path fails, and it is written here
	}
	return tree
}

func newPages() (*ui.Pages, error) {
	config, err := locales.CheckConfig(locale, nil)
	if err != nil {
		return nil, err
	}
	files := map[string]ui.PageFile{}
	for _, name := range []string{
		"home", "signin", "notes", "note", "plain", "errors",
	} {
		files[name] = ui.PageFile{Path: "templates/" + name + ".html"}
	}
	return ui.NewPages(ui.PagesConfig{
		App: templateFS, Layout: "templates/layout.html",
		Shared: []string{"templates/form.html"},
		Pages:  files, Locale: config, Assets: assets,
		Funcs: template.FuncMap{"asset": assets.Path, "marked": marked},
	})
}

// marked puts the element that the kit looks for round a field's message.
// field-text has no key for an attribute there, so the element goes in
// as the message.
func marked(field, message string) template.HTML {
	if message == "" {
		return ""
	}
	return template.HTML(`<span data-error="` +
		template.HTMLEscapeString(field) + `">` +
		template.HTMLEscapeString(message) + `</span>`)
}

// contextFor is each request's Ctx. Its Render draws through the request
// it was built for.
func (app *App) contextFor(request *http.Request) (*rastrillo.Ctx, error) {
	return &rastrillo.Ctx{
		DB: app.database.Writer(), Logger: app.logger, Assets: assets,
		ErrorPage: ErrorPage,
		Render: func(_ *rastrillo.Ctx, response http.ResponseWriter,
			page string, status int, data any) {
			values, _ := data.(map[string]any)
			renderPage(response, request, page, status, values)
		},
	}, nil
}

func renderPage(
	response http.ResponseWriter, request *http.Request,
	page string, status int, data map[string]any,
) {
	err := pages.Render(response, request, status, page,
		func(bool) (any, error) {
			values := map[string]any{"L": pages.LocalizerFor(request)}
			maps.Copy(values, data)
			return values, nil
		})
	if err != nil {
		http.Error(response, "Something went wrong.",
			http.StatusInternalServerError)
	}
}

// ErrorPage draws templates/errors.html for a refusal and, through
// Options.ErrorPage, for a panic.
func ErrorPage(
	response http.ResponseWriter, request *http.Request, status int,
	ref string,
) {
	renderPage(response, request, "errors", status,
		map[string]any{"Status": status, "Ref": ref})
}
