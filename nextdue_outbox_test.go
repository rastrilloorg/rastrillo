package rastrillo_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/outbox"
)

// servedBox opens a migrated database with an outbox on a Background
// group, as an app wires them for Serve.
func servedBox(t *testing.T) (*outbox.Box, *db.DB, *background.Group) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	_, err = migrate.Apply(context.Background(), database, outbox.Schema)
	if err != nil {
		t.Fatal(err)
	}
	group := new(background.Group)
	t.Cleanup(group.Stop)
	box, err := outbox.New(database, outbox.Config{Background: group})
	if err != nil {
		t.Fatal(err)
	}
	return box, database, group
}

func lastPush(t *testing.T, pushes <-chan time.Time) time.Time {
	t.Helper()
	var last time.Time
	for {
		select {
		case next := <-pushes:
			last = next
		default:
			return last
		}
	}
}

// A send still running when shutdown begins settles after it, and the
// platform must be told what it left behind, here a retry an hour out,
// not the lease it held while running.
func TestServePushesSettledNextDueAtShutdown(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	pushes := rastrillo.FakePush(t, nil)
	box, database, group := servedBox(t)
	begun, release := make(chan struct{}), make(chan struct{})
	hooks := outbox.Register(box, outbox.Kind[string]{
		Name: "hook",
		Send: func(context.Context, outbox.Item[string]) error {
			close(begun)
			<-release
			return errors.New("the receiver is down")
		},
		Backoff: outbox.Waits(time.Hour),
	})
	if err := box.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	stop := rastrillo.ServePushing(t, rastrillo.Options{
		NextDue: box.NextDue, NextDueChanged: box.Changed(),
		Background: group,
	})
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		_, err := hooks.Enqueue(tx, "h1", "payload")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	<-begun
	go func() {
		<-group.Done()
		close(release)
	}()
	stop()

	var due int64
	err = database.Reader().QueryRow(`SELECT due_at FROM rastrillo_outbox
		WHERE state = 'queued'`).Scan(&due)
	if err != nil {
		t.Fatalf("the send did not settle as a retry: %v", err)
	}
	if got := lastPush(t, pushes); !got.Equal(time.Unix(due, 0)) {
		t.Fatalf("last push %v, want the retry's due time %v",
			got, time.Unix(due, 0))
	}
}

// Work committed while the instance runs must reach the platform before
// its send ends: a crash during a long send would otherwise leave the
// platform believing nothing is due.
func TestServePushesWorkWhileItSends(t *testing.T) {
	t.Setenv("CARLOS_CONTROL_SOCKET", "/nonexistent/control.sock")
	pushes := rastrillo.FakePush(t, nil)
	box, _, group := servedBox(t)
	begun, release := make(chan struct{}), make(chan struct{})
	hooks := outbox.Register(box, outbox.Kind[string]{
		Name: "hook",
		Send: func(context.Context, outbox.Item[string]) error {
			close(begun)
			<-release
			return nil
		},
	})
	if err := box.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	stop := rastrillo.ServePushing(t, rastrillo.Options{
		NextDue: box.NextDue, NextDueChanged: box.Changed(),
		Background: group,
	})
	releaseSend := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseSend)
	select {
	case first := <-pushes:
		if !first.IsZero() {
			t.Fatalf("first push %v, want zero for an empty outbox", first)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no first push")
	}
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		_, err := hooks.Enqueue(tx, "h1", "payload")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	<-begun
	select {
	case next := <-pushes:
		if next.IsZero() {
			t.Fatal("pushed zero while a send was running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing pushed while the send was running")
	}
	releaseSend()
	stop()
}
