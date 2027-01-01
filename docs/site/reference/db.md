# 🤖 db

`amadan.net/rastrillo/rastrillo/db`

Opens your SQLite database the way a CARLOS app needs it, as one
`*gorm.DB`. It is a small package, and almost all its value is in what
`Open` gets right. [Data](/docs/data) is the guide.

For [MySQL or Postgres](/docs/reference/dialect), open with `db/mysqldb` or `db/postgresdb`. Both return the same `*DB`.

## Open

```go
func Open(path string, log *slog.Logger, options ...Option) (*DB, error)
```

Opens one file as two pools and returns a handle wrapping both. A nil
logger defaults to `slog.Default()`. The only option is
[`DurableCommits`](#durablecommits).

What it sets for you, and why each one is there:

- **DSN pragma order.** `busy_timeout` before `journal_mode=WAL`; the
  other order crashes under concurrent open. `foreign_keys(1)` is on.
- **`synchronous(NORMAL)`.** In WAL mode, most commits skip the extra
  sync to disk, which can make writes faster. With WAL, a power cut can
  undo recent commits without corrupting the database.
  `DurableCommits()` switches the `synchronous` setting to `FULL`.
- **One writer connection.** SQLite allows one writer, and queueing
  inside the pool beats getting `SQLITE_BUSY` at the call site.
- **The write lock first.** A transaction begun with
  `Transaction`, `Begin` or `BeginTx` takes SQLite's write lock as it
  begins, so one that reads and then writes waits up to 5 seconds
  while another process, such as Litestream, is writing. See
  [Transactions](#transactions).
- **Several reader connections** — `runtime.NumCPU()`, floor of four.
  WAL supports many readers, and serialising them behind one connection
  turns an open `*sql.Rows` plus any second query into a silent
  deadlock.
- **`dbresolver` routing**, so your code never picks a pool.
- **A private file.** A new database file, its `-wal` and its `-shm` can
  be read and written by the app's user only (mode 0600). A file that is
  already there keeps its mode. A backup that runs as another user needs
  [access through a group](/docs/hosting-elsewhere#a-plain-server).
- **An eager ping** on both pools, so the file exists on disk from boot.
  That keeps hibernation replication happy.
- **`TranslateError: true`**, so `errors.Is(err, gorm.ErrDuplicatedKey)`
  works. Without the flag GORM never calls the dialector's `Translate`.
- **UTC times.**
- **A GORM logger writing into your `*slog.Logger`**, at warn level, with
  a 200ms slow-query threshold and `ErrRecordNotFound` ignored — a
  scoped by-id miss is the ordinary 404 path and happens on every
  not-yours URL.
- **UTF-8 text.** `Open` refuses a file that stores text as UTF-16.
  See [A UTF-16 database](#a-utf-16-database).

### Transactions

This section is about transactions begun with GORM's `Transaction` or
`Begin`, or with `database/sql`'s `BeginTx` or `Begin`. Running `BEGIN`
as SQL works as it always has, on a connection from `Open` too: it does
not ask for the write lock until the first write. If such a transaction
will write, run `BEGIN IMMEDIATE` instead.

If another process holds the write lock for more than 5 seconds, the
transaction fails with "database is locked" as it begins, before any of
its code has run. It is safe to run it again.

A transaction that only reads takes the lock too, because SQLite cannot
know that no write will follow. Run it on the read pool, where it waits
for nobody:

```go
d.G.Clauses(dbresolver.Read).Transaction(func(tx *gorm.DB) error {
	// Only read here.
	return nil
})
```

With `database/sql`, use `d.Reader().BeginTx`, or pass
`&sql.TxOptions{ReadOnly: true}` to a transaction on `d.Writer()`.

To go back to SQLite's own behaviour, open the database with the path
`file:app.db?_txlock=deferred`.

### A UTF-16 database

`Open` has always created databases as UTF-8, SQLite's default, so a
UTF-16 file was made by something else. `Open` refuses it: the event log
finds a stream's events by a range of bytes, and that range holds only
that stream's events in UTF-8.

Do not convert the file with the sqlite3 shell's `.dump` or `.recover`.
Both cut text at its first NUL character, in any column, so the copy
can differ from the original without saying so. Keep the file as it is
and [open an issue](https://amadan.net/rastrillo/rastrillo) that says
what made it, so a copier that keeps every byte can be added if anyone
needs one.

## DurableCommits

```go
func DurableCommits() Option
```

Opens both pools with `synchronous(FULL)` instead of `NORMAL`. SQLite
syncs the WAL after every commit, helping preserve recent commits
through a power loss or operating system crash. With `NORMAL`, an app
crash does not lose committed data, but a power loss or operating system
crash can lose recent commits without corrupting the database. In the
v0.34.0 benchmark, the toggle rate fell from about 5,700 per second to
about 182. Use this option when preserving recent commits through a
machine crash matters more than write speed.

## DB

```go
type DB struct {
	G *gorm.DB
}
```

`G` is the handle your models and handlers use. `Writer` and `Reader`
return the two `*sql.DB` pools behind it.

## DB.Writer

```go
func (d *DB) Writer() *sql.DB
```

The write pool — one connection. `migrate.Apply` takes it directly
rather than through the resolver, because it pins a single connection
for a whole run: `PRAGMA foreign_keys` is per-connection state, and
SQLite's twelve-step table rebuild has to toggle it outside the
transaction.

`d.G.DB()` gets you the same pool through GORM, and is what most code
uses when handing a `*sql.DB` to a `database/sql` package like
[`sessions`](/docs/reference/sessions).

## DB.Reader

```go
func (pools *DB) Reader() *sql.DB
```

The read pool has several connections, so reads can run while a write
is in progress. Pass it as `Reader` to
[`sessions`](/docs/reference/sessions) or
[`auth`](/docs/reference/auth) only if a mixed-load test on your
instance shows it helps. On one core, under heavy mixed load, it slows
writes.
Only read through it. Writes go through `Writer`, which keeps them to
one connection.

## DB.Exclusive

```go
func (d *DB) Exclusive(ctx context.Context, name string, fn func(tx *gorm.DB) error) error
```

Runs `fn` in a transaction that no other `Exclusive` call with the same name runs beside, in any process. Use it to read something, decide, and write. On SQLite any transaction that writes is safe for that, because writes take turns. On MySQL and Postgres a plain transaction isn't.

`fn` can run again after a deadlock, up to four times in all, so use only `tx` in it and give it no other effects. It can't call `Exclusive`.

## FromPool

```go
func FromPool(pool *sql.DB, dialector gorm.Dialector, log *slog.Logger) (*DB, error)
```

`FromPool` is what `mysqldb.Open` and `postgresdb.Open` use. Call it yourself only to give GORM a pool from `mysqlpool.OpenConfig` or `postgrespool.OpenConfig`. `Writer` and `Reader` are then the same pool.

## DB.Close

```go
func (d *DB) Close() error
```

Closes both pools. It returns the writer's error in preference to the
reader's, so a single returned error names the pool whose failure
matters.
