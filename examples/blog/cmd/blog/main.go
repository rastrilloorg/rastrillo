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
		Router: func(database *sql.DB) (*http.ServeMux, error) {
			return blogRouter(database, logger)
		},
		// Link previews need the app's public address.
		Wrap: ui.WithOrigin(rastrillo.Origin("BLOG_ORIGIN", logger)),
	})
	if err != nil {
		logger.Error("serve failed", "err", err)
		os.Exit(1)
	}
}

// Upgrade plain posts only after Run has applied the schema. Both the
// template and the operations expect HTML when the first request arrives.
func blogRouter(database *sql.DB, logger *slog.Logger) (
	*http.ServeMux, error,
) {
	ctx := context.Background()
	if err := blog.UpgradePlainBodies(ctx, database); err != nil {
		return nil, err
	}
	booted, err := gen.Boot(ctx, database)
	if err != nil {
		return nil, err
	}
	cfg, err := locales.CheckConfig(genlocales.DefaultLocale,
		genlocales.Locales)
	if err != nil {
		return nil, err
	}
	app, err := blog.NewApp(cfg)
	if err != nil {
		return nil, err
	}

	// Nobody signs in to this example. The admin screens answer only
	// because OpenToEveryone lets them.
	mux := gen.Router(booted, func(*http.Request) *rastrillo.Ctx {
		return &rastrillo.Ctx{DB: database, Logger: logger,
			Authorize: blog.OpenToEveryone, Render: app.Render}
	})
	mux.Handle("GET /static/", blog.Assets.Handler())
	mux.Handle("GET /rte/",
		http.StripPrefix("/rte/", blog.RTEAssets.Handler()))

	// Router must return a ServeMux, so an outer one carries the
	// middleware that supplies each page's localizer.
	outer := http.NewServeMux()
	outer.Handle("/", app.Middleware(mux))
	return outer, nil
}
