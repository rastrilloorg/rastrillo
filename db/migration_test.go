package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/db/postgresdb"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/migrate/gormfn"
)

type word struct {
	ID   int64
	Text string
}

// A Go migration written with GORM is one transaction with its ledger row
// on a server too.
func TestAMigrationCanUseGORMOnAServer(t *testing.T) {
	on := servertest.Server()
	if on == dialect.SQLite {
		t.Skip("migrate/gormfn has SQLite's tests")
	}
	database := servertest.Open(t)
	adapt, made := mysqldb.Migration, `CREATE TABLE words (
		id INT AUTO_INCREMENT PRIMARY KEY, text TEXT)`
	if on == dialect.Postgres {
		adapt = postgresdb.Migration
		made = strings.Replace(made, "INT AUTO_INCREMENT", "SERIAL", 1)
	}
	if _, err := database.Exec(made); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	fill := func(end error) error {
		return applyGo(database, on, migrate.Migration{ID: "app/0001_go",
			Fn: adapt(func(orm *gorm.DB) error {
				added := word{Text: "é"}
				if err := orm.Create(&added).Error; err != nil {
					return err
				}
				var read word
				err := orm.First(&read, added.ID).Error
				if err != nil || read.Text != "é" {
					return fmt.Errorf("read %+v, %w", read, err)
				}
				return end
			})})
	}
	for _, end := range []error{boom, nil} {
		if err := fill(end); !errors.Is(err, end) {
			t.Fatalf("err = %v, want %v", err, end)
		}
	}
	var rows int
	err := database.QueryRow(`SELECT COUNT(*) FROM words`).Scan(&rows)
	if err != nil || rows != 1 {
		t.Errorf("%d words, %v, want 1", rows, err)
	}
	err = applyGo(database, on, migrate.Migration{ID: "app/0002_go",
		Fn: gormfn.Fn(func(*gorm.DB) error { return nil })})
	if err == nil || !strings.Contains(err.Error(), "db.Migration") {
		t.Errorf("gormfn on a server: err = %v, want where to go", err)
	}
}

func applyGo(
	database *sql.DB, on dialect.Dialect, migration migrate.Migration,
) error {
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		new(migrate.Set).On(on).Add(migration))
	return err
}
