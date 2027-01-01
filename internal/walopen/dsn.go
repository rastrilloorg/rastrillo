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

// Writer is dsn, from DSN, for a pool that writes: each transaction begun
// with Begin or BeginTx takes the write lock as it begins, unless
// sql.TxOptions says it only reads. The driver does not touch BEGIN run as
// SQL. SQLite's default is to take it at the first
// write, and once a transaction has read, SQLite refuses that at once if
// another process has the lock, whatever the busy timeout. Taken first, it
// is waited for. A pool that only reads must not have this, or its
// transactions would queue behind every write.
//
// It comes last because the driver takes the first _txlock, so that one in
// the app's own path still counts.
func Writer(dsn string) string { return dsn + "&_txlock=immediate" }

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
