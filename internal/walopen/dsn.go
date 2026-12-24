package walopen

import (
	"log/slog"
	"net/url"
	"os"
	"strings"
)

// DSN is what the driver opens for the database at path, with options,
// written as in a query string.
//
// The driver cuts a path at its first "?" and reads options from there,
// so a "?" in a file's name goes to it as a file: URI. An app that ran
// before this has its data under the cut name, and one that writes
// options in its path has it there too: while that is the only file, it
// is the one to open. Joined with "&", the path's options and these each
// keep their own. A nil logger is slog.Default().
func DSN(path, options string, logger *slog.Logger) string {
	file, _, found := strings.Cut(path, "?")
	switch {
	case !found:
		return path + "?" + options
	case strings.HasPrefix(path, "file:"), file == ":memory:":
		return path + "&" + options
	case !isFile(path) && isFile(file):
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("no database file exists at the full path, so "+
			"Rastrillo opened the file before the \"?\". Stop the app, "+
			"then rename that file and its -wal file, if present, to "+
			"match the full path, or remove the \"?\" and everything "+
			"after it from the path.",
			"path", path, "opened", file)
		return path + "&" + options
	}
	uri := "file:"
	if strings.HasPrefix(path, "/") {
		// The empty host keeps a path that starts with "//" a path.
		uri = "file://"
	}
	return uri + (&url.URL{Path: path}).EscapedPath() + "?" + options
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
