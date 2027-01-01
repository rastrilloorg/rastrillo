package db_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"maps"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/db/postgresdb"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// told runs one function when its statement is written, and another when
// that is about to be sent.
type told struct {
	text        string
	first, then func()
}

type sent told

func (told) GormDataType() string { return "string" }
func (text *told) Scan(any) error { return nil }
func (text told) GormValue(context.Context, *gorm.DB) clause.Expr {
	if text.first != nil {
		text.first()
	}
	return clause.Expr{SQL: "?", Vars: []any{sent(text)}}
}

func (text sent) Value() (driver.Value, error) {
	if text.then != nil {
		text.then()
	}
	return text.text, nil
}

type noted struct {
	ID   int64
	Note told `gorm:"size:40"`
}

func noteOf(text string) noted { return noted{Note: told{text: text}} }

// theServer is the database a test of servers has.
func theServer(t *testing.T, test func(t *testing.T, database *db.DB)) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "sqlite" {
			return // rows are not sent one at a time there
		}
		if err := database.G.AutoMigrate(&noted{}); err != nil {
			t.Fatal(err)
		}
		test(t, database)
	})
}

// notesIn is the notes there are, which it deletes.
func notesIn(t *testing.T, database *db.DB) string {
	t.Helper()
	var notes []string
	err := database.G.Raw(`SELECT note FROM noteds ORDER BY id`).
		Scan(&notes).Error
	gone := database.G.Exec(`DELETE FROM noteds`).Error
	if err != nil || gone != nil {
		t.Fatal(err, gone)
	}
	return strings.Join(notes, " ")
}

// fill runs work in a Go migration, and says if it is in the ledger.
func fill(database *db.DB, work func(*gorm.DB) error) (bool, error) {
	on, adapt := dialect.MySQL, mysqldb.Migration
	if database.G.Name() == "postgres" {
		on, adapt = dialect.Postgres, postgresdb.Migration
	}
	pool := database.Writer()
	err := applyGo(pool, on, migrate.Migration{ID: "app/0001_notes",
		Fn: adapt(work)})
	count := 0
	again := pool.QueryRow(`SELECT COUNT(*) FROM rastrillo_migrations`).
		Scan(&count)
	_, forget := pool.Exec(`DELETE FROM rastrillo_migrations`)
	if again != nil || forget != nil {
		return false, errors.Join(err, again, forget)
	}
	return count > 0, err
}

// Rows that are sent one at a time are still made together or not at all.
// When one fails, a transaction round them that goes on saves nothing.
func TestNoRowIsLeftOfSeveralThatFail(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for name, run := range transactions(t, database) {
			for _, how := range []string{"too long", "too late", "ended",
				"beside another"} {
				t.Run(name+" "+how, func(t *testing.T) {
					ran := false
					err := run(func(tx *gorm.DB) error {
						oneFails(t, tx, how)
						tx.Create(new(noteOf("after")))
						ran = true
						return nil
					})
					if !ran {
						t.Fatal(err)
					}
					if left := notesIn(t, database); err == nil || left != "" {
						t.Errorf("there are %q, %v", left, err)
					}
				})
			}
		}
	})
}

// CreateInBatches is several statements too, for which GORM has a savepoint.
// The last batch here is of one row.
func TestNoBatchIsLeftOfSeveralThatFail(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for name, run := range transactions(t, database) {
			t.Run(name, func(t *testing.T) {
				err := run(func(tx *gorm.DB) error {
					err := tx.Clauses(unlessThere).CreateInBatches([]noted{
						noteOf("a"), noteOf("b"),
						noteOf(strings.Repeat("c", 41))}, 2).Error
					if err == nil {
						t.Error("nothing failed")
					}
					return tx.Create(new(noteOf("after"))).Error
				})
				if left := notesIn(t, database); err != nil ||
					left != "after" {
					t.Errorf("there are %q, %v", left, err)
				}
			})
		}
	})
}

// transactions are the ways an app may be in one.
func transactions(
	t *testing.T, database *db.DB,
) map[string]func(work func(*gorm.DB) error) error {
	preparing := &gorm.Session{PrepareStmt: true}
	all := map[string]func(work func(*gorm.DB) error) error{
		"transaction": func(work func(*gorm.DB) error) error {
			return database.G.Transaction(work)
		},
		"exclusive": func(work func(*gorm.DB) error) error {
			return database.Exclusive(t.Context(), "notes", work)
		},
		"migration": func(work func(*gorm.DB) error) error {
			recorded, err := fill(database, work)
			if recorded != (err == nil) {
				t.Errorf("in the ledger: %t, but err = %v", recorded, err)
			}
			return err
		},
	}
	for name, run := range maps.Clone(all) {
		all["prepared "+name] = func(work func(*gorm.DB) error) error {
			return run(func(tx *gorm.DB) error {
				return work(tx.Session(preparing))
			})
		}
	}
	all["all prepared"] = func(work func(*gorm.DB) error) error {
		return database.G.Session(preparing).Transaction(work)
	}
	return all
}

// oneFails makes some rows of which the second fails.
func oneFails(t *testing.T, tx *gorm.DB, how string) {
	ctx, cancel := context.WithCancel(tx.Statement.Context)
	defer cancel()
	second := noteOf(strings.Repeat("a", 41))
	switch how {
	case "too late":
		second = noted{Note: told{text: "second", then: cancel}}
	case "ended":
		second = noted{Note: told{text: "second", first: cancel}}
	case "beside another":
		second.Note.first = func() {
			err := tx.Clauses(unlessThere).Create([]noted{noteOf("other"),
				noteOf("another")}).Error
			if err != nil {
				t.Error(err)
			}
		}
	}
	made := tx.WithContext(ctx).Clauses(unlessThere).
		Create([]noted{noteOf("first"), second})
	if made.Error == nil || made.RowsAffected != 0 {
		t.Errorf("made %d, %v", made.RowsAffected, made.Error)
	}
}

// A savepoint of the app's own is still good on Postgres, as it is after
// any other error.
func TestASavepointOutlivesRowsThatFail(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return
		}
		err := database.G.Transaction(func(tx *gorm.DB) error {
			inner := tx.Transaction(func(tx *gorm.DB) error {
				oneFails(t, tx, "ended")
				return errors.New("boom")
			})
			if inner == nil {
				t.Error("nothing failed")
			}
			return tx.Create(new(noteOf("after"))).Error
		})
		if left := notesIn(t, database); err != nil || left != "after" {
			t.Errorf("there are %q, %v", left, err)
		}
	})
}

type parent struct {
	ID       int64
	Children []child
}

type child struct {
	ID       int64
	ParentID int64
	Name     told `gorm:"size:40"`
}

// An app runs its transaction again if dialect.Retryable says so, and GORM
// ends one of its own by itself.
func TestADeadlockAmongSeveralRowsIsRetryable(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		collide := servertest.Deadlock(t, database.Writer())
		var inside *gorm.DB
		err := database.G.Callback().Create().Before("gorm:create").
			Register("test:inside", func(tx *gorm.DB) { inside = tx })
		if err != nil {
			t.Fatal(err)
		}
		again := noteOf("second")
		again.Note.first = func() {
			inside.AddError(collide(t.Context(),
				inside.Statement.ConnPool.(dialect.Tx)))
		}
		result := gorm.WithResult()
		made := database.G.Clauses(unlessThere, result).
			Create([]noted{noteOf("first"), again})
		if !dialect.Retryable(made.Error) ||
			!dialect.Retryable(result.Error) {
			t.Errorf("err = %v and %v, want one to try again for",
				made.Error, result.Error)
		}
		if left := notesIn(t, database); left != "" {
			t.Errorf("there are %q", left)
		}
	})
}

// GORM makes what belongs to a row in the row's own transaction.
func TestWhyTheRowsOfAnotherFailedIsKept(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		err := database.G.AutoMigrate(&parent{}, &child{})
		if err != nil {
			t.Fatal(err)
		}
		there := parent{}
		if err := database.G.Create(&there).Error; err != nil {
			t.Fatal(err)
		}
		for _, family := range []parent{{}, there} {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			family.Children = []child{{Name: told{text: "a"}},
				{Name: told{text: "b", first: cancel}}}
			err := database.G.WithContext(ctx).Save(&family).Error
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want why", err)
			}
		}
		var parents, children int64
		err = errors.Join(database.G.Model(&parent{}).Count(&parents).Error,
			database.G.Model(&child{}).Count(&children).Error)
		if err != nil || parents != 1 || children != 0 {
			t.Errorf("there are %d and %d, %v", parents, children, err)
		}
	})
}
