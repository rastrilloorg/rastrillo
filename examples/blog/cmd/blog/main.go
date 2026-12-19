// Command blog runs the example blog.
//
// Static assets are embedded and fingerprinted (see assets.go and
// blog.Assets), so the binary is self-contained and runs from anywhere:
//
//	cd examples/blog && go build ./cmd/blog && ./blog -addr :8080
package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/locales"
	"amadan.net/rastrillo/rastrillo/ui"

	"blog/gen"
	genlocales "blog/gen/locales"
	"blog/internal/blog"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// Run end to end: rastrillo resolves the activation argv, opens the
	// database (pragmas, eager ping, the schema migration), and hands
	// the *sql.DB back through Router — the F4 seam. No hand-copied
	// DSN, no Resolve dance, no double-open to avoid.
	err := rastrillo.Run(rastrillo.Options{
		DBPath: "blog.db",
		// The generated postsstore.Migrations creates the posts table
		// first; blog.Migrations already carries that plus the app's
		// own additive published column, in that order (see
		// internal/blog/store.go).
		Migrations:  blog.Migrations,
		BaseCatalog: genlocales.BaseCatalog,
		Logger:      logger,
		// Locales and DefaultLocale come from manifest/app.toml, through
		// gen/locales. Boot refuses a configuration whose packs this
		// binary does not link.
		Locales:       genlocales.Locales,
		DefaultLocale: genlocales.DefaultLocale,
		Router: func(db *sql.DB) (*http.ServeMux, error) {
			// Bodies stored before the editor were plain text; this
			// rewrites them as HTML, once, before anything reads one
			// (see its doc comment). Here for the same reason as Boot:
			// Router runs after the schema is applied.
			if err := blog.UpgradePlainBodies(context.Background(), db); err != nil {
				return nil, err
			}
			// Boot runs here because Router is called after OpenDB has
			// applied Migrations, the schema Boot upgrades and checks;
			// its error stops the start rather than serve that data.
			booted, err := gen.Boot(context.Background(), db)
			if err != nil {
				return nil, err
			}

			// locales.CheckConfig already ran inside rastrillo.Handler
			// (Options.Locales/DefaultLocale above); this call is only
			// to get its result back, for ui.Pages to format and
			// dispatch by (Task 9, 13).
			cfg, err := locales.CheckConfig(genlocales.DefaultLocale, genlocales.Locales)
			if err != nil {
				return nil, err
			}
			app, err := blog.NewApp(cfg)
			if err != nil {
				return nil, err
			}

			// A fresh Ctx per request. Nobody signs in here, so the
			// admin screens answer only because OpenToEveryone lets
			// them. Render is the manifest system's seam (design
			// doc): app.Render serves both the app's own hand pages
			// and the generated ones (see genrender.go).
			mux := gen.Router(booted, func(*http.Request) *rastrillo.Ctx {
				return &rastrillo.Ctx{DB: db, Logger: logger,
					Authorize: blog.OpenToEveryone, Render: app.Render}
			})

			// The app serves its own static files — the framework
			// never does. They are embedded (see assets.go), so the
			// binary is self-contained wherever it starts (F8), and
			// fingerprinted: the layout's {{asset ...}} hrefs carry
			// each file's content hash, and blog.Assets.Handler
			// serves those URLs cacheable-forever (the same Assets
			// instance, so href and handler always agree).
			// "GET /static/" is a longer pattern than "GET /{$}", so
			// the stdlib mux prefers it and no ordering care is
			// needed.
			mux.Handle("GET /static/", blog.Assets.Handler())
			// The rich-text editor's stylesheet and module, served
			// from the rastrillo module (blog.RTEAssets) as pow is in
			// examples/notes, under the paths the layout's rteAsset
			// hrefs name.
			mux.Handle("GET /rte/", http.StripPrefix("/rte/", blog.RTEAssets.Handler()))

			// app.Middleware puts the request's localizer on the
			// context (ui.Pages.Middleware); Router must return a
			// *http.ServeMux, so an outer one carries it instead of
			// wrapping mux in place.
			outer := http.NewServeMux()
			outer.Handle("/", app.Middleware(mux))
			return outer, nil
		},
		// Link previews need the app's public address.
		Wrap: ui.WithOrigin(rastrillo.Origin("BLOG_ORIGIN", logger)),
	})
	if err != nil {
		logger.Error("serve failed", "err", err)
		os.Exit(1)
	}
}
