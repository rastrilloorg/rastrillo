package sqliteonly_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/apitoken"
	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/blobs"
	"amadan.net/rastrillo/rastrillo/currency/sqlmoney"
	"amadan.net/rastrillo/rastrillo/eventlog"
	"amadan.net/rastrillo/rastrillo/handoff"
	"amadan.net/rastrillo/rastrillo/oauth"
	"amadan.net/rastrillo/rastrillo/passkey"
	"amadan.net/rastrillo/rastrillo/pow"
	"amadan.net/rastrillo/rastrillo/rootcall"
	"amadan.net/rastrillo/rastrillo/roster"
	"amadan.net/rastrillo/rastrillo/secondfactor"
	"amadan.net/rastrillo/rastrillo/signin"
	"amadan.net/rastrillo/rastrillo/totp"
)

// server is a pool as db/mysqlpool or db/postgrespool opens it, to a
// server that is not there.
type server string

func (server) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("something was asked of the database")
}
func (which server) Driver() driver.Driver { return which }
func (server) Open(string) (driver.Conn, error) {
	return nil, errors.New("not used")
}
func (which server) RastrilloDialect() string { return string(which) }

// panics gives what a constructor that returns no error panics with.
func panics(run func()) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("%v", value)
		}
	}()
	run()
	return nil
}

func second[T any](_ T, err error) error { return err }

// A package that has only SQLite's SQL says so where the app is put
// together, and not at the first request.
func TestPackagesNotOnServersYetRefuseOne(t *testing.T) {
	for name, make := range map[string]func(pool *sql.DB) error{
		"apitoken": func(pool *sql.DB) error {
			return second(apitoken.New(apitoken.Config{DB: pool}))
		},
		"auth": func(pool *sql.DB) error {
			return second(auth.New(auth.Config{DB: pool, InstanceKey: "a",
				Origin: "https://a.example"}))
		},
		"blobs": func(pool *sql.DB) error {
			return panics(func() { blobs.Inline(pool) })
		},
		"eventlog": func(pool *sql.DB) error {
			return second(eventlog.Open(pool, "a"))
		},
		"eventlog.UpgradeForMoney": func(pool *sql.DB) error {
			return eventlog.UpgradeForMoney(context.Background(), pool)
		},
		"eventlog.UpgradeBoundary": func(pool *sql.DB) error {
			return second(eventlog.UpgradeBoundary(
				context.Background(), pool))
		},
		"eventlog.LocalWriter": func(pool *sql.DB) error {
			return second(eventlog.LocalWriter(context.Background(), pool))
		},
		"passkey.Sweep": func(pool *sql.DB) error {
			return passkey.Sweep(pool, time.Now())
		},
		"roster.StoredOrigin": func(pool *sql.DB) error {
			return second(roster.StoredOrigin(context.Background(), pool))
		},
		"roster.StoredPlan": func(pool *sql.DB) error {
			return second(roster.StoredPlan(context.Background(), pool))
		},
		"secondfactor.Sweep": func(pool *sql.DB) error {
			return secondfactor.Sweep(pool, time.Now())
		},
		"sqlmoney.Upgrade": func(pool *sql.DB) error {
			return sqlmoney.Upgrade(context.Background(), pool, nil)
		},
		"sqlmoney.CheckPairs": func(pool *sql.DB) error {
			return sqlmoney.CheckPairs(context.Background(), pool, nil)
		},
		"handoff": func(pool *sql.DB) error {
			return second(handoff.New(handoff.Config{DB: pool}))
		},
		"oauth": func(pool *sql.DB) error {
			return panics(func() { oauth.NewSQLStore(pool) })
		},
		"passkey": func(pool *sql.DB) error {
			return second(passkey.New(passkey.Config{DB: pool}))
		},
		"pow": func(pool *sql.DB) error {
			return panics(func() { pow.SQLNonces(pool) })
		},
		"rootcall": func(pool *sql.DB) error {
			return second(rootcall.New(rootcall.Config{DB: pool}))
		},
		"roster": func(pool *sql.DB) error {
			return second(roster.New(roster.Config{DB: pool}))
		},
		"secondfactor": func(pool *sql.DB) error {
			return second(secondfactor.New(secondfactor.Config{DB: pool}))
		},
		"signin": func(pool *sql.DB) error {
			return second(signin.New(signin.Config{DB: pool}))
		},
		"totp": func(pool *sql.DB) error {
			return second(totp.New(totp.Config{DB: pool}))
		},
	} {
		for _, on := range []string{"mysql", "postgres"} {
			pool := sql.OpenDB(server(on))
			err := make(pool)
			pool.Close()
			name, _, _ := strings.Cut(name, ".")
			if err == nil || !strings.Contains(err.Error(), name) ||
				!strings.Contains(err.Error(), "only works on SQLite") {
				t.Errorf("%s on %s: err = %v, want a refusal",
					name, on, err)
			}
		}
	}
}
