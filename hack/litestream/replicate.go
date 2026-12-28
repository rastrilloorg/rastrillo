package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/tmpl"
	"github.com/benbjohnson/litestream"
	_ "github.com/benbjohnson/litestream/s3"
)

// replicate restores the database at path from bucket if its file is
// missing, then copies each change there until stop is called.
func replicate(
	path, bucket string, logger *slog.Logger,
) (stop func() error, err error) {
	// rastrillo generate starts the app too, and there is nothing to copy.
	if bucket == "" || os.Getenv(tmpl.CaptureEnv) != "" {
		logger.Warn("the database is not being copied to a bucket")
		return func() error { return nil }, nil
	}
	if err := checkFile(path); err != nil {
		return nil, err
	}
	client, err := litestream.NewReplicaClientFromURL(bucket)
	if err != nil {
		return nil, err
	}
	database := litestream.NewDB(path)
	database.SetLogger(logger)
	database.Replica = litestream.NewReplicaWithClient(database, client)
	if err := database.EnsureExists(context.Background()); err != nil {
		return nil, err
	}
	store := litestream.NewStore([]*litestream.DB{database},
		litestream.DefaultCompactionLevels)
	store.Logger = logger
	if err := store.Open(context.Background()); err != nil {
		return nil, err
	}
	return func() error { return copyLast(database, store) }, nil
}

// copyLast copies the last writes and stops Litestream. Serve has already
// waited up to 10 seconds for open requests, so this takes 15 at most.
func copyLast(database *litestream.DB, store *litestream.Store) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- errors.Join(database.SyncAndWait(ctx), store.Close(ctx))
	}()
	// Close can wait past ctx for a bucket that does not answer.
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("copy the last writes: %w", ctx.Err())
	}
}

// checkFile refuses a path that SQLite and Litestream read as different
// files, and a -wal that a restored database would wrongly take over.
func checkFile(path string) error {
	if path == ":memory:" || strings.HasPrefix(path, "file:") ||
		strings.Contains(path, "?") {
		return fmt.Errorf("%q is not a plain file path", path)
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is a link or a directory, not a file", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(path + "-wal"); err == nil {
		return fmt.Errorf("%s is missing but %s-wal is there: move the "+
			"-wal file somewhere safe, then start again", path, path)
	}
	return nil
}
