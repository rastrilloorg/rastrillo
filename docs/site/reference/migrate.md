# 🤖 migrate

`amadan.net/rastrillo/rastrillo/migrate`

One ledgered schema mechanism: an ordered, namespaced set of migrations,
applied exactly once each and recorded. It replaced the two mechanisms a
Rastrillo app used to run side by side — GORM `AutoMigrate` for models
and a raw `Migrations []string` for framework subsystems.

[Migrations](/docs/migrations) is the guide, and it covers the two
failure modes that cost data.

## Migrations are forward-only

There is no `Down`. Production rollback for a CARLOS app is a
point-in-time restore of the SQLite file the activator replicates, so
none is offered instead of offered and untrustworthy.

## Apply

```go
func Apply(ctx context.Context, d WriterSource, s *Set) (Result, error)

type WriterSource interface{ Writer() *sql.DB }

func Pool(w *sql.DB) WriterSource
```

`d` is anything with a `Writer() *sql.DB` method. `*db.DB` has one, so a Rastrillo app passes it as before. An app that opens SQLite itself passes `migrate.Pool(writer)`, where `writer` is its pool capped at one open connection.

Runs every migration the ledger does not already record, in order, each
in its own `BEGIN IMMEDIATE` transaction with its ledger row written
inside that same transaction, all on one pinned connection.

Three properties follow, and they matter on a platform that can SIGKILL
a hibernating app mid-wake. A killed migration rolls back cleanly and
the next wake retries. Progress survives across wakes. And two instances
booting at once serialise, the loser re-checking the ledger and skipping
instead of re-running or failing. If the winner ran different SQL for
the same migration, the loser refuses to start and names the migration.

The loser waits for as long as the winner keeps finishing migrations,
and up to 30 seconds for each one. It then stops with an error that says
another process holds the write lock. The wait ends at once when `ctx`
does.

The pinned connection is correctness, not speed. `PRAGMA foreign_keys`
is per-connection, and SQLite's table rebuild has to toggle it outside
the transaction.

After each migration, `Apply` puts the settings of that connection back,
so a `PRAGMA` in a migration does not change your app's.

`Result` reports `Applied`, `Skipped` and `Adopted`, so your app can log
one line at boot.

## Set and Merge

```go
type Set struct{ /* ... */ }

func FromFS(fsys fs.FS, namespace string) (*Set, error)
func MustFromFS(fsys fs.FS, namespace string) *Set
func Merge(sets ...*Set) *Set
```

`Merge`'s argument order is apply order. That is how a package which
must run after another states the requirement at the call site instead
of in a comment: `auth` after `sessions`, because auth's backfill reads
the sessions table.

Your app declares two sets. `Schema` holds your own migrations, and is
what `generate` and `check` diff against `Models`. `BootSchema` is
`migrate.Merge(sessions.Schema, Schema)`, everything `App()` applies.
Add a subsystem to `BootSchema`, never `Schema`, or `check` proposes
dropping a table your models do not know about.

`Set.Add` appends, `Set.All` returns the migrations in order, and
`Set.Validate` reports a malformed set — a bad id, a duplicate within a
namespace. The same id in different namespaces is fine, which is what
lets every subsystem number from 0001.

## Declarations

```go
func (set *Set) Declare(decl Data) *Set
func (set *Set) Retire(names ...string) *Set
func (set *Set) Declarations() []Data

type Data struct {
	Name       string
	Key        []string
	Kind       Kind
	Owner      Owner
	Fields     []Field
	Recorded   []string
	NotAudited string
	Erase      Treatment
	KeepReason string
	Export     bool
	Namespace  string // set by Declare
}

type Field struct {
	Name  string
	Holds Holds
	Erase Treatment
}
type Owner struct {
	Column string
	Holds  Holds
	Parent string
}

func Subject(column string) Owner
func Address(column string) Owner
func UserID(column string) Owner
func Via(column, parent string) Owner

func CheckDeclarations(ctx context.Context, set *Set) ([]Problem, error)
type Problem struct{ Table, Message string }
```

`Declare` describes what a table holds, alongside the migrations that create it.
`Kind` is `Personal`, `Shared` or `System`. `Holds` is `HoldsSubject`,
`HoldsAddress`, `HoldsUserID` or `HoldsFreeText`. `Treatment` is
`EraseRow`, `EraseNull`, `EraseTombstone` or `EraseKeep`, and `EraseKeep`
requires a `KeepReason`. `Via` reaches a person through a declared parent
table.

`Retire` removes declarations for tables that this set's migrations
drop. It affects only sets merged before it. `Declarations` returns
declarations in merged order.

`CheckDeclarations` applies a set to an empty in-memory database and
reports problems with its declarations. `Apply` returns the same
problems in `Result.Problems` and does not refuse to boot. See
[Declaring tables](/docs/audit).

## Migration

```go
type Migration struct {
	ID  string
	SQL string
	Fn  func(ctx context.Context, tx Tx) error
}

type Tx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}
```

Exactly one of `SQL` or `Fn` is set. `SQL` is the default and the only
thing `rastrillo migration generate` emits.

`Fn` is the escape hatch for a change SQL cannot express. It gets `tx`: the same pinned connection, inside the same transaction as its ledger row, so a failure rolls its writes back too.

`Tx` has no `BeginTx`. The migration is already inside a transaction, and SQLite refuses to start another.

To write the migration with GORM, wrap it in `gormfn.Fn` from `migrate/gormfn`: `Fn: gormfn.Fn(func(g *gorm.DB) error { ... })`. It runs on the same connection and transaction.

Do not reference your live model structs from a Go migration. A model
changes over time and would silently change the meaning of a migration
that already ran. Copy the struct into the migration.

## Checksum and immutability

```go
func Checksum(sql string) string
```

Every ledger row records one, and `Apply` refuses to boot when a shipped
migration's SQL no longer matches what was recorded.

On SQLite, whitespace and formatting are ignored, so reformatting an old migration is safe. On MySQL and Postgres it isn't: `Apply` refuses to boot if anything but the line endings has changed. To change what a migration does, add a new one.

## Generating and diffing

```go
// package modeldiff
func Generate(ctx context.Context, ms []migrate.Migration, models []any) ([]Change, error)

// package migrate
func SchemaSQL(ctx context.Context, ms []Migration) (string, error)
```

`Generate` lives in `migrate/modeldiff`, because it is the one part of migration that needs GORM. It is what `rastrillo migration generate` and `rastrillo migration check` both run. It replays the migrations into an in-memory database, compares the result against your models, and returns the `Change` list that would close the gap. A `Change` carries its `SQL` and whether it is `Destructive`.

`SchemaSQL` returns the schema the migrations produce, without a
database.

## Reading a real database

```go
func Read(ctx context.Context, q Querier) (Snapshot, error)
func Replay(ctx context.Context, ms []Migration) (*Memory, error)
func Stamp(ctx context.Context, conn *sql.Conn, ms []Migration, through string) error
```

`Read` snapshots a live schema — its `Table`, `Column` and `Index`
values — through any `Querier`, the small interface both a `*sql.Conn`
and a `*Memory` satisfy. `Replay` builds a `*Memory` containing what the
migrations produce, so the two can be compared: `Snapshot.Equal` ignores
DDL formatting and `Snapshot.Diff` names what differs.

`Stamp` records migrations as applied without running them, up to
`through`. It is what `rastrillo migration baseline` calls, and the
guide explains why passing `through` matters and why bare stamping is
dangerous.

`LedgerDDL` is the ledger table's own DDL, exported so `baseline` can
create the table without duplicating its shape.

## MySQL and Postgres

Your app needs files for only the database it uses. Keep them in `migrations/` and call `On`. A package that works on several databases has its other files in `migrations/mysql/` and `migrations/postgres/`, which `FromFS` reads too.

```go
func (set *Set) On(database dialect.Dialect) *Set
```

`On` says which database the set's files, Go migrations and declarations are for. Without it, that's SQLite. On MySQL and Postgres a migration's ID can have at most 200 characters.

```go
func (set *Set) AllOn(database dialect.Dialect) ([]Migration, error)
```

`AllOn` is `All` for one database. Its error names the packages that have no migrations for it.

```go
func (set *Set) DeclarationsOn(database dialect.Dialect) []Data
```

`DeclarationsOn` is `Declarations` with the names the tables have on that database.

```go
func ReadOn(ctx context.Context, q Querier, on dialect.Dialect) (Snapshot, error)
```

`ReadOn` is `Read` for a MySQL or Postgres database.

Postgres rolls back a failed migration. MySQL cannot roll back a table change, so `Apply` records each statement and the next start goes on from the one that failed.

`Generate`, `Replay`, `Stamp`, and `rastrillo migration` work only on SQLite for now. [MySQL and Postgres](/docs/reference/dialect) has the rest.
