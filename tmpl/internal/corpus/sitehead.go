package corpus

import (
	"bytes"
	"html/template"
	"image"
	"image/png"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/locales"
	"amadan.net/rastrillo/rastrillo/ui"
)

// siteHeadPages is a shipped shell whose site-head has every tag to
// write, with a page that takes the app's blocks and one that has its
// own. The other layouts here predate site-head.
func siteHeadPages() PagesCase {
	return PagesCase{
		Name:  "ui-pages-site-head",
		Build: buildSiteHeadPages,
		Runs: func(pages *ui.Pages) []PageRun {
			return inBothLanguages(pages, siteHeadRuns)
		},
	}
}

func buildSiteHeadPages() (*ui.Pages, error) {
	config, err := locales.CheckConfig("en", []string{"es", "en"})
	if err != nil {
		return nil, err
	}
	layout, _ := ui.Layout("stage")
	theme, _ := ui.ThemeCSS("day")
	content := `{{define "content"}}<p>x</p>{{end}}`
	files := fstest.MapFS{
		"layout.html":          {Data: layout},
		"plain.html":           {Data: []byte(content)},
		"own.html":             {Data: []byte(content + siteHeadBlocks)},
		"static/theme.css":     {Data: theme},
		"static/favicon.svg":   {},
		"static/favicon.ico":   {},
		"static/og.png":        {Data: cardPicture()},
		"static/launch.png":    {},
		"static/rastrillo.js":  {},
		"static/transition.js": {},
	}
	assets := rastrillo.NewAssets(files)
	return ui.NewPages(ui.PagesConfig{
		App: files, Layout: "layout.html", Locale: config,
		Pages: map[string]ui.PageFile{
			"plain": {Path: "plain.html"}, "own": {Path: "own.html"},
		},
		Assets: assets,
		Site:   ui.Site{Name: "Tom & Jerry's", Description: specials},
		Funcs:  template.FuncMap{"asset": assets.Path},
		Logger: quiet,
	})
}

// cardPicture is a PNG whose size the head can read.
func cardPicture() []byte {
	var written bytes.Buffer
	blank := image.NewGray(image.Rect(0, 0, 4, 2))
	if err := png.Encode(&written, blank); err != nil {
		panic(err)
	}
	return written.Bytes()
}

const siteHeadBlocks = `{{define "title"}}The "{{.Name}}" &amp; more{{end}}` +
	`{{define "description"}}About {{.Name}}{{end}}` +
	`{{define "image"}}static/{{.File}}{{end}}` +
	`{{define "image-alt"}}{{.Name}}{{end}}` +
	`{{define "share-path"}}/{{end}}`

func siteHeadRuns(localizer *ui.Localizer) []PageRun {
	request := map[string]any{
		"L": localizer, "Origin": "https://hub.example", "Base": "/acme",
		"Return": "/fr/orders?token=1", "Name": specials,
		"File": "launch.png",
	}
	// Neither offered language has a region, which og:locale needs.
	regional := ui.NewLocalizer("en-GB", "en-GB",
		func(key string, _ ...any) string { return key })
	abroad := map[string]any{"L": regional, "Return": "/"}
	gone := map[string]any{
		"L": localizer, "Scheme": "dark", "Name": "Ana", "File": specials,
	}
	return []PageRun{
		{"plain", map[string]any{"L": localizer}}, {"plain", abroad},
		{"plain", request}, {"own", request}, {"own", gone},
	}
}
