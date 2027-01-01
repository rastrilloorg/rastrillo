package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/db/postgresdb"
	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/gormlite"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

type person struct {
	ID    int64
	Email string `gorm:"size:100;uniqueIndex"`
	Seen  time.Time
	Count int
}

// everyDB runs test on each database there is a server for.
func everyDB(t *testing.T, test func(t *testing.T, database *db.DB)) {
	t.Helper()
	ctx := context.Background()
	run := func(name string, open func(t *testing.T) (*db.DB, error)) {
		t.Run(name, func(t *testing.T) {
			database, err := open(t)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := database.Close(); err != nil {
					t.Error(err)
				}
			})
			on, err := dialect.Of(database.Writer())
			if err != nil {
				t.Fatal(err)
			}
			err = dialect.CreateLocks(ctx, database.Writer(), on)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.G.AutoMigrate(&person{}); err != nil {
				t.Fatal(err)
			}
			test(t, database)
		})
	}
	run("sqlite", func(t *testing.T) (*db.DB, error) {
		return db.Open(filepath.Join(t.TempDir(), "a.db"), slog.Default())
	})
	if os.Getenv("RASTRILLO_TEST_MYSQL") != "" {
		run("mysql", func(t *testing.T) (*db.DB, error) {
			return mysqldb.Open(ctx, servertest.MySQL(t), nil)
		})
	}
	if os.Getenv("RASTRILLO_TEST_POSTGRES") != "" {
		run("postgres", func(t *testing.T) (*db.DB, error) {
			return postgresdb.Open(ctx, servertest.Postgres(t), nil)
		})
	}
}

func TestAModelBehavesTheSameOnEveryDatabase(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		seen := time.Date(2026, 7, 1, 13, 0, 0, 0,
			time.FixedZone("Dublin", 3600))
		one := person{Email: "ada@example.com", Seen: seen}
		if err := database.G.Create(&one).Error; err != nil {
			t.Fatal(err)
		}
		var read person
		if err := database.G.First(&read, one.ID).Error; err != nil {
			t.Fatal(err)
		}
		if !read.Seen.Equal(seen) || read.Seen.Location() != time.UTC {
			t.Errorf("Seen = %v, want %v in UTC", read.Seen, seen.UTC())
		}
		err := database.G.Create(&person{Email: one.Email,
			Seen: seen}).Error
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Errorf("a second %s gave %v", one.Email, err)
		}
		err = database.G.First(&read, "email = ?", "none").Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("a missing person gave %v", err)
		}
	})
}

type visitor struct {
	ID   int64
	Gone *time.Time
}

// MySQL has no zero time, so one that may not be there is a pointer.
func TestATimeMayBeMissing(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&visitor{}); err != nil {
			t.Fatal(err)
		}
		made := visitor{}
		if err := database.G.Create(&made).Error; err != nil {
			t.Fatal(err)
		}
		var read visitor
		err := database.G.First(&read, "gone IS NULL").Error
		if err != nil || read != made {
			t.Errorf("read %v, %v, want %v", read, err, made)
		}
	})
}

func TestExclusiveWorksWithModels(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		ada := person{Email: "ada@example.com", Seen: time.Now()}
		if err := database.G.Create(&ada).Error; err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for range 20 {
			group.Go(func() {
				err := database.Exclusive(context.Background(), "people",
					func(tx *gorm.DB) error {
						var read person
						if err := tx.First(&read, ada.ID).Error; err != nil {
							return err
						}
						time.Sleep(time.Millisecond)
						read.Count++
						return tx.Save(&read).Error
					})
				if err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		err := database.Exclusive(context.Background(), "people",
			func(tx *gorm.DB) error {
				var read person
				err := errors.Join(tx.Model(&person{}).
					Where("id = ?", ada.ID).Update("count", 99).Error,
					tx.First(&read, ada.ID).Error)
				if err != nil || read.Count != 99 {
					t.Errorf("inside, count = %d, %v", read.Count, err)
				}
				return errors.New("no")
			})
		if err == nil {
			t.Error("fn's error was lost")
		}
		var read person
		if err := database.G.First(&read, ada.ID).Error; err != nil {
			t.Fatal(err)
		}
		if read.Count != 20 {
			t.Errorf("20 runs counted %d", read.Count)
		}
	})
}

// GORM's prepared statements go round the connection they are asked on,
// unless that is a transaction it knows.
func TestExclusiveKeepsPreparedStatementsInside(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		// One that the app has prepared outside, too.
		outside := database.G.Session(&gorm.Session{PrepareStmt: true})
		add := func(tx *gorm.DB) error {
			return tx.Exec(`INSERT INTO people (email, seen, count)
				VALUES ('ada@example.com', '2026-01-01', 1)`).Error
		}
		clear := func() {
			err := database.G.Exec(`DELETE FROM people`).Error
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := add(outside); err != nil {
			t.Fatal(err)
		}
		clear()
		boom := errors.New("boom")
		var added error
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		err := database.Exclusive(ctx, "people", func(tx *gorm.DB) error {
			prepared := tx.Session(&gorm.Session{PrepareStmt: true})
			if added = add(prepared); added != nil {
				return added
			}
			var inside int64
			err := prepared.Model(&person{}).Count(&inside).Error
			if err != nil || inside != 1 {
				t.Errorf("inside, %d people, %v", inside, err)
			}
			return boom
		})
		on, _ := dialect.Of(database.Writer())
		if on == dialect.SQLite {
			if added == nil || ctx.Err() != nil {
				t.Errorf("err = %v, want a refusal at once", err)
			}
		} else if !errors.Is(err, boom) || added != nil {
			t.Errorf("err = %v, %v, want fn's own", err, added)
		}
		var left int64
		if err := outside.Model(&person{}).Count(&left).Error; err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Error("a prepared statement was not undone with the rest")
		}
		if err := add(outside); err != nil {
			t.Errorf("prepared outside, afterwards: %v", err)
		}
	})
}

// hidden is a dialector that does not show its pool.
type hidden struct{ gorm.Dialector }

// shown is one that shows another than it uses.
type shown struct {
	gorm.Dialector
	Conn *sql.DB
}

// A dialector may be on something else than the pool it is given with, which
// has not the same settings, or ends.
func TestFromPoolRefusesAnotherPool(t *testing.T) {
	for name, on := range map[string]func(pool *sql.DB) gorm.Dialector{
		"another pool": func(*sql.DB) gorm.Dialector {
			return gormlite.Dialector{Conn: servertest.OpenSQLite(t)}
		},
		"a transaction": func(pool *sql.DB) gorm.Dialector {
			tx, err := pool.Begin()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tx.Rollback() })
			return gormlite.Dialector{Conn: tx}
		},
		"none to see": func(pool *sql.DB) gorm.Dialector {
			return hidden{gormlite.Dialector{Conn: pool}}
		},
		"another one shown": func(pool *sql.DB) gorm.Dialector {
			return shown{gormlite.Dialector{
				Conn: servertest.OpenSQLite(t)}, pool}
		},
	} {
		pool := servertest.OpenSQLite(t)
		if _, err := db.FromPool(pool, on(pool), nil); !names(err, "Conn") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	pool := servertest.OpenSQLite(t)
	if _, err := db.FromPool(
		pool, gormlite.Dialector{Conn: pool}, nil); err != nil {
		t.Error(err)
	}
}

// Left to itself a dialector opens a pool, which nobody would close.
func TestFromPoolLeavesNoPoolOfADialectors(t *testing.T) {
	dsn, ok := servertest.Address(t)
	if !ok {
		return
	}
	pools := func() int {
		stacks := make([]byte, 1<<20)
		stacks = stacks[:runtime.Stack(stacks, true)]
		return strings.Count(string(stacks), "connectionOpener(")
	}
	before := pools()
	open, dialector := mysqlpool.Open, gormmysql.New(gormmysql.Config{
		DSN: dsn, SkipInitializeWithVersion: true})
	if servertest.Server() == dialect.Postgres {
		open, dialector = postgrespool.Open, gormpostgres.Open(dsn)
	}
	pool, err := open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.FromPool(pool, dialector, nil); !names(err, "Conn") {
		t.Errorf("err = %v, want one that asks for a Conn", err)
	}
	for range 100 {
		if pools() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%d pools are open, and there were %d", pools(), before)
}

// The transaction is Exclusive's to end, and an app that tries hears so.
func TestExclusiveCannotBeEndedFromInside(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		on, err := dialect.Of(database.Writer())
		if err != nil {
			t.Fatal(err)
		}
		tries := 0
		try := func(end func(*gorm.DB) *gorm.DB, prepared bool) {
			tries++
			err := database.Exclusive(t.Context(), "people",
				func(tx *gorm.DB) error {
					made := tx.Create(&person{Email: fmt.Sprint(tries),
						Seen: time.Now()}).Error
					ended := end(tx.Session(&gorm.Session{NewDB: true,
						PrepareStmt: prepared}))
					if !errors.Is(ended.Error, gorm.ErrInvalidTransaction) {
						t.Errorf("try %d gave %v", tries, ended.Error)
					}
					return made
				})
			if err != nil {
				t.Errorf("try %d: %v", tries, err)
			}
		}
		for _, prepared := range []bool{false, true} {
			if prepared && on == dialect.SQLite {
				continue // refused there
			}
			try((*gorm.DB).Commit, prepared)
			try((*gorm.DB).Rollback, prepared)
		}
		var people int64
		err = database.G.Model(&person{}).Count(&people).Error
		if err != nil || people != int64(tries) {
			t.Errorf("%d people, %v, want all %d", people, err, tries)
		}
	})
}

// A DSN can have the driver put the table before each column's name, and
// GORM would then find none of a model's fields, without an error.
func TestADSNCannotHideAModelsColumns(t *testing.T) {
	dsn := servertest.MySQL(t)
	database, err := mysqldb.Open(t.Context(), dsn+
		"?columnsWithAlias=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.G.AutoMigrate(&person{}); err != nil {
		t.Fatal(err)
	}
	one := person{Email: "ada@example.com", Count: 20, Seen: time.Now()}
	if err := database.G.Create(&one).Error; err != nil {
		t.Fatal(err)
	}
	var read person
	err = database.G.First(&read, one.ID).Error
	if err != nil || read.ID != one.ID || read.Email != one.Email ||
		read.Count != 20 || read.Seen.Sub(one.Seen).Abs() > time.Second {
		t.Errorf("read %+v, %v, want %+v", read, err, one)
	}
}
