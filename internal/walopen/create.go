package walopen

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// maxLinks is how many symbolic links Linux follows in one path.
const maxLinks = 40

// creating holds other opens of this process back while a new file is open
// here. Closing a file drops every lock the process has on it, SQLite's
// among them.
var creating sync.Mutex

// Create makes the database file that dsn, from DSN, names, empty and
// readable by its owner only. SQLite makes a new file readable by everyone
// on the machine, and gives a -wal and a -shm the mode of their database.
// A file that is there already is not opened, for the reason at creating,
// and keeps its mode.
func Create(dsn string) error {
	path := newFile(dsn)
	if path == "" {
		return nil
	}
	creating.Lock()
	defer creating.Unlock()
	for range maxLinks {
		file, err := os.OpenFile(path,
			os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return file.Close()
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		// A link whose target is missing exists too, and SQLite would
		// make the target.
		target, err := os.Readlink(path)
		if err != nil {
			return nil
		}
		if !filepath.IsAbs(target) {
			target = filepath.Dir(path) + "/" + target
		}
		path = target
	}
	return nil
}

// newFile is the file SQLite would make for dsn, or "" where it makes none:
// for a database in memory, and for a file: URI that says so with its mode,
// or that names another host, or hands the name to something other than the
// file system.
func newFile(dsn string) string {
	path, _, _ := strings.Cut(dsn, "?")
	if uri, found := strings.CutPrefix(dsn, "file:"); found {
		uri, _, _ = strings.Cut(uri, "#")
		uri, options, _ := strings.Cut(uri, "?")
		query, err := url.ParseQuery(options)
		mode, system := query.Get("mode"), query.Get("vfs")
		if err != nil || mode != "" && mode != "rwc" ||
			system != "" && !strings.HasPrefix(system, "unix") {
			return ""
		}
		if after, found := strings.CutPrefix(uri, "//"); found {
			host, _, _ := strings.Cut(after, "/")
			if host != "" && host != "localhost" {
				return ""
			}
			uri = after[len(host):]
		}
		path = decode(uri)
	}
	if path == ":memory:" {
		return ""
	}
	return path
}

var escape = regexp.MustCompile("%[0-9A-Fa-f]{2}")

// decode reads the name in a file: URI as SQLite does, which keeps a "%"
// that begins no escape, where url.PathUnescape refuses the whole name. At
// a zero byte the name ends.
func decode(name string) string {
	decoded := escape.ReplaceAllStringFunc(name, func(hex string) string {
		code, _ := strconv.ParseUint(hex[1:], 16, 8)
		return string([]byte{byte(code)})
	})
	decoded, _, _ = strings.Cut(decoded, "\x00")
	return decoded
}
