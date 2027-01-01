// Package postgrespool opens a Postgres database for an app and for
// Rastrillo's packages. It links no ORM; db/postgresdb adds GORM.
//
// It needs Postgres 15 or later, and a database whose encoding is UTF-8.
package postgrespool

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"

	"amadan.net/rastrillo/rastrillo/internal/capturemode"
	"amadan.net/rastrillo/rastrillo/internal/checkconfig"
)

const (
	// maxOpen is below Postgres's default limit of 100 connections,
	// which a few instances share. An app can change it on the pool.
	maxOpen = 20
	// maxAge moves an app to a new primary a few minutes after one takes
	// over.
	maxAge = 3 * time.Minute
	oldest = 150000
)

// Open opens the database dsn names, as a postgres:// URL or as
// key=value pairs. See OpenConfig.
// migrate.Apply needs the address of the server itself; see there.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/postgrespool: read the DSN: %w",
			err)
	}
	return OpenConfig(ctx, config)
}

// OpenConfig is Open for an app that needs settings a DSN cannot hold.
// It copies config and, whatever config or a hook in it says, has every
// connection use UTC, UTF-8 and standard strings. It connects once before
// it returns, so a wrong address fails here.
//
// Rastrillo looks for its tables where search_path says. Change that with SET
// LOCAL, or put it back before the pool has the connection again, or another
// request reads and writes the other schema's sessions and locks.
func OpenConfig(
	ctx context.Context, config *pgx.ConnConfig,
) (*sql.DB, error) {
	checkconfig.Guard("postgrespool.OpenConfig")
	if err := capturemode.NoServer(); err != nil {
		return nil, fmt.Errorf("rastrillo/postgrespool: %w", err)
	}
	config = config.Copy()
	if config.RuntimeParams == nil {
		config.RuntimeParams = map[string]string{}
	}
	for name := range config.RuntimeParams {
		if strings.EqualFold(name, "timezone") ||
			strings.EqualFold(name, "client_encoding") ||
			strings.EqualFold(name, "standard_conforming_strings") {
			delete(config.RuntimeParams, name)
		}
	}
	config.RuntimeParams["timezone"] = "UTC"
	config.RuntimeParams["client_encoding"] = "UTF8"
	config.RuntimeParams["standard_conforming_strings"] = "on"
	database := sql.OpenDB(connector{stdlib.GetConnector(*config,
		stdlib.OptionAfterConnect(settle))})
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(maxOpen)
	database.SetConnMaxLifetime(maxAge)
	if err := database.PingContext(ctx); err != nil {
		database.Close()
		return nil, fmt.Errorf("rastrillo/postgrespool: open %s: %w",
			config.Database, err)
	}
	return database, nil
}

// settle runs after a hook of the app's, and refuses a server or database
// that Rastrillo cannot use, as an address may lead to another later. The
// same settings are in the config too, so that the hook has them and a RESET
// goes back to them. pgx gives times the machine's zone, whatever the
// connection's, unless told.
func settle(ctx context.Context, conn *pgx.Conn) error {
	if err := check(ctx, conn); err != nil {
		return err
	}
	_, err := conn.Exec(ctx, `SET timezone = 'UTC';
		SET client_encoding = 'UTF8';
		SET standard_conforming_strings = on`)
	if err != nil {
		return err
	}
	conn.TypeMap().RegisterType(&pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}

func check(ctx context.Context, conn *pgx.Conn) error {
	var version int
	var encoding string
	err := conn.QueryRow(ctx, `SELECT
		current_setting('server_version_num')::int,
		current_setting('server_encoding')`).Scan(&version, &encoding)
	if err != nil {
		return err
	}
	if encoding != "UTF8" {
		return fmt.Errorf("the database stores text as %s, and Rastrillo "+
			"needs UTF8", encoding)
	}
	return supported(version)
}

func supported(version int) error {
	if version < oldest {
		return fmt.Errorf("the server is Postgres %d, and Rastrillo needs "+
			"%d or later", version/10000, oldest/10000)
	}
	return nil
}

// connector and marked let dialect.Of know the pool.
type connector struct{ driver.Connector }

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

func (marked) RastrilloDialect() string { return "postgres" }
