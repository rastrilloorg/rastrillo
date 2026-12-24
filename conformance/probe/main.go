// Command conformprobe is Rastrillo's conformance probe: a notes app that
// the kit in rastrillo/spec starts and checks. probe/core.md there says
// what it does. It is test equipment and never holds real data.
package main

import (
	"log/slog"
	"os"
	"slices"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if slices.Equal(os.Args[1:], []string{"vectors"}) {
		err := answerVectors(os.Stdin, os.Stdout)
		exitOnError(logger, "answer the vectors", err)
		return
	}
	options, err := rastrillo.Resolve(settings(logger))
	exitOnError(logger, "resolve activation", err)
	database, err := db.Open(options.DBPath, logger)
	exitOnError(logger, "open database", err)
	defer database.Close()
	origin := rastrillo.Origin("PROBE_ORIGIN", logger)
	options.Mux, err = New(
		database, origin, os.Getenv("PROBE_RELEASE"), logger)
	exitOnError(logger, "build app", err)
	// The app opened the database itself: Serve must not open another.
	options.DBPath = ""
	exitOnError(logger, "serve", rastrillo.Serve(options))
}

// settings is what the tests start the probe with too.
func settings(logger *slog.Logger) rastrillo.Options {
	return rastrillo.Options{
		DBPath:        "probe.db",
		Logger:        logger,
		DefaultLocale: locale,
		ErrorPage:     ErrorPage,
		// The probe has neither, and a path it does not list is a 404.
		NoSchemeSwitch:     true,
		NoSpeculationRules: true,
	}
}

func exitOnError(logger *slog.Logger, step string, err error) {
	if err != nil {
		logger.Error(step, "err", err)
		os.Exit(1)
	}
}
