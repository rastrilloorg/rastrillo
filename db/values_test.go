package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// asking is a field that uses the database as its value is written.
type asking struct {
	ask func(tx *gorm.DB) any
}

func (asking) GormDataType() string  { return "bigint" }
func (field *asking) Scan(any) error { return nil }
func (field asking) GormValue(_ context.Context, tx *gorm.DB) clause.Expr {
	return clause.Expr{SQL: "?", Vars: []any{field.ask(tx)}}
}

type invoice struct {
	ID     int64
	Number asking
}

// What a field does belongs to the transaction its row is in.
func TestAFieldWorksInTheRowsTransaction(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&invoice{}); err != nil {
			t.Fatal(err)
		}
		boom, asked := errors.New("boom"), 0
		number := asking{func(tx *gorm.DB) any {
			asked++
			// Outside the transaction it would wait for the locks in it.
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			for _, prepared := range []bool{false, true} {
				inner := tx.Session(&gorm.Session{NewDB: true,
					PrepareStmt: prepared, Context: ctx})
				made := inner.Create(&[]noted{noteOf("a"), noteOf("b")})
				changed := inner.Exec(`UPDATE noteds SET note = 'c'`)
				err := errors.Join(made.Error, changed.Error)
				if err != nil || changed.RowsAffected < 2 {
					t.Errorf("changed %d, %v", changed.RowsAffected, err)
				}
			}
			return 7
		}}
		for name, run := range transactions(t, database) {
			for at, rows := range []any{&invoice{Number: number},
				&[]invoice{{Number: number}, {Number: number}}} {
				want := int64(at + 1)
				asked = 0
				var made *gorm.DB
				var inside, after int64
				err := run(func(tx *gorm.DB) error {
					made = tx.Create(rows)
					return errors.Join(boom, tx.Model(&invoice{}).
						Count(&inside).Error)
				})
				left := notesIn(t, database)
				read := database.G.Model(&invoice{}).Count(&after).Error
				if made.Error != nil || made.RowsAffected != want ||
					int64(asked) != want || inside != want {
					t.Errorf("%s: made %d, %v, asked %d times, and there "+
						"were %d", name, made.RowsAffected, made.Error,
						asked, inside)
				}
				if left != "" || after != 0 || read != nil ||
					!errors.Is(err, boom) {
					t.Errorf("%s: there are %q and %d, %v, %v", name, left,
						after, read, err)
				}
			}
		}
	})
}

type account struct {
	ID      int64
	Deleted gorm.DeletedAt
}

// With PropagateUnscoped a query inside another sees deleted rows if that
// one does.
func TestAFieldSeesNoDeletedRows(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		err := database.G.AutoMigrate(&invoice{}, &account{})
		if err != nil {
			t.Fatal(err)
		}
		gone := account{}
		err = errors.Join(database.G.Create(&gone).Error,
			database.G.Delete(&gone).Error)
		if err != nil {
			t.Fatal(err)
		}
		seen := int64(-1)
		number := asking{func(tx *gorm.DB) any {
			err := tx.Session(&gorm.Session{NewDB: true}).
				Model(&account{}).Count(&seen).Error
			if err != nil {
				t.Error(err)
			}
			return seen
		}}
		orm := database.G.Session(&gorm.Session{PropagateUnscoped: true})
		for want, orm := range []*gorm.DB{orm, orm.Unscoped()} {
			if err := orm.Create(&invoice{Number: number}).Error; err != nil {
				t.Fatal(err)
			}
			if seen != int64(want) {
				t.Errorf("it saw %d accounts, want %d", seen, want)
			}
		}
	})
}

type code string

func (text code) GormValue(context.Context, *gorm.DB) clause.Expr {
	return clause.Expr{SQL: "UPPER(?)", Vars: []any{string(text)}}
}

type entry struct {
	ID   int64
	Code code `gorm:"size:40;default:pending"`
}

// The first row of a list is like the others, and they are as GORM has them.
func TestADefaultIsTheSameForEachRow(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&entry{}); err != nil {
			t.Fatal(err)
		}
		for _, many := range []int{1, 3} {
			for _, orm := range []*gorm.DB{database.G,
				database.G.Clauses(unlessThere)} {
				rows := make([]entry, many)
				if err := orm.Create(&rows).Error; err != nil {
					t.Fatal(err)
				}
				var read []string
				err := database.G.Raw(`SELECT code FROM entries`).
					Scan(&read).Error
				all := strings.Join(read, " ")
				if err != nil || all != strings.TrimSpace(
					strings.Repeat("pending ", many)) {
					t.Errorf("there are %q, %v, want %d", all, err, many)
				}
				database.G.Exec(`DELETE FROM entries`)
			}
		}
	})
}

// Several rows are one statement by the time their values are written, and
// what a field then adds may need them to be more.
func TestARuleThatComesTooLateIsRefused(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&parcel{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Transaction(func(tx *gorm.DB) error {
			made := tx.Create(&[]parcel{{Email: "a"},
				{Email: "b", Version: late{1, unlessThere}}})
			if !names(made.Error, "CreateClauses") ||
				made.RowsAffected != 0 {
				t.Errorf("made %d, %v", made.RowsAffected, made.Error)
			}
			return nil
		})
		var there int64
		counted := database.G.Table("parcels").Count(&there).Error
		if err == nil || counted != nil || there != 0 {
			t.Errorf("%v, and there are %d, %v", err, there, counted)
		}
		made := database.G.Clauses(unlessThere).Create(&[]parcel{
			{Email: "a"}, {Email: "b", Version: late{1, unlessThere}}})
		if made.Error != nil || made.RowsAffected != 2 {
			t.Errorf("made %d, %v, want 2", made.RowsAffected, made.Error)
		}
	})
}
