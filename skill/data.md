# Data

**Pick the data layer before the first model; both are supported.**
(a) **GORM**, the scaffold's default: `db.Open`, models,
`rastrillo migration generate`, `migrate/gormfn` Go migrations, `scope`.
About 12–16% less CRUD code. Costs ~2× read time (1.7–1.9× the
allocations), +4.8 MB of binary, a hidden `BEGIN`/`COMMIT` around every
standalone write, and silent traps: `Updates(struct)` skips zero fields
(always `Select`); int64 `CreatedAt`/`UpdatedAt` get the wall clock;
`Session` shares its parent's statement; a `database.G` statement
inside a transaction deadlocks; `Model(&T{ID: 0})` refuses the update.
Upserts, `RETURNING` and locking writes need escape hatches.
(b) **Plain `database/sql`**, as Tito Go does: open your own
one-connection writer (db.Open's DSN) and readers;
`migrate.Apply(ctx, migrate.Pool(writer), set)`; Go migrations take
`migrate.Tx`; tests copy `dbtest.FromSet(set)`; besides the root
package, import only `make gorm-free` ones — no `db`, `scope`,
`gormlite`. Explicit transactions and plans, smaller and faster. You
write the scans, every migration (generate and `check` need GORM
`Models`: delete the app's `migrations_test.go`) and every owned query's
`WHERE user_id = ?`. CRUD-heavy, small team: (a). Money, fulfilment,
transaction-critical: (b). Switching is per package; schema and ledger
are the same.
docs/superpowers/specs/2026-09-26-gorm-vs-sql-findings.md

Models: no base type, no embedding. Owner column `UserID int64` tagged
`gorm:"index"` is what `scope.Owned` filters on. With GORM, every
read and write of an owned row goes through the `owned` seam (SKILL.md)
or `scope.Owned(g, owner)` (`scope.OwnedBy` for another column), owner
from the session; in a transaction, scope its `tx`. Never hand-write
`Where("user_id = ?")`: a filter repeated per query is the one a new
query forgets. With database/sql, every owned query carries its owner
predicate (`WHERE user_id = ?`, the owner from the session).

**Shared rows** (a team's, a group's) check membership in the statement
that reads or writes them (`INSERT ... SELECT ... WHERE EXISTS (SELECT
1 FROM members ...)`, a join for reads) or in the same writer
transaction, never in a query before it: a member removed in between
still gets the write. A count cap goes in the insert the same way
(`WHERE (SELECT count(*) ...) < ?`). An address compares with the
session's subject exactly: no `COLLATE NOCASE`, no `lower()`.

`db.Open(path, logger)` returns `*db.DB`: `.G` is the `*gorm.DB`,
SQLite-wired (one file, WAL, one writer connection, several readers,
routed per statement). `database.Close()` closes both pools;
`database.Writer()` is the writer `*sql.DB` for database/sql packages;
`database.Reader()` is the read pool for `sessions.Config.Reader` and
`auth.Config.Reader`. Leave both nil unless a mixed-load test on your
instance shows it helps. On one core, under heavy mixed load, it slows
writes.

**Bytes go in the object store, never on disk or in a column.** The
instance's filesystem is ephemeral and it hibernates, so a saved upload
is gone by the next request — silently, never at build time. The
platform delivers a bucket as `CARLOS_STORE_*`; `blobs.S3FromEnv()`
binds it and answers `(nil, nil)` — not an error — when there is none,
so checking `err` alone panics later; dev falls back to
`blobs.Dir(root)`, `root` a directory the app owns, never
`os.TempDir()`, where another local user can read or swap it. The
row keeps a `blobs.Ref` (hex SHA-256 address,
size, content type), and under 4 KiB may sit inline in SQLite — a rule
stated everywhere and enforced nowhere. Bytes go browser-to-bucket
without the app proxying: `S3.PresignUpload` stages an upload and
`CommitUpload` copies it through the app under its own hash (keep the
`Upload` with its owner); `PresignGet` signs `Content-Disposition:
attachment` but keeps the stored type, so serve untrusted old uploads
from the app. A page of pictures is the `media-grid` partial
(skill/partials.md). In the upload operation, so the page, API and MCP
all apply it: take the type from `http.DetectContentType` against an
allowlist, never the client's; keep a byte and file total per owner (or
team), checked and updated in the transaction that inserts the row, and
refuse past it. A row is written only after its `Put` succeeds. `Put`
and `PresignUpload` refuse over 32 MiB with `blobs.ErrTooLarge` (answer
413; `S3Config.MaxSize` raises it). To send a blob from the app, call
`blobs.Serve(response, request, store, ref)`, never `Get` with
`ref.ContentType`: an uploaded HTML or SVG would run on your origin.
Rows with the same bytes, anyone's, share one blob, so no request
handler deletes a blob. If storage must be reclaimed, a sweep and every
upload take the same lock (a per-hash advisory lock, or the database's
single-writer lock) around `Put` plus the insert and around the
reference check plus `Delete`.
docs/site/reference/blobs.md

A central app with no database (a sign-in home, a hub) keeps records
in `objrec`: `Create` wins once per key, `Update` refuses a stale
version, `Mutate` retries. docs/site/reference/objrec.md

A home or hub that creates tenant instances on CARLOS uses `provision`;
test it with `provisiontest`. docs/site/reference/provision.md

A tenant served under `/<slug>` on a hub's origin sets `Options.BasePath` from `basepath.FromEnv`. Links in a body go through `{{path $ "/x"}}` or `basepath.Path`; redirect plain paths. No sign-in runs there. docs/site/reference/basepath.md

For an instance under a root app, call `instance.FromEnv`, use `handoff` to sign members in, and use `roster` to keep the member list in sync. To let the root call the instance, for example to update its plan, wrap the handler with `rootcall.Guard.Wrap`. Test with `handofftest`. docs/site/reference/instance.md, handoff.md, roster.md, rootcall.md, handofftest.md

## Migrations

Schema changes: edit a model, `rastrillo migration generate`, read the
SQL before committing. Migrations apply once at boot, ledgered — never
re-run, never reversed. `migrations.go` declares two `*migrate.Set`:
`Schema` (the app's own; `generate`/`check` diff it against `Models`)
and `BootSchema = migrate.Merge(apitoken.Schema, Schema)` (argument
order = apply order) — everything boot applies. Subsystems go in
`BootSchema`, never `Schema`, or `check` proposes dropping their
tables. Never edit a shipped migration; add a new one. Renames are
hand-written (`rastrillo migration new rename_x`); destructive changes
need `--allow-destructive`.

**Old database.** Boot refuses on a structural diff. Run
`migration baseline --db <path> --through <id>` FIRST, then the missing
migration by hand — bare `baseline` silently strands a pending data
migration. docs/site/migrations.md

**The first deploy of a version with migrations must be
schema-neutral.** Generate `0001_init` from the models as already
deployed, ship it alone, change a model only in a later release — else
boot refuses on the new column, and `baseline` there strands it for
good.

**Deleting a secret from SQLite does not unwrite it.** A value is in
`app.db-wal` from the insert — *before* it reaches `app.db` — and
survives `DELETE`: the WAL keeps the page as it was. So a gate
grepping only `app.db` passes while the plaintext sits in the WAL, and
Litestream has shipped it. `secure_delete = ON` cleans `app.db` at the
next checkpoint, never the WAL: set it on the writer (one connection,
so it sticks) and treat it as damage control. For a value that must
not be at rest the only answer is not to write it — seal, hash, or key
by digest.

## Declare every table

Each table gets a `migrate.Data` on the set that creates it:
`set.Declare(migrate.Data{Name, Key, Kind, Owner, Erase, ...})`. `Kind` is
`Personal`, `Shared` or `System`; a personal table needs an `Erase` and,
to delete or clear rows, an `Owner`. Test it with
`audit.CheckSchema(t, BootSchema)`. Boot does not refuse an undeclared
table yet; `Apply` lists it on `Result.Problems`. A generated store's
`declare.go` holds its `Declaration`: declare it on the set that wraps its
migrations, and rerun `rastrillo generate` after upgrading. Mergeable
stores keep data in `eventlog`, so `eventlog.Schema` must be in
`BootSchema`. `Retire` ends a declaration whose table another package's
migration drops. There is no audit log, export or erasure yet.
docs/site/audit.md

## Roles and teams

Scoping separates users, never tenants: one instance serves one tenant
unit, usually a team; a multi-team product runs an instance per tenant
(idle instances hibernate and add no instance-hours). Roles/membership are the `amadan.net/rastrillo/idear` addon
(Owner/Admin/Member, invitations, a membership gate that mints no
session) — never core, never a subpath of this repository.
docs/site/addons.md
