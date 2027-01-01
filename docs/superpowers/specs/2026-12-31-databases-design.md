# MySQL and Postgres as well as SQLite

**Date:** 2026-12-31
**Status:** approved, 2026-12-31.
**Touches:** discussion #838 (`db: add Around hook`) changes the same
lines of `db/db.go`; whichever lands second rebases.

## 1. Why

Rastrillo assumes SQLite everywhere. That suits an app that owns its data
and runs as one instance. It does not suit an app that takes over from
another one whose data already lives in MySQL or Postgres. Such an app
can read and write that database with `database/sql`, but Rastrillo's
sessions, outbox and rate limits still need a SQLite file beside it:

- A change commits in one database and its outbox row in another, so a
  crash between the two loses the work. The outbox exists to prevent that.
- Sessions live on one server's disk, so a second server cannot serve the
  same people.
- There is a second database to back up.

**Success:** an app picks SQLite, MySQL or Postgres once. Every Rastrillo
package, the generators, the migration tools and the test helpers then
work on it, and `make ci` proves it on all three.

## 2. Goals, non-goals, anti-goals

**Goals**

1. Every package that stores something works on all three databases, with
   the same Go API and the same behaviour, apart from the length limits
   in §4.4.
2. An outbox item can be enqueued in the app's own `*sql.Tx`.
3. Several instances can share one MySQL or Postgres database.
4. `rastrillo new`, `rastrillo generate` and `rastrillo migration` work
   for all three.
5. An app on SQLite notices nothing: same files, checksums, SQL, speed
   and dependencies.

**Non-goals**

- MariaDB, CockroachDB and other near-relatives. `Open` refuses MariaDB:
  by name, or, where it lacks the collation §4.4 needs, with the server's
  own error about that.
- Moving an existing app's data from one database to another.
- Read replicas.
- Sharing in-memory state between instances (`live`, `jobs`, caches).
- Hosting MySQL or Postgres on CARLOS.
- The ports to other languages. They stay on SQLite.
- Building Postgres indexes `CONCURRENTLY` from a migration.
- An `outbox` without GORM. It links GORM today and still will.

**Anti-goals**

- A query builder, or an SQL translator that rewrites statements at run
  time. SQL stays readable where it is used.
- Quiet differences. A package that cannot work on a database says so
  when it is constructed, not at the first query.
- MySQL or Postgres drivers linked into an app that uses SQLite.

## 3. Constraints found in the code

Counted on `main` at `5ade1bcc`:

- About 20 packages hold SQL. 15 ship migrations, 28 files in all.
  About 50 test directories open a database.
- Applied migrations are checksummed, so existing files cannot change.
- Eight places rely on `BEGIN IMMEDIATE` or on there being one writer
  connection: `eventlog` (events and money), `oauth`, `currency/sqlmoney`,
  `internal/sqllimit`, `outbox`, `migrate`, `pow` and `roster`. Others
  need a check, because one writer connection hides races.
- SQL only SQLite has: `json_each` for lists (outbox), partial indexes
  (outbox), `INSERT OR IGNORE/REPLACE` (auth, blobs), `rowid` (passkey,
  pow, sqlmoney), scalar `min` (sessions), `PRAGMA` and `sqlite_master`
  (migrate, eventlog, the generator, tablerows).
- MySQL has no `RETURNING`, `ON CONFLICT` or partial indexes. It cannot
  key a `TEXT` column without a length. It commits on every schema
  change, so a migration cannot be rolled back.
- Some packages must not link GORM (`make gorm-free`).
- Packages take a `*sql.DB` today, and their signatures must stay.

## 4. Design

### 4.1 Opening a database

`db.Open(path, …)` stays as it is. Two new packages open the others:

```go
database, err := mysqldb.Open(ctx, dsn, logger)    // db/mysqldb
database, err := postgresdb.Open(ctx, dsn, logger) // db/postgresdb
```

Both return the same `*db.DB`. They use `go-sql-driver/mysql` and
`pgx`, both pure Go, and GORM's own dialectors. A driver is linked only
by the app that imports its package. For apps without GORM, two more
packages, `db/mysqlpool` and `db/postgrespool`, return a `*sql.DB`; the
first two are built on them. Those two also accept a ready-made driver
config, for special connection settings; an app that wants GORM as well
gives the pool to `db.FromPool`, in a dialector that has it as its `Conn`.

A connection must go back to the pool in the database and schema it came
with, as `Open` cannot see an app's `USE` or `SET search_path`. The outbox
names its table whole all the same, since a stray claim would send another
app's items. Sessions, rate limits and locks do not.

`Writer()` and `Reader()` return the same pool. `Open` sets UTC, strict
mode and the connection's character set itself, whatever the DSN says, and
refuses servers older than MySQL 8.0.17 or Postgres 15, or an InnoDB page
size under 16 KB, too small for the longest keys. It does all of that on
each new connection, after the DSN's settings and any hook of the app's,
since an address may lead to another server after a failover. On MySQL an
`UPDATE` counts the rows it matched, as on the others, where MySQL's own
default is those it changed: Rastrillo's idiom is to take 0 for "not
found". MySQL then also counts one for an ignored insert.
`internal/gormrows` has GORM's `DoNothing` report only new rows, and tells
each row its own id. For that it sends rows one at a time where one answer
for all of them cannot tell, on Postgres too. If one of those fails, so
does the transaction round them: a savepoint would also undo what another
goroutine did meanwhile. An upsert with a condition, which GORM drops on
MySQL, is refused there, and the transaction fails. Maps with different
columns are sent apart too, so that each gets the defaults of what it
leaves out; on SQLite GORM still writes `NULL`. All the statements are
written before the first is sent, and the app's rows are told what became of
them after the last, since one statement would not see that of its first row
either. A new row that is in the list twice, as one that several rows belong
to is, is made twice unless a unique column prevents it: GORM does that on
SQLite, and any change to it is one for all three. An app makes such a row
first. If GORM may not write its key, GORM makes it again all the same, unless
the app leaves it out with `Omit`. In a list it keeps the key it had then, as
on SQLite; by itself, or with `FullSaveAssociations`, GORM gives it the new one. On MySQL
a struct keeps any key it has.
If an app asks Postgres for whole rows (`clause.Returning{}`) and updates none,
one statement does: GORM makes the list anew of the rows that were made, as on
SQLite, and saves nothing for the others. If the
rows need a statement each, the key, and any other column a relation goes by,
is returned also if the app asks for less. If one of those was neither sent nor
returned, as for a copy that was not made, the list is refused: what belongs to
the copy would be saved as the other's. An app's own code runs as GORM writes
the statements, and finds the transaction and the handle as they are. A row's
value may not change `OnConflict` or `Returning` only then: those are written
first, for all the rows, and a change is refused. A change inside an
expression is not seen, nor is one function for another of its type, and the app's own rule stays changed, as in GORM. What
an argument points to is read when it is sent, so an app leaves that alone
until `Create` returns.
`DoNothing` goes before any updates beside it on MySQL too, where GORM goes
by the updates. The times GORM fills in, in a migration too, are as fine as
the database keeps them by default, but for a DSN's own `timeTruncate`. A
field with a `precision` of its own may keep less. Going back to a
savepoint does not stop because the context of the failed work has ended, as
it does in GORM, and if it fails, the transaction does. The isolation level stays
the app's own, except that a default of `READ UNCOMMITTED` is raised; a
transaction that asks for it by name gets it. Neither opens a server while
`rastrillo check` or template capture runs the app: those must not touch an
app's data, and a server has no scratch copy to open instead.

An app on SQLite works as before, with two mistakes corrected on the way.
What is added to a copy of a `migrate.Set`, be it a migration, a declaration
or a retired name, no longer writes over what was added to another. And a transaction whose
context ends just as it begins is ended, where the connection could go back
to the pool still in it.

`Options.DBPath`, `Options.Migrations` and `DurableCommits` stay about
SQLite. An app may have a SQLite file and one of these open at once, as it
must while it moves from one to the other; each package uses the pool it
was given.

### 4.2 Knowing which database it is

A new package, `dialect`, answers `dialect.Of(*sql.DB)`. The openers
wrap the driver in one that names its dialect, so every existing
constructor can keep taking a `*sql.DB`. A SQLite pool the app opened
itself is recognised, as today. A MySQL or Postgres pool that did not come
from our openers is an error from the constructor: its time zone, strict
mode and character set are unknown, and wrong ones fail quietly.

`outbox` gains `EnqueueTx(ctx, *sql.Tx, …)`. That transaction may come
from the app's own pool on the same database, so it relies on no
connection setting, as long as the driver sends values with it: lengths are
checked in Go and times are numbers. MySQL
converts text from the character set the connection says it is in, also when
it is sent as bytes, so there it goes as base64 and is decoded in the
statement.

`dialect` holds only what several packages need:

- placeholders: statements are written with `?`, and Postgres gets `$1`;
- `Exclusive` (§4.3);
- tests for "duplicate key", "deadlock" and "serialisation failure";
- listing tables, columns and indexes;
- the table's name on this database (§4.5).

Where one statement works on all three, it is written once. Where it does
not, the package has the versions side by side in one file, chosen when it
is constructed or first used. SQLite keeps the statement it had even if the
servers' would do there too; at most a column's name has quotes round it now,
or a subquery a name. The outbox claim, for example, is `UPDATE … RETURNING`
on SQLite, and a `SELECT … FOR UPDATE SKIP LOCKED` then `UPDATE` in one
transaction on both servers, so there are two versions and not three.

### 4.3 Locking

`dialect.Exclusive(ctx, db, name, fn)` replaces every `BEGIN IMMEDIATE`.

- On SQLite it is `BEGIN IMMEDIATE`, as now.
- On the others it is a transaction at `READ COMMITTED`, whatever the
  pool's default, whose first statement locks rows in `rastrillo_locks`
  with `FOR UPDATE`. A row lock ends with its transaction, even after a
  crash, and works through a connection pooler. Advisory locks differ
  between the two and, on MySQL, outlive the transaction. (`Apply` uses
  one, so it needs the server's own address; see 4.6.)
- When the caller's context ends before the commit, nothing is saved. A
  commit under way goes on. On a server it has ten seconds more, once the
  context has ended; on SQLite it has no limit, being the disk's. Stopped
  there it would often be saved and reported as not, and an outbox item
  whose claim was saved like that would be held as if it might have been
  sent. A drain that hears of its claim gives it back, and what became of
  a send has as long to be saved, so an app can stop. These add up: the
  update and its commit have ten seconds each, making a MySQL connection
  fit for others has ten more, and a claim given back has the same after
  its own commit. While nobody stops it, a pass waits as long as the server
  does. The outbox's work on a server also ends when
  its group stops, except for a send. On MySQL the pool's rows read to the
  end of an answer before they close, since the driver would do that
  without listening for the context. The rate limiter on
  SQLite keeps what it had: a request cancelled during the commit is
  turned away.

`rastrillo_locks` has 256 rows, made by its migration and never added to.
A name is hashed to one of them. So the table cannot grow, and holds no
addresses or other personal data. Two names that share a row only wait
for each other. A caller that needs several names passes them together,
and the rows are locked in order. `Exclusive` calls cannot be nested.

The lock comes before the first read, so `fn` sees everything committed
before it. A deadlock or serialisation failure rolls back and runs `fn`
again, at most three times; `fn` must therefore only touch the transaction
it is given. MySQL ends the transaction but not the connection, where each
later statement would be saved on its own. It may do the same for a lock
that took too long, depending on a setting. So the connection has
`autocommit` off while `fn` runs, and a savepoint made at the start must
still be there at the end (`internal/wholetx`). If `fn` drops an error that
ended the transaction, `Exclusive` fails and nothing is saved, however the
later statements were sent. It does not run `fn` again then, since only the
error says that it could, so an app returns every error it gets. On MySQL
Rastrillo keeps the error of one of several rows sent apart; on Postgres it
does not, since going back to a savepoint may mend that. A transaction the app begins itself
on such a pool is kept from the same: the connection notes the error that
ended it, refuses the rest, and has `Commit` fail. `Box.Transaction` in
`outbox` has the same protection, and runs its function once. On SQLite
neither can help with a nested GORM transaction whose own context has
ended: GORM's rollback of it then fails without a word, so its error has to
be returned.

SQLite cannot be told not to save by itself. A few of its errors end a
transaction, such as a full disk or a broken `ON CONFLICT ROLLBACK`, and
what `fn` does after one is saved, as in any transaction there today. On
MySQL a schema change commits what came before it. `Exclusive` says both:
`fn` stops at its first error and only reads and changes rows.

Names are as wide as the invariant: one per event log, one per rate limit
bucket, one per OAuth grant, one per session subject. (Changes to one
subject's sessions take turns because a session copied while its owner
signs out everywhere would otherwise outlive that.) A request whose budget
is already spent is refused before it asks for a lock, a sweep deletes some
hundreds of rows at a time, and nothing `sessions` asks of a server goes on
for more than ten seconds. Otherwise a few requests could keep all of a
pool's connections waiting. An event log's appends stay one at a time, as
they are on SQLite.

`db.Exclusive` offers the same to apps. This matters: "read, check,
write" in one transaction is safe on SQLite because there is one writer,
and is a race on the others. The docs say so on the first page about
MySQL and Postgres. Code Rastrillo generates has the same race: the
ordinary store's `update` reads a row, merges and writes it back
(`internal/generate/opsgen/ops.go`). There it reads with `FOR UPDATE`.

**Guess limits.** `password`, `totp` enrolment and OAuth device codes
count wrong guesses in memory. With several instances an attacker would
get that many times the guesses, so on MySQL and Postgres these counts go
in the shared limiter table. On SQLite they stay as they are.

### 4.4 Text and time

Framework tables keep the values they hold today: times as the same UTC
text or Unix numbers, ids and hashes as the same text. The Go code that
compares them stays the same.

- Text compares byte for byte on all three: `utf8mb4_0900_bin` on MySQL,
  `COLLATE "C"` on Postgres. MySQL's usual collations ignore case, and
  its older binary one ignores trailing spaces; either would let two
  different subjects match.
- MySQL needs a length for keyed text, and an index key stops at 3,072
  bytes, so keys have limits there. They apply on Postgres too, and not
  on SQLite, where nothing changes. Go checks them first and the error
  names the limit; nothing is ever cut. An event log's stream may have
  400 characters and its writer 200. A rate limit bucket over 400 is
  stored as its SHA-256, because part of it can come from a visitor.
- `INSERT IGNORE` is not used on MySQL: it turns errors such as "too
  long" into silent changes. Nor is a plain `INSERT` whose duplicate-key
  error means that it exists: the error leaves a shared lock on the row
  it found, and two transactions that enqueue the same keys then
  deadlock. "Skip if it exists" is an `INSERT … ON DUPLICATE KEY UPDATE`
  that changes nothing and says, through `LAST_INSERT_ID`, that it found
  a row. Under `REPEATABLE READ`, MySQL's default, that statement locks
  the end of the table when the row is there, and every other insert
  waits for the transaction. So a plain read looks for the key first. What
  it finds may be about to be undone, or be gone already, so it is read
  again with `FOR SHARE`, which locks that key alone. Only a key added
  since the transaction first read anything, which it cannot see, gets as
  far as the wide lock.
  MySQL can still end one of two such transactions: when both are
  `SERIALIZABLE`, whose plain reads lock, and, seen about once in 19,000
  tries, when the key's row has just been deleted. We think that those
  waiting for it are left with locks on what is near it when MySQL clears
  it away. The caller's transaction is not ours to run again, so
  `EnqueueTx` says when to.
- MySQL follows at most `cte_max_recursion_depth` steps, 1,000 unless it
  is changed, and Postgres takes long over a chain of thousands. So there
  `MintFor` allows a subject 500 live copies, copies of copies too, or
  someone could copy a session until it cannot be signed out.
- A NUL character is refused before it reaches Postgres, which cannot
  store one.

An app's own GORM models use the dialector's ordinary types, including
real timestamps.

### 4.5 Table names

On MySQL and Postgres every framework table starts with `rastrillo_`:
`rastrillo_sessions`, `rastrillo_ratelimit_hits`. A shared database often
has a `sessions` table already. No existing app is on these databases, so
no name changes for anyone, and there is no option to test in every
combination. SQLite keeps today's names. `migrate.Data` declarations
report the name in use, so erasure and audit find the table.

### 4.6 Migrations

Each package keeps its SQLite files and gains two directories. On SQLite
nothing in them counts, not even that they are there:

```
migrations/0001_start.sql  0002_….sql      SQLite, unchanged
migrations/mysql/0002_baseline.sql
migrations/postgres/0002_baseline.sql
```

The new databases have no history, so each starts with one baseline equal
to SQLite's current result, numbered after its last file. Later changes
add a file with the same number to all three. A test applies each set and
compares tables, columns, nullability, keys and indexes, for each
package alone and for all of them merged; allowed differences are listed
in it.

A baseline is its own package's result, even where another package later
drops a table: `secondfactor` drops two that `passkey` creates, and its
baseline does that with plain `DROP TABLE IF EXISTS`. Go migrations that
only carry old SQLite data forward are marked SQLite-only.

`FromFS` reads all three, and `Apply` picks
by dialect. A package or app without files for the database in use is an
error that names it. A file with a wrong name in `migrations/mysql/` or
`migrations/postgres/` is an error only on that database, since another
tool's may be there; one in `migrations/` is an error at once, as before. An app only needs files for the database it uses, in
`migrations/`, with the dialect declared in its set by `Set.On`. If that
directory cannot be listed, it is an error there, though never on SQLite.
If there is no such directory, the app has no migrations, on any of them.
`On` panics on a merged set, or one with files for several databases.

The ledger holds an exact checksum on servers. SQLite's ignores spaces,
which can matter inside a string. Windows line ends become plain ones
before anything runs, so a checkout on another machine is the same file.

**Postgres** runs each migration and its ledger row in one transaction,
as SQLite does. A file may not contain `COMMIT` or the like, which would
end that transaction. Statements run prepared, one at a time, so that the
server refuses two in one should ours have been taken apart wrongly.
One connection holds the lock from start to end. Each migration has another
of its own, so what one leaves there, such as a search path, is not for the
next. If new connections would start in another schema than the ledger's,
as after a migration that makes a schema named like the login, or that
gives the login or the database another `search_path`, that migration is
undone and the error says so. Its transaction holds a second lock, which
the next runner waits for, in case the first was lost with its connection.
`Apply` refuses a `BEFORE` trigger, a rule or active row security on a
framework table, both before it begins and when it is done: each can drop
a write without an error.

**MySQL** cannot, so `Apply` runs one statement at a time and can resume:

- Before a schema statement it records the statement's number and a
  fingerprint of the current schema. After a crash it compares: the same
  schema means the statement did not run, a different one means it did.
  MySQL makes each single schema statement atomic, so there is no third
  case unless something else changed the schema meanwhile. The
  fingerprint covers only the tables the statement names. It is what
  `SHOW CREATE TABLE` says, which depends on the server's version and a
  few settings, so those are recorded too, and a migration that is resumed
  where they differ stops with an error. A replica that has taken over,
  with the same version and settings, goes on where the primary was.
- The record also holds a checksum of what has run. If the file changed
  any of it since, `Apply` stops and says so; a statement that failed, and
  what follows it, may be corrected. If the process also died, or lost its
  connection, before it could note a schema statement's failure, the old
  file has to run once more before a corrected one is taken.
- All files that have run are compared with what ran before anything runs,
  on both servers. On SQLite they are compared in turn, as they were.
- An unfinished migration is finished before anything else runs. One this
  release does not have is an error, as nothing could follow it safely.
- A data statement commits together with its step number.
- A Go migration runs in one transaction, and is refused if it tries to
  change the schema.
- What could not be resumed is refused before any of the file runs: any
  clause of `ALTER TABLE` that is not, whole, on a list of those known to
  show in the table, a new value for a table's `AUTO_INCREMENT` counter,
  which every insert moves, a rename of more than one table, a table made
  from another's rows, and a variable,
  `LAST_INSERT_ID` or `CONNECTION_ID` that a later connection would not
  have. A name with more than letters, digits and `_` needs backticks.
- Migrations run under the app's own `sql_mode`, and are taken apart as MySQL
  does there: `ANSI_QUOTES` and `NO_BACKSLASH_ESCAPES` change what quotes, a
  backslash and `LIKE` mean. The record holds the whole mode, and the few other
  settings that change what a statement means, and a file that has begun only
  goes on under the same ones. Otherwise its rest could be about other rows
  than its start, or a mode that changes what `SHOW CREATE TABLE` says could
  pass for a change of the table.
- `Dialect.SQL` does not know the mode. On MySQL it panics if what is in quotes
  depends on it, as it can with a backslash; such text goes in an argument.
- So is a table engine other than InnoDB, which has no transactions,
  whether a statement names the table or reaches it through a view, a
  trigger or a function, in any schema. If the login may not read a view
  or a function, that is an error that says which grant is missing. MySQL
  does not even name a trigger to a login without `TRIGGER` on its table,
  so one that writes to a table of another engine is not found then. Nor
  is such a table behind a view, if the login may not see the table. A
  table is converted by hand, before the migration.

On both servers `Apply` makes connections of its own, with the pool's
settings, so no setting or temporary table of the app's is on them. The
lock is the connection's, so a pooler that shares the server's connections
between transactions would lose it; `Apply` then reports a problem, as it
does when the server does not answer within ten seconds. An
empty file, though not one of comments, is an error, and so is a Go
migration under the name of a file that has run, or the other way round.

A Go migration written with GORM uses `mysqldb.Migration` or
`postgresdb.Migration` in place of `gormfn.Fn`, which refuses a server
and says so.

`sqlmoney.Upgrade` and `eventlog.UpgradeForMoney` change tables at boot,
outside `migrate`, and promise to roll back on failure. On MySQL they run
through the same resumable steps instead: a failure leaves the finished
steps in place, and the next boot carries on.

Two instances booting at once take turns through a lock held for the
whole run on its own connection. Adopting a database from before the
ledger existed stays SQLite-only.

Old and new versions of an app overlap during a deploy, and a shared
database cannot be restored to roll one app back. The docs describe
adding first and removing a release later.

### 4.7 Tools

- `rastrillo new --database sqlite|mysql|postgres`, default `sqlite`.
  The app reads its DSN from `DATABASE_URL`.
- `rastrillo generate` writes sqlc input for the chosen engine. MySQL's
  "create" uses the last insert id. Case-insensitive search is spelled
  out per database.
- `rastrillo migration` accepts a DSN where it takes `-db`. `generate`
  compares models in a scratch database it creates on that server and
  drops; it needs a development server.
- The mergeable store and `opsgen` output go through `eventlog` and
  `dialect`, so they follow.

### 4.8 Tests

`dbtest` gets the same `Template` for all three. Postgres copies a
template database. MySQL has nothing like it, so `dbtest` keeps a few
migrated databases per test binary and empties their tables between
tests. It creates and drops only databases named `rastrillo_test_…`.

The servers come from `RASTRILLO_TEST_MYSQL` and
`RASTRILLO_TEST_POSTGRES`. Without them those runs are skipped by hand
and fail in `make ci`.

Every stored-data test runs on all three. A package's tests open whichever
database the environment names, so `make ci` runs the same tests once for
SQLite and once in each server's role. Each use of
`Exclusive` gets a test with two connections racing, shown to fail with
the lock removed. `migrate` gets a test that kills a MySQL migration
between every pair of steps and resumes it.

CI gains four roles, one per server: MySQL 8.0 and 8.4, Postgres 15 and
18. `hack/databases.sh` fetches pinned servers and runs them, because a
runner's sandbox has no containers.

### 4.9 What stays SQLite-only

`gormlite`, WAL settings, `DurableCommits`, capture mode, Litestream,
replication and restore by the platform, and running without a server.
`docs/site/data.md` gets a table of all this.

An outbox lease goes by the clock of the machine that looks at it, so the
machines' clocks have to agree to within the five seconds that a renewed lease
still has beside the send's time.

An app on MySQL or Postgres can still hibernate. The outbox's `NextDue`
reads the shared database, so any instance answers for all that have the
same kinds registered. A pause that a provider asked for is known only to the
instance that was asked, and one of an older release does not see new kinds,
so what hibernates several must ask each of them. Two instances may both wake; claiming keeps them from sending twice.

## 5. Approaches considered

1. **Only what the first app needs:** migrations, sessions, outbox and
   rate limits, on MySQL. The smallest useful change, but Rastrillo would
   work on MySQL in some packages and not others.
2. **All of Rastrillo, on MySQL and Postgres.** Several times the work,
   and every later change is tested on three databases. **Picked on
   2026-12-31:** if it is done, it should be done fully.
3. **Each app supplies its own storage** through interfaces. The least
   work here, but every app writes the SQL, and its races, itself.

Within 2, a run-time SQL translator was rejected: it hides what runs, and
the hard parts (locking, migrations) are not syntax. So was GORM for
every package: several must not link it.

## 6. Stages

Each stage is one or more branches, lands on its own and keeps `make ci`
green. Until stage 5 ends, packages not yet done refuse the new databases,
where the app builds them and not at the first request.

| Stage | What | Size |
| --- | --- | --- |
| 0 | Prove CI can run both servers; a spike of MySQL resume | Small |
| 1 | `dialect`, the two openers, `migrate`, `dbtest`, CI roles | Large |
| 2 | `sessions`, `outbox` (with `*sql.Tx`), `ratelimit`, `sqllimit` | Medium |
| 3 | Sign-in: `password`, `auth`, `signin`, `passkey`, `totp`, `secondfactor`, `apitoken`, `oauth`, `handoff`, `rootcall`, `pow`, `roster` | Large |
| 4 | `eventlog`, its money column, `currency/sqlmoney`, `blobs`, erasure and audit | Medium |
| 5 | `rastrillo new`, `generate`, `migration`, one example app per database | Large |
| 6 | Docs, `SKILL.md`, `compare.md`; the "SQLite only" lines go | Medium |

The first app uses only `sessions`, `outbox` and `ratelimit`, so it can
drop its SQLite file once stage 2 is released. That is the real test of
the design, so stage 3 waits for what it teaches.

Stages 2 and 3 change how people are signed in, so each needs a security
review under `CONTRIBUTING.md` before its release.

## 7. Risks

- **CI cannot run the servers.** Not known yet; stage 0 answers it. If it
  cannot, the fallback is a machine of ours as a runner. Without either
  this should not go ahead: untested support is worse than none.
- **Races SQLite hid.** The two-connection tests are the defence. Review
  should look here first.
- **CI gets slower, and every later change costs more.** Permanent. The
  four roles run beside the others, so the wait grows only if one becomes
  the slowest.
- **MySQL tests are slow** without template databases. Emptying tables
  should do; stage 1 measures it.
- **More dependencies to keep patched:** two drivers and two dialectors.

## 8. Left to the builder

File names inside packages, the exact `dialect` API, retry timing, the
number of pooled test databases, and how a stage splits into branches.
