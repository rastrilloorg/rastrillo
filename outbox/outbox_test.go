package outbox

import (
	"os"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/dbtest"
)

var template = dbtest.FromSet(Schema)

func TestMain(main *testing.M) {
	code := main.Run()
	template.Remove()
	os.Exit(code)
}

// clock is a fake time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (clk *clock) Now() time.Time {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	return clk.now
}

func (clk *clock) Advance(step time.Duration) {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	clk.now = clk.now.Add(step)
}

// newBox returns a Box over a fresh migrated database and its clock.
func newBox(t *testing.T) (*Box, *db.DB, *clock) {
	t.Helper()
	database, err := db.Open(template.Path(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	clk := &clock{now: time.Unix(1700000000, 0)}
	box, err := New(database, Config{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return box, database, clk
}
