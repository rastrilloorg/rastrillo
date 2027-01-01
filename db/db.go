// Package db opens the application's SQLite database the way a CARLOS
// app needs it, exposed as one *gorm.DB.
//
// One file, two pools: writes go through a pool capped at one
// connection (SQLite allows one writer; queueing in the pool beats
// SQLITE_BUSY at the call site), reads through a pool of several (WAL
// supports many readers, and serialising them behind one connection
// turns an open *sql.Rows plus any second query into a silent
// deadlock). gorm.io/plugin/dbresolver routes each statement, so app
// code never picks a pool.
//
// A transaction begun through the write pool's API takes SQLite's write
// lock as it begins (walopen.Writer), so it waits for another process that
// is writing. One begun with sql.TxOptions{ReadOnly: true} does not, and
// nor does BEGIN run as SQL.
//
// The DSN keeps OpenDB's hard-won pragma order: busy_timeout before
// journal_mode=WAL (the reverse crashes under concurrent open), its
// synchronous=NORMAL (with FULL, SQLite syncs the WAL after each
// commit, #234; an app can request it with DurableCommits, #261), plus
// foreign_keys(1). The
// eager Ping keeps hibernation replication happy: the file exists on
// disk from boot.
package db

import (
	"database/sql"
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/plugin/dbresolver"

	"amadan.net/rastrillo/rastrillo/gormlite"
	"amadan.net/rastrillo/rastrillo/internal/capturemode"
	"amadan.net/rastrillo/rastrillo/internal/checkconfig"
	"amadan.net/rastrillo/rastrillo/internal/walopen"
)

// slogWriter adapts the app's *slog.Logger to GORM's logger.Writer.
// Everything GORM emits at the configured level (warnings, slow
// queries, real errors) lands in the app's own log stream instead of
// a second stdout format.
type slogWriter struct{ log *slog.Logger }

func (w slogWriter) Printf(format string, args ...any) {
	w.log.Warn(fmt.Sprintf(format, args...))
}

type DB struct {
	G *gorm.DB

	writer *sql.DB
	reader *sql.DB
}

// pragmas is the DSN every connection of both pools opens with, the
// synchronous level filled in; the package comment says why the first
// four are there and in that order.
//
// _time_format=sqlite: time.Time values are written as
// "2006-01-02 15:04:05.999999999-07:00" rather than the driver's
// default time.Time.String(), whose "-0700 MST" tail only parses
// back when the zone has a name. A time in a bare numeric zone — a
// mail Date header's "+0100", say — would otherwise be stored as
// "+0100 +0100" and every row carrying it would fail to scan.
// It is also the layout SQLite's own date functions read: julianday,
// date and strftime return NULL for the default, whose " +0000 UTC"
// tail (and, for a bare time.Now, " m=+1.5" monotonic reading) they
// do not parse, so an app's raw SQL doing date arithmetic silently
// got nothing back.
//
// _timezone=UTC: the driver converts every time.Time to UTC before
// writing it, and hands every one it reads back in UTC. NowFunc
// already stamped GORM's own columns in UTC, but a time an app
// assigns itself (a bare time.Now(), in the machine's zone) or
// parses (a Date header's "+0900") was stored in its own zone, and
// SQL comparing stored times as text (WHERE at < ?, ORDER BY at)
// only agrees with the instants while every row is in one zone.
const pragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(%s)&_pragma=foreign_keys(1)" +
	"&_time_format=sqlite&_timezone=UTC"

// An Option changes how Open opens the database.
type Option func(*settings)

type settings struct {
	synchronous string
}

// DurableCommits makes SQLite sync the WAL after every commit. In WAL
// mode, this helps preserve recent commits through a power loss or
// operating system crash. With the default NORMAL setting, an app crash
// does not lose committed data, but a power loss or operating system
// crash can lose recent commits without corrupting the database. In
// #234's benchmark, the extra sync reduced the write rate from about
// 5,700 to about 182 toggles per second.
func DurableCommits() Option {
	return func(chosen *settings) { chosen.synchronous = "FULL" }
}

// synchronous is the level the options choose, NORMAL unless one says
// otherwise.
func synchronous(options []Option) string {
	chosen := settings{synchronous: "NORMAL"}
	for _, option := range options {
		option(&chosen)
	}
	return chosen.synchronous
}

func Open(path string, log *slog.Logger, options ...Option) (*DB, error) {
	checkconfig.Guard("db.Open")
	path = capturemode.DBPath(path)
	if log == nil {
		log = slog.Default()
	}
	dsn := walopen.DSN(path, fmt.Sprintf(pragmas, synchronous(options)), log)

	w, err := openWriter(dsn, path)
	if err != nil {
		return nil, err
	}

	r, err := sql.Open("sqlite", dsn)
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(max(runtime.NumCPU(), 4))
	if err := walopen.Ping(r); err != nil {
		w.Close()
		r.Close()
		return nil, fmt.Errorf("rastrillo/db: ping reader %s: %w", path, err)
	}

	// IgnoreRecordNotFoundError: a scoped by-ID miss (the 404-not-403
	// contract) surfaces as ErrRecordNotFound on every not-yours URL —
	// routine control flow, not an error worth a log line per hit.
	gl := logger.New(slogWriter{log}, logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
	})
	// TranslateError turns the driver's constraint errors into GORM's
	// portable sentinels — errors.Is(err, gorm.ErrDuplicatedKey) is
	// the idiom every GORM app (and every model that has seen one)
	// writes, and without this flag GORM never calls the dialector's
	// Translate at all.
	g, err := gorm.Open(gormlite.Dialector{Conn: w}, &gorm.Config{
		Logger:         gl,
		NowFunc:        func() time.Time { return time.Now().UTC() },
		TranslateError: true,
	})
	if err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	if err := g.Use(dbresolver.Register(dbresolver.Config{
		Replicas: []gorm.Dialector{gormlite.Dialector{Conn: r}},
	})); err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	return &DB{G: g, writer: w, reader: r}, nil
}

// openWriter opens the write pool, and makes the file if there is none.
func openWriter(dsn, path string) (*sql.DB, error) {
	if err := walopen.Create(dsn); err != nil {
		return nil, fmt.Errorf("rastrillo/db: create the database: %w", err)
	}
	writer, err := sql.Open("sqlite", walopen.Writer(dsn))
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	if err := pingUTF8(writer, path); err != nil {
		writer.Close()
		return nil, err
	}
	return writer, nil
}

// pingUTF8 reaches the database and refuses one that stores text as
// UTF-16. SQLite compares text by the encoding's bytes, and the event
// log's stream prefixes are byte ranges that hold only their own
// streams in UTF-8; in UTF-16 they hold other owners' streams too.
func pingUTF8(writer *sql.DB, path string) error {
	if err := walopen.Ping(writer); err != nil {
		return fmt.Errorf("rastrillo/db: ping %s: %w", path, err)
	}
	var encoding string
	err := writer.QueryRow(`PRAGMA encoding`).Scan(&encoding)
	if err != nil {
		return fmt.Errorf("rastrillo/db: read %s's encoding: %w", path, err)
	}
	if encoding != "UTF-8" {
		return fmt.Errorf("rastrillo/db: %q stores text as %s, and "+
			"Rastrillo needs UTF-8. Keep the file and do not convert it "+
			"with .dump or .recover, which cut text at a NUL; see "+
			"https://rastrillo.org/docs/reference/db#a-utf-16-database",
			path, encoding)
	}
	return nil
}

// Writer is the write pool: one connection, because SQLite allows one
// writer. migrate.Apply needs it directly rather than through the
// resolver, because it pins a single connection for the whole run —
// PRAGMA foreign_keys is per-connection and a table rebuild must
// toggle it outside the transaction.
func (d *DB) Writer() *sql.DB { return d.writer }

// Reader is the read pool, for packages that take a raw *sql.DB and
// only read (sessions.Config.Reader). Never write through it: only the
// writer pool is serialised. On one core it sped reads but slowed
// writes under heavy mixed load (#241), so nothing passes it by default.
func (pools *DB) Reader() *sql.DB { return pools.reader }

func (d *DB) Close() error {
	rerr := d.reader.Close()
	if werr := d.writer.Close(); werr != nil {
		return werr
	}
	return rerr
}
