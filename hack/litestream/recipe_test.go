package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/tmpl"
	_ "github.com/benbjohnson/litestream/file"
)

const rows = 50

func write(database *db.DB) error {
	if _, err := database.Writer().Exec(
		"CREATE TABLE notes (body TEXT)"); err != nil {
		return err
	}
	for range rows {
		if _, err := database.Writer().Exec(
			"INSERT INTO notes VALUES ('kept')"); err != nil {
			return err
		}
	}
	return nil
}

func quiet(path string) rastrillo.Options {
	return rastrillo.Options{DBPath: path,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// The app stops with an error at once after its last write. Litestream
// first looks at the file after a second, so unless the machine is very
// slow, only the final flush can have copied the rows.
func TestAnAppThatStopsOnAnErrorIsRestoredWhole(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	stopped := errors.New("the drain ran out")
	err := serve(quiet(filepath.Join(t.TempDir(), "notes.db")),
		func(database *db.DB) error {
			return errors.Join(write(database), stopped)
		})
	if err == nil || err.Error() != stopped.Error() {
		t.Fatalf("serve = %v, want only %q", err, stopped)
	}
	if count := restored(t); count != rows {
		t.Errorf("restored %d rows, want %d", count, rows)
	}
}

func TestCaptureModeCopiesNothing(t *testing.T) {
	bucket := t.TempDir()
	t.Setenv("NOTES_REPLICA_URL", "file://"+bucket)
	t.Chdir(t.TempDir())
	t.Setenv(tmpl.CaptureEnv, "capture.json")
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := serve(quiet(path), write); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stat %s: %v, want the configured path untouched", path, err)
	}
	copied, err := os.ReadDir(bucket)
	if err != nil || len(copied) != 0 {
		t.Errorf("the bucket has %v, %v; want nothing", copied, err)
	}
}

func TestAPathLitestreamReadsDifferentlyIsRefused(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	t.Chdir(t.TempDir())
	for _, path := range []string{
		":memory:", "file:notes.db", "notes.db?mode=rwc",
	} {
		if err := serve(quiet(path), write); err == nil {
			t.Errorf("%s was opened, want it refused", path)
		}
	}
	left, err := os.ReadDir(".")
	if err != nil || len(left) != 0 {
		t.Errorf("left %v, %v; want no file", left, err)
	}
}

// A new machine whose variable is missing would make an empty database,
// and setting the variable later would not restore over it.
func TestAMissingBucketIsRefusedOutsideDev(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "")
	path := filepath.Join(t.TempDir(), "notes.db")
	for _, dev := range []string{"", "0", "false"} {
		t.Setenv(tmpl.DevEnv, dev)
		if err := serve(quiet(path), write); err == nil {
			t.Errorf("RASTRILLO_DEV=%q: want the missing bucket refused", dev)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stat: %v, want no database made", err)
	}
	t.Setenv(tmpl.DevEnv, "1")
	if err := serve(quiet(path), write); err != nil {
		t.Errorf("under rastrillo dev: %v", err)
	}
}

// A bucket rule that deletes old files leaves a backup with no beginning.
func TestABackupThatCannotBeRestoredIsNotTakenForNone(t *testing.T) {
	bucket := t.TempDir()
	t.Setenv("NOTES_REPLICA_URL", "file://"+bucket)
	first := filepath.Join(t.TempDir(), "notes.db")
	if err := serve(quiet(first), write); err != nil {
		t.Fatal(err)
	}
	if err := serve(quiet(first), func(database *db.DB) error {
		_, err := database.Writer().Exec("INSERT INTO notes VALUES ('new')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	removed, kept := 0, 0
	if err := filepath.WalkDir(bucket, func(
		path string, entry os.DirEntry, err error,
	) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if strings.HasPrefix(entry.Name(), "0000000000000001-") {
			removed++
			return os.Remove(path)
		}
		kept++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if removed == 0 || kept == 0 {
		t.Fatalf("removed %d files and kept %d, want some of each",
			removed, kept)
	}
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := serve(quiet(path), write); err == nil {
		t.Error("the app started with a new database beside a backup")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stat: %v, want no database made", err)
	}
}

// SQLite would keep the linked file's -wal beside the target, where
// Litestream does not look.
func TestALinkedDatabaseIsRefused(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := os.Symlink("data.db", path); err != nil {
		t.Fatal(err)
	}
	if err := serve(quiet(path), write); err == nil {
		t.Error("a linked database was opened, want it refused")
	}
}

// Litestream restores over no file that exists, not even an empty one.
func TestAnEmptyFileIsRefused(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := serve(quiet(path), write); err == nil {
		t.Error("an empty file was opened, want it refused")
	}
}

// SQLite would play a -wal left by a lost database into the restored one.
func TestALeftoverWALIsRefusedAndKept(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := os.WriteFile(path+"-wal", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := serve(quiet(path), write); err == nil {
		t.Error("serve = nil, want the leftover -wal refused")
	}
	if read(t, path+"-wal") != "old" {
		t.Error("the leftover -wal was changed")
	}
}

// Someone who deletes the database to try a restore leaves
// Litestream's own directory beside it. What the app writes next must
// still reach the bucket.
func TestARestoreBesideOldMetadataStillCopies(t *testing.T) {
	t.Setenv("NOTES_REPLICA_URL", "file://"+t.TempDir())
	path := filepath.Join(t.TempDir(), "notes.db")
	if err := serve(quiet(path), write); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, path + "-wal"} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := serve(quiet(path), func(database *db.DB) error {
		_, err := database.Writer().Exec("INSERT INTO notes VALUES ('new')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if count := restored(t); count != rows+1 {
		t.Errorf("restored %d rows, want %d", count, rows+1)
	}
}

// restored starts the app where it has no database and counts its rows.
func restored(t *testing.T) (count int) {
	t.Helper()
	if err := serve(quiet(filepath.Join(t.TempDir(), "notes.db")),
		func(database *db.DB) error {
			return database.Reader().QueryRow(
				"SELECT count(*) FROM notes").Scan(&count)
		}); err != nil {
		t.Fatal(err)
	}
	return count
}

// A host kills an app that takes too long to stop, so a bucket that
// never answers must not hold it, and the app has to say that the flush
// failed.
func TestAFlushThatHangsIsReportedInTime(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	broken := httptest.NewServer(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			asked.Add(1)
			<-release
		}))
	defer broken.Close()
	defer close(release)
	t.Setenv("AWS_ACCESS_KEY_ID", "key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("NOTES_REPLICA_URL", "s3://notes/db?region=us-east-1&"+
		"forcePathStyle=true&endpoint="+broken.URL)
	path := filepath.Join(t.TempDir(), "notes.db")
	existing, err := db.Open(path, quiet(path).Logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := existing.Close(); err != nil {
		t.Fatal(err)
	}
	var written error
	started := time.Now()
	err = serve(quiet(path), func(database *db.DB) error {
		written = write(database)
		return nil
	})
	if written != nil || asked.Load() == 0 {
		t.Fatalf("wrote with %v and asked the bucket %d times",
			written, asked.Load())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("serve = %v, want the flush's deadline", err)
	}
	if took := time.Since(started); took > 20*time.Second {
		t.Errorf("stopping took %s, want 15 seconds at most", took)
	}
}

// The page's code is what these tests ran, or a reader copies something
// nobody tried.
func TestThePageShowsThisCode(t *testing.T) {
	page := read(t, "../../docs/site/hosting-elsewhere.md")
	_, section, found := strings.Cut(page,
		"\n## Litestream inside your app\n")
	if !found {
		t.Fatal("the page has no `## Litestream inside your app`")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	blocks := strings.Split(section, "```go\n")
	if len(blocks) != 4 {
		t.Fatalf("the section has %d Go blocks, want replicate.go, its "+
			"call and the close", len(blocks)-1)
	}
	file, _, _ := strings.Cut(blocks[1], "```")
	if file != read(t, "replicate.go") {
		t.Error("the page's replicate.go differs from replicate.go here")
	}
	// The page exits where the program returns, so only the calls match.
	call, _, _ := strings.Cut(blocks[2], "\texitOnError(")
	last, _, _ := strings.Cut(blocks[3], "```")
	_, version, _ := strings.Cut(read(t, "go.mod"),
		"github.com/benbjohnson/litestream ")
	version, _, _ = strings.Cut(version, "\n")
	get := "go get github.com/benbjohnson/litestream/s3@" + version + "\n"
	if !strings.Contains(section, get) {
		t.Errorf("the page does not say %s", get)
	}
	program := read(t, "main.go")
	if !strings.Contains(program, call) || !strings.Contains(program, last) {
		t.Errorf("main.go does not have the page's calls:\n%s\n%s",
			call, last)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}
