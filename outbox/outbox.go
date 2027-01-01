// Package outbox sends things that must leave the app, such as mail,
// once and durably: a row is written with the change that needs it and
// a drain delivers it later.
package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/dialect"

	"gorm.io/gorm"
)

// Config tunes a Box. The zero value is usable except for Start, which
// needs Background.
type Config struct {
	// Now is the clock; nil is time.Now. Where several machines share a
	// database, their clocks must agree to within five seconds: each goes by
	// its own, and one that is ahead takes a slow send for one that stopped.
	Now func() time.Time
	// Logger receives the drain's diagnostics; nil is slog.Default().
	Logger *slog.Logger
	// Background runs the drain, so shutdown can stop it before the
	// database closes. Start requires it.
	Background *background.Group
}

// Box is the outbox of one app database.
type Box struct {
	database *db.DB
	on       dialect.Dialect
	// table is the outbox's whole name on a server, for a transaction that
	// looks for tables elsewhere.
	table string
	// texts has the statements on SQLite by what they are written as.
	texts  sync.Map
	now    func() time.Time
	logger *slog.Logger
	group  *background.Group

	mu    sync.Mutex
	kinds map[string]*handler
	// sending holds the ids this process has claimed and not yet
	// settled, so its own recovery leaves them alone.
	sending  map[int64]bool
	paused   map[string]time.Time
	reported map[string]bool

	// started is Start's context; nil until then, so a kick before Start
	// is left to its boot pass.
	started context.Context
	// running and kicked keep passes single-flight: a kick during a pass
	// asks for one more pass after it.
	running, kicked bool
	timer           *background.Timer
	lastDue         time.Time
	// stale is set when Changed was signalled without reading NextDue,
	// so the next signal fires whatever lastDue says.
	stale   bool
	changed chan struct{}
	// created counts the rows Enqueue has written, for Transaction to
	// see whether its fn enqueued.
	created atomic.Int64
}

// New returns a Box over database. It fails when rastrillo_outbox is
// missing, which means the app did not merge [Schema] into its boot set.
func New(database *db.DB, cfg Config) (*Box, error) {
	on, err := dialect.Of(database.Writer())
	if err != nil {
		return nil, fmt.Errorf("outbox: %w", err)
	}
	var found int
	err = database.Reader().QueryRow(tableThere[on]).Scan(&found)
	if err != nil {
		return nil, fmt.Errorf("outbox: check schema: %w", err)
	}
	if found == 0 {
		return nil, fmt.Errorf("outbox: table rastrillo_outbox is " +
			"missing; merge outbox.Schema into the app's migrations")
	}
	box := &Box{
		database: database,
		on:       on,
		now:      cfg.Now,
		logger:   cfg.Logger,
		group:    cfg.Background,
		kinds:    map[string]*handler{},
		sending:  map[int64]bool{},
		paused:   map[string]time.Time{},
		reported: map[string]bool{},
		changed:  make(chan struct{}, 1),
	}
	if box.table, err = ownTable(database, on); err != nil {
		return nil, fmt.Errorf("outbox: check schema: %w", err)
	}
	if box.now == nil {
		box.now = time.Now
	}
	if box.logger == nil {
		box.logger = slog.Default()
	}
	return box, nil
}

// Transaction runs fn in a database transaction and, once it commits,
// kicks the drain so what fn enqueued goes out without waiting for the
// next pass. If fn enqueued, it also signals Changed, which, when wired
// to the platform, can prompt a wake update before any send of it ends.
// Enqueue through the tx it hands you. It runs fn once: see EnqueueTx for
// an error that is worth another try.
//
// On SQLite, if fn starts a transaction inside tx with a context that ends
// sooner, return its error. GORM undoes the inner one with that same context,
// and if it has ended, cannot, and does not say so.
func (box *Box) Transaction(
	ctx context.Context, fn func(tx *gorm.DB) error,
) error {
	before := box.created.Load()
	if err := box.inTransaction(ctx, fn); err != nil {
		return err
	}
	// The count is on the Box, not the tx, so it survives fn swapping
	// the tx's context. A concurrent transaction's enqueue, or one that
	// rolled back, can add a signal this commit did not earn; the pusher
	// skips a value it already sent, so that costs nothing.
	if box.created.Load() != before {
		box.notify()
	}
	// Kicking unconditionally is cheap and avoids tracking on the tx
	// whether fn enqueued anything.
	box.Kick()
	return nil
}
