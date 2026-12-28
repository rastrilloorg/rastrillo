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
	// rastrillo generate starts the app too, with nothing to copy.
	// rastrillo dev may run without a bucket.
	if os.Getenv(tmpl.CaptureEnv) != "" ||
		bucket == "" && os.Getenv(tmpl.DevEnv) == "1" {
		return func() error { return nil }, nil
	}
	// Starting anyway would make an empty database on a new machine, and
	// an existing database is never restored.
	if bucket == "" {
		return nil, errors.New("no bucket is set for the database")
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
	if err := checkNew(database); err != nil {
		return nil, err
	}
	store := litestream.NewStore([]*litestream.DB{database},
		litestream.DefaultCompactionLevels)
	store.Logger = logger
	database.SetLogger(logger) // NewStore replaced it.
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
	// Store.Close can outlast ctx when the bucket does not answer.
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("copy the last writes: %w", ctx.Err())
	}
}

// checkFile refuses a path that SQLite and Litestream read as different
// files, an empty file, which Litestream would not restore over, and a
// -wal that a restored database would wrongly take over.
func checkFile(path string) error {
	if path == ":memory:" || strings.HasPrefix(path, "file:") ||
		strings.Contains(path, "?") {
		return fmt.Errorf("%q is not a plain file path", path)
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is a link or a directory, not a file", path)
	}
	if err == nil && info.Size() == 0 {
		return fmt.Errorf("%s is empty, which stops a restore: delete it, "+
			"then start again", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err = os.Lstat(path + "-wal")
	if err == nil {
		return fmt.Errorf("%s is missing but %s-wal is there: move the "+
			"-wal file somewhere safe, then start again", path, path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// checkNew refuses to start with a new database while the bucket has a
// backup. Litestream reports one it cannot restore as no backup at all.
func checkNew(database *litestream.DB) error {
	_, err := os.Stat(database.Path())
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for level := range litestream.SnapshotLevel + 1 {
		file, err := database.Replica.MaxLTXFileInfo(
			context.Background(), level)
		if err != nil {
			return err
		}
		if file.MaxTXID != 0 {
			return errors.New("the bucket has a backup that cannot be " +
				"restored; use another place in the bucket to start again")
		}
	}
	return nil
}
