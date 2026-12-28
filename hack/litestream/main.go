// Command litestreamrecipe is the recipe in docs/site/hosting-elsewhere.md,
// "Litestream inside your app", as a program its tests can run. It is a
// module of its own so that Litestream stays out of the framework's.
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
)

func main() {
	options := rastrillo.Options{DBPath: "notes.db", Logger: slog.Default()}
	if err := serve(options, func(*db.DB) error { return nil }); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

// serve stands for a new app's main, with use where the app would serve
// and an error returned where it would exit.
func serve(options rastrillo.Options, use func(*db.DB) error) error {
	logger := options.Logger
	stop, err := replicate(options.DBPath,
		os.Getenv("NOTES_REPLICA_URL"), logger)
	if err != nil {
		return fmt.Errorf("replicate: %w", err)
	}
	database, err := db.Open(options.DBPath, logger)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	err = use(database)
	err = errors.Join(err, database.Close(), stop())
	return err
}
