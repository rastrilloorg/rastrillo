package db

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/gormrows"
)

// FromPool puts GORM on a pool, with the settings Open gives it. It is
// how db/mysqldb and db/postgresdb are made; an app calls those. The
// pool is closed if GORM cannot use it. One of MySQL or Postgres must be from
// db/mysqlpool or db/postgrespool, whose settings the rest relies on.
//
// dialector must be on pool too, by its Conn field, or GORM would work on
// other connections than the rest. MySQL's also wants
// SkipInitializeWithVersion, or it asks for the version with no deadline.
// Anything else is refused, such as another pool or a transaction, and is
// left as it is, since it may be the app's. So is a dialector that has no Conn
// or does not show it, which might open a pool of its own. One that shows this
// pool and opens another all the same is refused too, but the other, which
// nobody else knows of, stays open.
// Create is changed as db/mysqldb and db/postgresdb say.
func FromPool(
	pool *sql.DB, dialector gorm.Dialector, log *slog.Logger,
) (*DB, error) {
	if log == nil {
		log = slog.Default()
	}
	if pool == nil {
		return nil, errors.New("rastrillo/db: FromPool has no pool")
	}
	on, err := dialect.Of(pool)
	if err == nil {
		err = fits(dialector, on, pool)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	config := gormConfig(log)
	if on != dialect.SQLite {
		config.NowFunc = nil // the dialector may have one
	}
	// The pool has been tried, and GORM would do so with no deadline.
	config.DisableAutomaticPing = true
	opened, err := gorm.Open(dialector, config)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if opened.Statement.ConnPool != gorm.ConnPool(pool) {
		pool.Close()
		return nil, errConn // it shows one Conn and uses another
	}
	if on != dialect.SQLite {
		if err := gormrows.Correct(opened, on); err != nil {
			pool.Close()
			return nil, err
		}
	}
	return &DB{G: opened, writer: pool, reader: pool}, nil
}

// fits is why dialector is not one for pool, which is on the database on.
func fits(
	dialector gorm.Dialector, on dialect.Dialect, pool *sql.DB,
) error {
	value := reflect.ValueOf(dialector)
	if !value.IsValid() || value.Kind() == reflect.Pointer && value.IsNil() {
		return errors.New("rastrillo/db: FromPool has no dialector")
	}
	if name := dialector.Name(); name != on.String() {
		return errors.New("rastrillo/db: the pool is " + on.String() +
			"'s and the dialector is " + name + "'s")
	}
	value = reflect.Indirect(value)
	if value.Kind() == reflect.Struct {
		field, has := value.Type().FieldByName("Conn")
		if has && field.IsExported() {
			conn, err := value.FieldByIndexErr(field.Index)
			if err == nil && conn.Interface() == any(pool) {
				return nil
			}
		}
	}
	return errConn
}

var errConn = errors.New("rastrillo/db: FromPool needs a dialector of " +
	"GORM's with this pool as its Conn")

// gormConfig is what every database is opened with.
func gormConfig(log *slog.Logger) *gorm.Config {
	return &gorm.Config{
		// IgnoreRecordNotFoundError: a scoped by-ID miss (the
		// 404-not-403 contract) surfaces as ErrRecordNotFound on every
		// not-yours URL — routine control flow, not an error worth a log
		// line per hit.
		Logger: logger.New(slogWriter{log}, logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
		}),
		NowFunc: func() time.Time { return time.Now().UTC() },
		// TranslateError turns the driver's constraint errors into
		// GORM's portable sentinels — errors.Is(err,
		// gorm.ErrDuplicatedKey) is the idiom every GORM app (and every
		// model that has seen one) writes, and without this flag GORM
		// never calls the dialector's Translate at all.
		TranslateError: true,
	}
}

// Exclusive runs fn in a transaction that no other Exclusive with the
// same name runs beside, in any process. Use it to read, decide and then
// write: on SQLite one writer makes that safe in any transaction, and on
// MySQL and Postgres two requests can both read before either writes.
// dialect.Exclusive says what makes a good name.
//
// fn may run again if the database ends its transaction because of another
// one, even if it dropped the error, so it must use only tx, and must not
// call Exclusive. Use tx itself: its ConnPool field is the app's pool, as in
// a transaction of GORM's own. On SQLite a session of tx with PrepareStmt
// does not work, and GORM panics if a row is then read with Row; and if fn
// starts a transaction inside tx with a context that ends sooner, it must
// return that one's error, for GORM cannot undo it once the context has
// ended, and does not say.
//
// Use tx in one goroutine at a time, as with any transaction of GORM's. One
// inside another is a savepoint, which CreateInBatches makes too, and going
// back to it undoes what any goroutine has done since.
func (pools *DB) Exclusive(
	ctx context.Context, name string, fn func(tx *gorm.DB) error,
) error {
	return dialect.Exclusive(ctx, pools.writer, []string{name},
		func(tx dialect.Tx) error {
			session := pools.G.Session(&gorm.Session{
				NewDB: true, Context: ctx})
			work := &begun{Tx: tx}
			session.Statement.ConnPool = work
			if err := fn(session); err != nil {
				return err
			}
			return work.failure()
		})
}

// begun tells GORM, and the resolver that would otherwise send reads to
// the other pool, that its connection is in a transaction. GORM panics on
// one that is not a pointer when an app tries to end it.
type begun struct {
	dialect.Tx
	mutex  sync.Mutex
	failed error
}

func (*begun) Commit() error   { return gorm.ErrInvalidTransaction }
func (*begun) Rollback() error { return gorm.ErrInvalidTransaction }

// Fail is wholetx.Failer's.
func (tx *begun) Fail(why error) {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	if tx.failed == nil {
		tx.failed = why
	}
}

func (tx *begun) failure() error {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.failed
}

// errPrepare is because GORM keeps a prepared statement for later, and
// SQLite's belongs to the one connection that writes, which this is.
var errPrepare = errors.New("rastrillo/db: a session with PrepareStmt " +
	"cannot be used inside Exclusive on SQLite")

// preparer is a transaction that can use a statement from outside it.
type preparer interface {
	StmtContext(ctx context.Context, stmt *sql.Stmt) *sql.Stmt
}

// PrepareContext and StmtContext are for GORM's PrepareStmt. Without them
// it takes the connection for none it knows and uses the pool instead,
// outside the transaction.
func (tx *begun) PrepareContext(
	ctx context.Context, query string,
) (*sql.Stmt, error) {
	if _, ok := tx.Tx.(preparer); !ok {
		return nil, errPrepare
	}
	return tx.Tx.PrepareContext(ctx, query)
}

func (tx *begun) StmtContext(ctx context.Context, stmt *sql.Stmt) *sql.Stmt {
	if real, ok := tx.Tx.(preparer); ok {
		return real.StmtContext(ctx, stmt)
	}
	// One prepared earlier, outside. A closed statement refuses to run.
	closed, err := tx.Tx.PrepareContext(ctx, `SELECT 1`)
	if err != nil {
		return stmt
	}
	closed.Close()
	return closed
}
