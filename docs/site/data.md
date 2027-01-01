# 🤖 Data

Your app keeps its data in one SQLite file. This page covers the default
way to reach it: GORM models, and the `*gorm.DB` that `db.Open` gives
you. An app can use plain `database/sql` instead, with `migrate.Pool`
and migrations written by hand; `SKILL.md` explains how to choose.
[Migrations](/docs/migrations) covers changing the schema afterwards,
and [Scoping](/docs/scoping) covers keeping one user's rows away from
another's.

If your data has to be in MySQL or Postgres, see [that page](/docs/reference/dialect).

## Models are plain GORM structs

No base type, no embedding, nothing to inherit:

```go
type User struct {
	ID           int64
	Email        string `gorm:"uniqueIndex"`
	PasswordHash string
}

type Note struct {
	ID        int64
	UserID    int64 `gorm:"index"`
	Title     string
	Body      string
	UpdatedAt time.Time
}
```

`UserID` is the owner column. It is an ordinary field with an ordinary
index. What makes it special is that every query on `Note` goes through
the owner filter — see [Scoping](/docs/scoping).

Models live in `internal/<app>/models.go`, and a `Models` slice beside
them is what `rastrillo migration generate` diffs against your
migrations.

## Opening the database

```go
d, err := db.Open("notes.db", logger)
if err != nil {
	return err
}
defer d.Close()
```

`d.G` is the `*gorm.DB` your handlers use. Everything else about
`db.Open` is the stuff that is easy to get subtly wrong, so it is worth
knowing what it did for you.

### One file, two pools

Writes go through a pool capped at one connection, because SQLite allows
one writer and queueing inside the pool beats getting `SQLITE_BUSY` at
the call site. Reads go through a pool of several, sized to the CPU
count with a floor of four. WAL supports many readers, and serialising
them behind a single connection turns an open `*sql.Rows` plus any
second query into a silent deadlock.

A transaction begun with `Transaction` or `BeginTx` takes the write lock
as it begins. If it only reads, run it
[on the read pool](/docs/reference/db#transactions).

`dbresolver` routes each statement to the right pool, so you never pick
one.

### The DSN

```text
?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)
```

`busy_timeout` is set before `journal_mode=WAL`. The other order crashes
under concurrent open. `synchronous` is `NORMAL`, so most commits skip
the extra sync to disk. With WAL, a power cut can undo recent commits
without corrupting the database. Foreign keys are on. `Open` also pings eagerly so
the file exists on disk from boot, which is what keeps hibernation
replication happy.

Foreign keys are off in a database that `Serve` opens from
`Options.DBPath`, or that you open with `rastrillo.OpenDB`. SQLite does
not check `REFERENCES` or run `ON DELETE CASCADE` there. This protects
your rows: with foreign keys on, an `Options.Migrations` entry that
drops and rebuilds a table would also delete the rows that cascade from
it. In a new app, use `db.Open` with [`migrate`](/docs/migrations),
which turns foreign keys off while it rebuilds a table.

To help preserve commits through a power loss, pass
`db.DurableCommits()`:

```go
database, err := db.Open(options.DBPath, logger, db.DurableCommits())
```

SQLite then syncs the WAL after every commit (`synchronous(FULL)`). With
the default `NORMAL` setting, an app crash does not lose committed data,
but a power loss or operating system crash can lose recent commits
without corrupting the database. In the v0.34.0 benchmark, the toggle
rate fell from about 5,700 per second with `NORMAL` to about 182 with
`FULL`. If `Serve` opens your database, set `Options.DurableCommits`
instead.

### Two settings worth knowing

GORM is opened with `TranslateError: true`, so driver constraint errors
become GORM's portable sentinels and `errors.Is(err,
gorm.ErrDuplicatedKey)` works. Without that flag GORM never calls the
dialector's `Translate` at all.

The logger ignores `ErrRecordNotFound`. A scoped by-id miss is the
ordinary 404 path and happens on every not-yours URL, so it is control
flow, not something worth a log line per hit.

Times are stored UTC.

## Getting a *sql.DB out

Some packages want `database/sql`. `sessions` is the first one you will
hit:

```go
writer, err := d.G.DB()
if err != nil {
	return err
}
sess, err := sessions.New(sessions.Config{DB: writer, Origin: origin, Logger: logger})
```

`d.Writer()` returns the same write pool directly, and it is the clearer
call when you specifically need the writer. `migrate.Apply` takes it
that way, because it pins one connection for a whole run:
`PRAGMA foreign_keys` is per-connection, and a table rebuild has to
toggle it outside the transaction.

`d.Reader()` returns the read pool. Leave it out of `sessions` unless a
mixed-load test on your instance shows it helps. On one core, under
heavy mixed load, it slows writes. Where it helps, pass it as `Reader`
for session lookups and listing.
Use it only for reads.

`d.Close()` closes both pools.

## Never import a second SQLite driver

```go
// Do not do this.
import _ "github.com/glebarez/sqlite"
import _ "gorm.io/driver/sqlite"
```

`glebarez/sqlite` registers the driver name `sqlite`, which
`modernc.org/sqlite` already registers. A binary containing both it and
`rastrillo/gormlite` panics at init, before any of your code runs, with
a duplicate-driver message that does not obviously point at either
import.

`gorm.io/driver/sqlite` is the cgo one, which defeats a pure-Go build.

You should not need to name a SQLite driver in your app at all.
`db.Open` wires [`gormlite`](/docs/reference/gormlite) over
`modernc.org/sqlite` for you.
