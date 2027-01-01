# 🤖 MySQL and Postgres

`amadan.net/rastrillo/rastrillo/dialect`

SQLite is the default and the right choice for a new app. Use MySQL or Postgres when your data is already there, or when several copies of your app must share one database.

So far `migrate`, `sessions`, `ratelimit` and `outbox` work there. If your app uses another package that has tables, `migrate.Apply` refuses to start and names it.

You need MySQL 8.0.17 or later, or Postgres 15 or later with a UTF-8 database. MariaDB doesn't work.

## Open the database

If your app uses GORM, open with `db/mysqldb` or `db/postgresdb`. Both return the same `*db.DB` as `db.Open`.

```go
database, err := mysqldb.Open(ctx,
	"user:password@tcp(host:3306)/name", logger)
```

```go
database, err := postgresdb.Open(ctx,
	"postgres://user:password@host/name", logger)
```

Without GORM, open with `db/mysqlpool` or `db/postgrespool`. `Open` there takes the same address and returns a `*sql.DB`.

`mysqlpool.OpenConfig(ctx, config)` takes a `*mysql.Config` and `postgrespool.OpenConfig(ctx, config)` a `*pgx.ConnConfig`. Use them for settings that don't fit in an address, such as your own certificates. A `BeforeConnect` hook for MySQL can change the server and the login, but must leave `ParseTime`, `Loc`, `ClientFoundRows`, `ColumnsWithAlias` and `RejectReadOnly` alone.

MySQL also needs InnoDB pages of at least 16 KB and a row-based binary log. Both are its defaults.

Every connection uses UTC and UTF-8, and MySQL's strict mode, whatever the address says. A pool has at most 20 connections, each kept for at most three minutes, and you can change both on the pool.

## Sessions, rate limits and the outbox

Give `sessions.New` and `ratelimit.New` a pool that one of these packages opened. They refuse one your app opened itself, because it may have the wrong settings.

`outbox` has one exception. `EnqueueTx` accepts a `*sql.Tx` from any pool on the same database, so the item commits with your app's change.

Every framework table on MySQL or Postgres starts with `rastrillo_`. The sessions table is `rastrillo_sessions`, so your app can have its own `sessions`. Text in these tables is compared byte for byte, as on SQLite: `"Ana"` and `"ana"` are different people.

## Migrations

Your app's files stay in `migrations/`. Say which database they are for:

```go
var Schema = migrate.MustFromFS(files, "app").On(dialect.MySQL)
```

A set without `On` is for SQLite. A package that works on several databases has its other files in `migrations/mysql/` and `migrations/postgres/`.

Instances that start together take turns. Postgres rolls back a migration that fails. MySQL can't undo a table change, so `migrate.Apply` records each statement and the next start goes on from the one that failed. It refuses a MySQL migration that can't be resumed, and says why.

`migrate.Apply` needs a direct connection to the server. A pooler that shares connections between transactions, such as PgBouncer in transaction mode, could let two instances migrate at once.

A MySQL file can create, alter, drop and rename tables, create and drop indexes, and change rows. Put a name in backticks if it has anything other than letters, digits and `_`. If you need a variable or `LAST_INSERT_ID()`, write a Go migration. On MySQL, Go migrations can only read and change rows.

To use GORM in a Go migration, set its `Fn` to `mysqldb.Migration(work)` or `postgresdb.Migration(work)`. `work` gets a `*gorm.DB`.

## Read, decide, write

On SQLite one connection writes at a time, so a transaction can read, decide and write. On MySQL and Postgres two requests can read the same old value before either writes. Use `Exclusive`:

```go
err := database.Exclusive(ctx, fmt.Sprintf("booking:%d", eventID),
	func(tx *gorm.DB) error {
		var booked int64
		err := tx.Model(&Booking{}).
			Where("event_id = ?", eventID).Count(&booked).Error
		if err != nil {
			return err
		}
		if booked >= 100 {
			return errFull
		}
		return tx.Create(&Booking{EventID: eventID}).Error
	})
```

One function with the same name runs at a time, across all processes. Build the name from a number, or from the id as the database has it. MySQL can match `ABC` to `abc`, but those are two names here. It can run again after a deadlock, up to four times in all, so it must use only `tx` and have no other effects. It can't call `Exclusive` again.

Stop at the first error and return it, including one from a GORM transaction inside `tx`. The database may already have undone your work by then.

Without GORM, `dialect.Exclusive(ctx, pool, names, fn)` does the same. It takes several names, and `fn` gets a `dialect.Tx`.

## Saving several rows

GORM's `Create` usually saves several rows with one statement. With `clause.OnConflict`, or when the rows are maps or some already have ids, the database can't always say which id belongs to which row. `Create` then saves them one at a time, which is slower. If one of them fails, your whole transaction fails. When the rows are maps, a column that a map leaves out gets its default.

On MySQL, `Create` returns an error if `clause.OnConflict` has a `TargetWhere`, or a `Where` with updates. With `DoNothing`, a `Where` changes nothing. MySQL also ignores `Columns`: it updates the row that matches on any unique column.

By default MySQL doesn't store Go's zero time, and `Create` returns an error. If a time may be missing, make the field a `*time.Time`.

If you write `INSERT ... ON DUPLICATE KEY UPDATE` yourself, MySQL counts a row even when nothing changed. Don't use the count to tell whether the row is new.

## SQL for several databases

You only need this for a package that works on more than one database. `dialect.Of(pool)` returns `dialect.SQLite`, `dialect.MySQL` or `dialect.Postgres`. Its methods adapt a statement.

| Method | Result |
| --- | --- |
| `Bind(query)` | `?` placeholders in the database's own form |
| `SQL(query)` | the same, with `{table}` given its framework name and `[column]` quoted |
| `In(count)` | that many placeholders, for `IN`; an empty list matches nothing |
| `Table(name)` | a framework table's name on that database |
| `String()` | the database's name |

On MySQL, don't put a backslash inside quotes in a statement you give to `SQL`. Where that text ends depends on the database's settings, and `SQL` panics if it can't tell. Pass the text as an argument instead.

`Duplicate(err)` reports whether a value already exists. `Retryable(err)` reports whether a transaction failed because of another one, so that it can run again. Return the first error by itself: if it's joined with others, `Retryable` doesn't look at those.

Your app never needs `CreateLocks` or `Marker`. `migrate.Apply` uses the first to make the table behind `Exclusive`, and `Of` uses the second to recognise Rastrillo's pools.

<!-- docs:ignore Dialect the page names its three values, which are all an app needs of it -->
<!-- docs:ignore Dialect.Bind in the table of methods above, as Bind(query) -->
<!-- docs:ignore Dialect.SQL in the table of methods above, as SQL(query) -->
<!-- docs:ignore Dialect.In in the table of methods above, as In(count) -->
<!-- docs:ignore Dialect.Table in the table of methods above, as Table(name) -->
<!-- docs:ignore Dialect.String in the table of methods above, as String() -->
