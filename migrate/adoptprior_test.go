package migrate

import (
	"context"
	"errors"
	"testing"
)

// A boot whose deadline passes while adoption replays the set must
// report the deadline, so the caller can retry, and never the schema
// mismatch whose advice is to repair a database that may be fine.
func TestACancelledAdoptionReportsTheContext(t *testing.T) {
	migrations := []Migration{
		{ID: "notes/0001_init", SQL: `CREATE TABLE notes (body TEXT);`},
		{ID: "notes/0002_shade", PostAdoption: true,
			SQL: `ALTER TABLE notes ADD COLUMN shade TEXT;`},
	}
	database, err := Replay(context.Background(), migrations[:1])
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	live, err := Read(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	matched, err := adoptedBefore(ctx, live, migrations)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("adoptedBefore = %v, %v; want context.Canceled", matched,
			err)
	}
}
