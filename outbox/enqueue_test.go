package outbox

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/carlos"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

type order struct{ OrderID int }

func noSend[T any](context.Context, Item[T]) error { return nil }

func count(t *testing.T, database *db.DB) int {
	t.Helper()
	var rows int
	err := database.Reader().QueryRow(
		`SELECT count(*) FROM rastrillo_outbox`).Scan(&rows)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func enqueue(
	t *testing.T, box *Box, queue *Queue[order], key string, payload order,
	options ...Option,
) (bool, error) {
	t.Helper()
	var created bool
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		var err error
		created, err = queue.Enqueue(tx, key, payload, options...)
		return err
	})
	return created, err
}

func TestEnqueueWritesQueuedRow(t *testing.T) {
	box, database, clk := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	created, err := enqueue(t, box, queue, "o7", order{7}, Owner("u1"))
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	var state, owner, payload string
	var attempts int
	var due int64
	err = database.Reader().QueryRow(`SELECT state, attempts, owner,
		due_at, payload FROM rastrillo_outbox`).
		Scan(&state, &attempts, &owner, &due, &payload)
	if err != nil {
		t.Fatal(err)
	}
	if state != "queued" || attempts != 0 || owner != "u1" ||
		due != clk.Now().Unix() || payload != `{"OrderID":7}` {
		t.Fatalf("row = %q %d %q %d %q",
			state, attempts, owner, due, payload)
	}
}

func TestEnqueueSameKeyIsNoOp(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	if _, err := enqueue(t, box, queue, "o7", order{7}); err != nil {
		t.Fatal(err)
	}
	created, err := enqueue(t, box, queue, "o7", order{8})
	if err != nil || created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	var payload string
	err = database.Reader().QueryRow(
		`SELECT payload FROM rastrillo_outbox`).Scan(&payload)
	if err != nil || payload != `{"OrderID":7}` || count(t, database) != 1 {
		t.Fatalf("payload=%q err=%v", payload, err)
	}
}

func TestEnqueueRolledBackLeavesNoRow(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	boom := errors.New("boom")
	err := box.Transaction(context.Background(), func(tx *gorm.DB) error {
		if _, err := queue.Enqueue(tx, "o7", order{7}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || count(t, database) != 0 {
		t.Fatalf("err=%v rows=%d", err, count(t, database))
	}
}

func TestEnqueueAtSetsDue(t *testing.T) {
	box, database, clk := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	at := clk.Now().Add(2 * time.Hour)
	if _, err := enqueue(t, box, queue, "o7", order{7}, At(at)); err != nil {
		t.Fatal(err)
	}
	var due int64
	err := database.Reader().QueryRow(
		`SELECT due_at FROM rastrillo_outbox`).Scan(&due)
	if err != nil || due != clk.Now().Unix()+7200 {
		t.Fatalf("due=%d err=%v", due, err)
	}
}

func TestEnqueueRefusesBadInput(t *testing.T) {
	box, database, clk := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	chans := Register(box, Kind[struct{ C chan int }]{
		Name: "chans", Send: noSend[struct{ C chan int }]})
	tooFar := At(clk.Now().Add(carlos.MaxAhead + time.Hour))
	cases := map[string]func(tx *gorm.DB) error{
		"empty key": func(tx *gorm.DB) error {
			_, err := queue.Enqueue(tx, "", order{1})
			return err
		},
		"long key": func(tx *gorm.DB) error {
			_, err := queue.Enqueue(tx, strings.Repeat("k", 201), order{1})
			return err
		},
		"unencodable payload": func(tx *gorm.DB) error {
			_, err := chans.Enqueue(tx, "k", struct{ C chan int }{})
			return err
		},
		"at too far": func(tx *gorm.DB) error {
			_, err := queue.Enqueue(tx, "k", order{1}, tooFar)
			return err
		},
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			err := box.Transaction(context.Background(), fn)
			if err == nil {
				t.Fatal("no error")
			}
			if rows := count(t, database); rows != 0 {
				t.Fatalf("%d rows", rows)
			}
		})
	}
}

func TestRegisterPanics(t *testing.T) {
	box, _, _ := newBox(t)
	Register(box, Kind[order]{Name: "dup", Send: noSend[order]})
	cases := map[string]Kind[order]{
		"duplicate": {Name: "dup", Send: noSend[order]},
		"bad name":  {Name: "Bad Name", Send: noSend[order]},
		"empty":     {Send: noSend[order]},
		"nil send":  {Name: "nosend"},
	}
	for name, kind := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("no panic")
				}
			}()
			Register(box, kind)
		})
	}
}

func TestRegisterDefaults(t *testing.T) {
	box, _, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "plain", Send: noSend[order]})
	wantWaits := Waits(time.Minute, 5*time.Minute, 30*time.Minute,
		2*time.Hour, 8*time.Hour)
	if !slices.Equal(queue.kind.Backoff, wantWaits) ||
		queue.kind.MaxAttempts != 6 || queue.kind.Timeout != time.Minute ||
		queue.kind.Uncertain != Hold {
		t.Fatalf("defaults = %+v", queue.kind)
	}
}

func TestNewRefusesMissingTable(t *testing.T) {
	at, ok := servertest.Address(t)
	if !ok {
		at = filepath.Join(t.TempDir(), "bare.db")
	}
	_, err := New(open(t, at), Config{})
	if err == nil || !strings.Contains(err.Error(), "rastrillo_outbox") {
		t.Fatalf("err = %v", err)
	}
}
