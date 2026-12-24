package main

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/sessions"
)

type App struct {
	database *db.DB
	logger   *slog.Logger
	origin   string
	sessions *sessions.Sessions
}

// New migrates the database to the release and builds the app, as one
// router inside the ServeMux that rastrillo.Options.Mux takes.
func New(
	database *db.DB, origin, release string, logger *slog.Logger,
) (*http.ServeMux, error) {
	if pagesErr != nil {
		return nil, pagesErr
	}
	schema, err := schemaFor(release)
	if err != nil {
		return nil, err
	}
	migrated, err := migrate.Apply(context.Background(), database, schema)
	if err != nil {
		return nil, err
	}
	logger.Info("migrate", "applied", migrated.Applied,
		"skipped", migrated.Skipped)
	store, err := sessions.New(sessions.Config{
		DB: database.Writer(), Origin: origin, Logger: logger,
		SigninPath: string(signinPage),
	})
	if err != nil {
		return nil, err
	}
	app := &App{database: database, logger: logger, origin: origin,
		sessions: store}
	router := chi.NewRouter()
	Routes(action.NewRoutes(router, app.contextFor), app)
	mux := http.NewServeMux()
	mux.Handle("/", router)
	return mux, nil
}
