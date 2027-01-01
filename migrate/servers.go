package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/sqltext"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
	"amadan.net/rastrillo/rastrillo/internal/zerobyte"
)

// server is one run of Apply on MySQL or Postgres.
type server struct {
	// conn has the lock, and on MySQL does all the work.
	conn *sql.Conn
	own  *sql.DB
	on   dialect.Dialect
	// home is the schema the framework's tables are in on Postgres, and ledger
	// the ledger's name with it, since a migration can change what a name
	// alone means.
	home, ledger string
	// quotes is how MySQL takes quotes apart here.
	quotes sqltext.Rules
	// settings are those of MySQL's that what a migration says depends on.
	settings string
}

func applyServer(
	ctx context.Context, database *sql.DB, on dialect.Dialect, set *Set,
) (res Result, err error) {
	migrations, err := set.AllOn(on)
	if err == nil {
		err = errors.Join(validate(migrations), storable(migrations))
	}
	if err != nil {
		return res, err
	}
	own, err := ownPool(database)
	if err != nil {
		return res, err
	}
	defer own.Close()
	conn, err := own.Conn(ctx)
	if err != nil {
		return res, err
	}
	defer conn.Close()
	run := server{conn: conn, own: own, on: on, ledger: "rastrillo_migrations"}
	if err := run.lock(ctx); err != nil {
		return res, fmt.Errorf("migrate: wait for another instance to "+
			"finish migrating: %w", err)
	}
	defer func() {
		// What was applied is applied, so this fails nothing.
		if lost := run.unlock(ctx); lost != nil {
			res.Problems = append(res.Problems,
				Problem{Message: lost.Error()})
		}
	}()
	if err := run.prepare(ctx); err != nil {
		return res, err
	}
	res, err = run.pending(ctx, migrations)
	if err == nil && on == dialect.Postgres {
		err = keepsWrites(ctx, conn) // a migration may have changed that
	}
	if err == nil {
		res.Problems = run.problems(ctx, set)
	}
	return res, err
}

// maxID is how many characters of an ID the ledger holds on MySQL.
const maxID = 200

func storable(migrations []Migration) error {
	for _, each := range migrations {
		if !utf8.ValidString(each.ID) || strings.Contains(each.ID, "\x00") ||
			strings.HasSuffix(each.ID, " ") ||
			utf8.RuneCountInString(each.ID) > maxID {
			return fmt.Errorf("migrate: the id %q must be text of at most "+
				"%d characters, with no zero byte and no space at its end",
				each.ID, maxID)
		}
	}
	return nil
}

// ownPool makes connections like the app's, but new. One that the app has
// used may have a temporary table that hides the real one, or settings.
func ownPool(database *sql.DB) (*sql.DB, error) {
	from, ok := database.Driver().(interface {
		RastrilloConnector() driver.Connector
	})
	if !ok {
		return nil, errors.New("migrate: this database was not opened by " +
			"db/mysqlpool or db/postgrespool")
	}
	return sql.OpenDB(from.RastrilloConnector()), nil
}

// lockKey is Postgres's number for the lock, and underWay the one for the
// transaction of a migration; any would do.
const (
	lockKey  = 0x72617374726c6f
	underWay = lockKey + 1
)

// lock waits until no other instance is migrating this database. The
// lock is the connection's, not a transaction's, because each migration
// commits. Dying gives it up. It needs a real connection to the server:
// a pooler that shares one between transactions would lose it.
func (run server) lock(ctx context.Context) error {
	if run.on == dialect.Postgres {
		_, err := run.conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`,
			int64(lockKey))
		if err == nil {
			// Whoever had it may have lost it with its connection while a
			// migration was about to commit. This waits for that, and ends
			// at once.
			_, err = run.conn.ExecContext(ctx,
				`SELECT pg_advisory_xact_lock($1)`, int64(underWay))
		}
		return err
	}
	// MySQL's locks are the server's, so the name has the database's. A
	// negative timeout waits for ever, or until ctx ends.
	var got sql.NullInt64
	err := run.conn.QueryRowContext(ctx, `SELECT GET_LOCK(
		CONCAT('rastrillo_migrations:', MD5(DATABASE())), -1)`).Scan(&got)
	if err == nil && got.Int64 != 1 {
		err = errors.New("MySQL did not give the lock")
	}
	return err
}

// unlock says so if the lock was not there to give back, or if the server
// did not answer. The lock then ends with the connection.
func (run server) unlock(ctx context.Context) error {
	query := `SELECT COALESCE(RELEASE_LOCK(
		CONCAT('rastrillo_migrations:', MD5(DATABASE()))), 0) = 1`
	if run.on == dialect.Postgres {
		query = fmt.Sprintf(`SELECT pg_advisory_unlock(%d)`, int64(lockKey))
	}
	// Detached, because ctx may be why the run is over.
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), wholetx.Patience())
	defer cancel()
	var had bool
	err := run.conn.QueryRowContext(ctx, query).Scan(&had)
	if err != nil {
		return fmt.Errorf("giving back the lock on migrations: %w", err)
	}
	if !had {
		return errors.New("the lock on migrations was lost before they " +
			"were done, so another instance could have run some at the " +
			"same time; Apply needs a connection to the server itself, " +
			"and not one a pooler shares between transactions")
	}
	return nil
}

// The ledger has the columns it has on SQLite, in types that can be
// keys and that compare byte for byte.
const (
	mysqlLedger = `CREATE TABLE IF NOT EXISTS rastrillo_migrations (
		id VARCHAR(200) PRIMARY KEY,
		applied_at VARCHAR(40) NOT NULL,
		checksum VARCHAR(64) NOT NULL) ENGINE = InnoDB ROW_FORMAT = DYNAMIC
		CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin`
	postgresLedger = `CREATE TABLE IF NOT EXISTS rastrillo_migrations (
		id TEXT COLLATE "C" PRIMARY KEY,
		applied_at TEXT NOT NULL,
		checksum TEXT NOT NULL)`
)

func (run *server) prepare(ctx context.Context) error {
	tables := []string{mysqlLedger, mysqlSteps}
	if run.on == dialect.Postgres {
		tables = []string{postgresLedger}
	}
	if run.on == dialect.MySQL {
		err := run.session(ctx)
		if err != nil {
			return err
		}
	}
	for _, table := range tables {
		if _, err := run.conn.ExecContext(ctx, table); err != nil {
			return fmt.Errorf("migrate: create ledger: %w", err)
		}
	}
	err := dialect.CreateLocks(ctx, run.conn, run.on)
	if err != nil {
		return err
	}
	if run.on == dialect.MySQL {
		return ownInnoDB(ctx, run.conn)
	}
	err = run.conn.QueryRowContext(ctx, schemaNow).Scan(&run.home)
	if err != nil {
		return err
	}
	run.ledger = run.home + "." + run.ledger
	return keepsWrites(ctx, run.conn)
}

// pending runs the migrations the ledger has not recorded. The lock is
// held throughout, so one reading of the ledger stays true.
func (run server) pending(
	ctx context.Context, migrations []Migration,
) (res Result, err error) {
	applied, err := readLedger(ctx, run.conn)
	if err != nil {
		return res, err
	}
	// All of them first: what has not run may have been written for a file
	// that was edited since it did.
	var left []Migration
	for _, migration := range migrations {
		migration.SQL = plainLines(migration.SQL)
		if err := oneKind(migration); err != nil {
			return res, fmt.Errorf("migrate: %s: %w", migration.ID, err)
		}
		recorded, ran := applied[migration.ID]
		if ran && recorded != serverChecksum(migration.SQL) {
			return res, edited(migration)
		}
		if ran {
			res.Skipped++
		} else {
			left = append(left, migration)
		}
	}
	if run.on == dialect.MySQL {
		left, err = run.halfDoneFirst(ctx, left)
		if err != nil {
			return Result{}, err
		}
	}
	for _, migration := range left {
		if err := run.one(ctx, migration); err != nil {
			return res, fmt.Errorf("migrate: %s: %w", migration.ID, err)
		}
		res.Applied = append(res.Applied, migration.ID)
	}
	return res, nil
}

// plainLines is query as Git writes it on most machines. What runs, what it
// stores and its checksum have to be the same on the others.
func plainLines(query string) string {
	return strings.ReplaceAll(query, "\r\n", "\n")
}

// oneKind refuses what the checksum, which is of the SQL, cannot tell from
// another migration.
func oneKind(migration Migration) error {
	switch {
	case migration.SQL == "" && migration.Fn == nil:
		return errors.New("its file is empty")
	case migration.SQL != "" && migration.Fn != nil:
		return errors.New("it has both SQL and a function, and only one " +
			"would run")
	}
	return nil
}

func (run server) one(ctx context.Context, migration Migration) error {
	if err := zerobyte.Refuse(migration.SQL); err != nil {
		return err
	}
	if run.on == dialect.MySQL && migration.Fn == nil {
		return run.steps(ctx, migration)
	}
	if run.on == dialect.Postgres {
		return run.postgres(ctx, migration)
	}
	return run.transaction(ctx, func(tx *sql.Tx) error {
		if err := run.within(ctx, tx, migration); err != nil {
			return err
		}
		return run.record(ctx, tx, migration)
	})
}

func (run server) within(
	ctx context.Context, tx *sql.Tx, migration Migration,
) error {
	if migration.Fn == nil {
		list, err := inTransaction(migration.SQL)
		if err == nil {
			_, err = oneByOne(ctx, tx, list)
		}
		return err
	}
	guard := &guarded{tx: tx, on: run.on, quotes: run.quotes}
	err := migration.Fn(ctx, guard)
	refused := guard.refusal()
	switch {
	case refused == nil || errors.Is(err, refused):
		return err
	case err == nil || wholetx.OnlyCancelled(err):
		return refused // a row that was refused can only say it was cancelled
	}
	return errors.Join(refused, err)
}

func (run server) transaction(
	ctx context.Context, work func(tx *sql.Tx) error,
) error {
	return wholetx.Run(ctx, run.conn, run.on == dialect.MySQL, nil, work)
}

func (run server) record(
	ctx context.Context, tx *sql.Tx, migration Migration,
) error {
	result, err := tx.ExecContext(ctx, run.on.Bind(`INSERT INTO `+
		run.ledger+` (id, applied_at, checksum) VALUES (?, ?, ?)`),
		migration.ID, now(), serverChecksum(migration.SQL))
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return errors.Join(err, fmt.Errorf("its row in the ledger was not "+
			"written: %d rows", rows))
	}
	return nil
}

// serverChecksum is Checksum on a server, where no old ledger needs one
// that takes a space in a string for layout.
func serverChecksum(query string) string {
	sum := sha256.Sum256([]byte(query))
	return hex.EncodeToString(sum[:])
}

// problems is declarationProblems for a database other apps may share.
// A table nobody declared is reported only if its name says it is
// Rastrillo's.
func (run server) problems(ctx context.Context, set *Set) []Problem {
	snap, err := ReadOn(ctx, run.conn, run.on)
	if err != nil {
		return []Problem{{Message: "cannot check declarations: " +
			err.Error()}}
	}
	declarations := set.DeclarationsOn(run.on)
	snap = ours(snap, declarations)
	withoutRowid := map[string]bool{} // as SQLite's own may be, and all are
	for _, table := range snap.Tables {
		withoutRowid[table.Name] = true
	}
	return checkAgainst(snap, nil, withoutRowid, declarations)
}
