// Package mysqlpool opens a MySQL database for an app and for
// Rastrillo's packages. It links no ORM; db/mysqldb adds GORM.
//
// It needs MySQL 8.0.17 or later. MariaDB is refused: it lacks the
// collation that compares text byte for byte. InnoDB's pages must be 16 KB
// or more, as they are unless a server was set up otherwise, for indexes to
// hold Rastrillo's keys. A binary log must be of rows, also as it usually is.
package mysqlpool

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/internal/capturemode"
	"amadan.net/rastrillo/rastrillo/internal/checkconfig"
)

const (
	// maxOpen is below MySQL's default limit of 151 connections, which a
	// few instances share. An app can change it on the pool.
	maxOpen = 20
	// maxAge retires a connection before a server, or a proxy in front
	// of it, drops it for being idle, and moves an app to a new primary
	// a few minutes after one takes over.
	maxAge = 3 * time.Minute
)

// Open opens the database dsn names, in go-sql-driver/mysql's form:
// user:password@tcp(host:3306)/name. See OpenConfig.
// migrate.Apply needs the address of the server itself; see there.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/mysqlpool: read the DSN: %w", err)
	}
	return OpenConfig(ctx, config)
}

// OpenConfig is Open for an app that needs settings a DSN cannot hold.
// It copies config and, whatever config says, has every connection use
// UTC, UTF-8, strict mode, InnoDB and autocommit, and count the rows an
// UPDATE matches, not only those it changes. Other SQL modes are kept, and
// so is the isolation level, unless it is READ UNCOMMITTED. A BeforeConnect
// hook may change where and as whom to connect; it must leave ParseTime,
// Loc, ClientFoundRows, ColumnsWithAlias and RejectReadOnly alone. It
// connects once before it returns, so a wrong address fails here.
//
// With MultiStatements, send statements that write with ExecContext. QueryRow
// cannot report that a later one failed if the first finds no row.
//
// If the server ends a transaction, for a deadlock say, nothing more can be
// done in it, and its Commit fails, even if the app has dropped the error.
//
// Rastrillo looks for its tables in the database a connection is in. After a
// USE, put back the one it had before the pool has the connection again, or
// another request reads and writes the other's sessions and locks.
//
// An INSERT with ON DUPLICATE KEY UPDATE that changes nothing counts as a row
// too, so it cannot tell whether the row is new. LAST_INSERT_ID can, or GORM's
// DoNothing.
func OpenConfig(ctx context.Context, config *mysql.Config) (*sql.DB, error) {
	checkconfig.Guard("mysqlpool.OpenConfig")
	if err := capturemode.NoServer(); err != nil {
		return nil, fmt.Errorf("rastrillo/mysqlpool: %w", err)
	}
	if config.DBName == "" {
		return nil, errors.New("rastrillo/mysqlpool: the DSN has no " +
			"database name; it goes after the last slash")
	}
	config = config.Clone()
	if err := settle(config); err != nil {
		return nil, err
	}
	inner, err := mysql.NewConnector(config)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/mysqlpool: %w", err)
	}
	database := sql.OpenDB(connector{inner})
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(maxOpen)
	database.SetConnMaxLifetime(maxAge)
	if err := database.PingContext(ctx); err != nil {
		database.Close()
		return nil, fmt.Errorf("rastrillo/mysqlpool: open %s: %w",
			config.DBName, err)
	}
	return database, nil
}

// settle is what the driver does for itself, not the server.
func settle(config *mysql.Config) error {
	config.ParseTime = true
	config.Loc = time.UTC
	config.ClientFoundRows = true
	// GORM would find none of a model's fields, and say nothing.
	config.ColumnsWithAlias = false
	// It has database/sql run everything again, also what was saved before
	// the server refused to write. See conn.heard.
	config.RejectReadOnly = false
	return config.Apply(mysql.Charset("utf8mb4", "utf8mb4_0900_bin"))
}

// settings runs on every new connection, after all that the DSN and a hook
// of the app's have set, so none of it can be undone. Without autocommit a
// change is not saved by its own statement, and rows read as another
// transaction left them for now may never have been.
const settings = `SET NAMES utf8mb4 COLLATE utf8mb4_0900_bin,
	SESSION time_zone = '+00:00', SESSION autocommit = 1,
	SESSION completion_type = 'NO_CHAIN',
	SESSION default_storage_engine = 'InnoDB',
	SESSION sql_select_limit = 18446744073709551615,
	SESSION sql_auto_is_null = 0,
	SESSION transaction_isolation = IF(@@transaction_isolation =
		'READ-UNCOMMITTED', 'READ-COMMITTED', @@transaction_isolation),
	SESSION sql_mode = CONCAT(@@sql_mode, ',STRICT_TRANS_TABLES')`

// supported refuses a server older than the utf8mb4_0900_bin collation, or
// with pages of less than page bytes.
func supported(version string, page int) error {
	if strings.Contains(strings.ToLower(version), "mariadb") {
		return fmt.Errorf("the server is MariaDB (%s), and Rastrillo "+
			"needs MySQL 8.0.17 or later", version)
	}
	var major, minor, patch int
	read, _ := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch)
	if read < 3 || major < 8 || major == 8 && minor == 0 && patch < 17 {
		return fmt.Errorf("the server is MySQL %q, and Rastrillo needs "+
			"8.0.17 or later", version)
	}
	if page < 16384 {
		return fmt.Errorf("InnoDB's pages are %d bytes, and Rastrillo needs "+
			"16384 or more", page)
	}
	return nil
}

// connector settles each connection, and refuses a server that Rastrillo
// cannot use, as an address may lead to another later. With marked it lets
// dialect.Of know the pool.
type connector struct{ driver.Connector }

func (from connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := from.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	timeouts, err := start(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("rastrillo/mysqlpool: settle a "+
			"connection: %w", err)
	}
	return patient(conn, timeouts), nil
}

// start checks and settles a new connection, and says whether a lock that
// takes too long ends a transaction there.
func start(ctx context.Context, conn driver.Conn) (timeouts bool, err error) {
	able, ok := conn.(interface {
		driver.ExecerContext
		driver.QueryerContext
	})
	if !ok {
		return false, errors.New("the driver cannot run a statement")
	}
	rows, err := able.QueryContext(ctx, `SELECT VERSION(),
		CAST(@@innodb_page_size AS CHAR),
		CAST(@@innodb_rollback_on_timeout AS CHAR)`, nil)
	if err != nil {
		return false, err
	}
	is, none := make([]driver.Value, 3), make([]driver.Value, 3)
	err = rows.Next(is)
	// What it read into is the driver's, for the next.
	version, bytes := fmt.Sprintf("%s", is[0]), fmt.Sprintf("%s", is[1])
	timeouts = fmt.Sprintf("%s", is[2]) == "1"
	if err == nil && rows.Next(none) != io.EOF { // or Close may wait for it
		err = errors.New("the server did not say what it is")
	}
	if err := errors.Join(err, rows.Close()); err != nil {
		return false, err
	}
	page, err := strconv.Atoi(bytes)
	if err == nil {
		err = supported(version, page)
	}
	if err == nil {
		_, err = able.ExecContext(ctx, settings, nil)
	}
	return timeouts, err
}

func (from connector) Driver() driver.Driver {
	return marked{from.Connector.Driver(), from}
}

type marked struct {
	driver.Driver
	from driver.Connector
}

// RastrilloConnector is how migrate gets connections nobody has used.
func (is marked) RastrilloConnector() driver.Connector {
	return is.from
}

func (marked) RastrilloDialect() string { return "mysql" }
