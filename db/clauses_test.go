package db_test

import (
	"context"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"amadan.net/rastrillo/rastrillo/db"
)

// newest is a field that brings its own rule: an old message does not undo a
// newer one.
type newest int64

func (newest) CreateClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{clause.OnConflict{
		Columns:   []clause.Column{{Name: "email"}},
		DoUpdates: clause.AssignmentColumns([]string{"version"}),
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
			SQL: "letters.version < excluded.version"}}},
	}}
}

type letter struct {
	ID      int64
	Email   string `gorm:"size:100;uniqueIndex"`
	Version newest
}

// first is a field with the rule that the first row stays.
type first string

func (first) CreateClauses(*schema.Field) []clause.Interface {
	return []clause.Interface{unlessThere}
}

type stamp struct {
	ID    int64
	Email first `gorm:"size:100;uniqueIndex"`
}

func TestAFieldMayHaveACondition(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&letter{}); err != nil {
			t.Fatal(err)
		}
		insert := database.G.Exec(`INSERT INTO letters (email, version)
			VALUES ('a', 12)`)
		if insert.Error != nil {
			t.Fatal(insert.Error)
		}
		for _, late := range []any{&letter{Email: "a", Version: 11},
			&[]letter{{Email: "a", Version: 11}, {Email: "a", Version: 10}},
		} {
			err := database.G.Create(late).Error
			if refused := err != nil; refused !=
				(database.G.Name() == "mysql") {
				t.Errorf("err = %v", err)
			}
		}
		var read letter
		err := database.G.First(&read, "email = ?", "a").Error
		if err != nil || read.Version != 12 {
			t.Errorf("read %d, %v, want 12", read.Version, err)
		}
	})
}

func TestAFieldMayLeaveARowAsItIs(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&stamp{}); err != nil {
			t.Fatal(err)
		}
		if made := database.G.Create(&stamp{Email: "b"}); made.Error != nil ||
			made.RowsAffected != 1 {
			t.Fatalf("made %d, %v", made.RowsAffected, made.Error)
		}
		again := database.G.Create(&stamp{Email: "b"})
		if again.Error != nil || again.RowsAffected != 0 {
			t.Errorf("made %d, %v, want none", again.RowsAffected,
				again.Error)
		}
		list := []stamp{{Email: "a"}, {Email: "b"}, {Email: "c"}}
		made := database.G.Create(&list)
		if made.Error != nil || made.RowsAffected != 2 {
			t.Errorf("made %d, %v, want 2", made.RowsAffected, made.Error)
		}
		for at, one := range list {
			var read stamp
			err := database.G.First(&read, "email = ?", one.Email).Error
			if err != nil || at != 1 && read.ID != one.ID ||
				at == 1 && one.ID != 0 {
				t.Errorf("%s was told id %d and has %d, %v", one.Email,
					one.ID, read.ID, err)
			}
		}
	})
}

// late is a field that adds its rule only as its value is written.
type late struct {
	number int64
	rule   clause.Interface
}

func (late) GormDataType() string  { return "bigint" }
func (value *late) Scan(any) error { return nil }
func (value late) GormValue(_ context.Context, tx *gorm.DB) clause.Expr {
	if value.rule != nil {
		tx.Statement.AddClause(value.rule)
	}
	return clause.Expr{SQL: "?", Vars: []any{value.number}}
}

type parcel struct {
	ID      int64
	Email   string `gorm:"size:100;uniqueIndex"`
	Version late
}

// tenant is a field that sets itself, and counts how often it is asked to.
type tenant int64

type setTenant struct{ field *schema.Field }

func (tenant) CreateClauses(field *schema.Field) []clause.Interface {
	return []clause.Interface{setTenant{field}}
}

func (setTenant) Name() string               { return "" }
func (setTenant) Build(clause.Builder)       {}
func (setTenant) MergeClause(*clause.Clause) {}
func (set setTenant) ModifyStatement(stmt *gorm.Statement) {
	calls, _ := stmt.Settings.Load("test:calls")
	count, _ := calls.(*int)
	if count != nil {
		*count++
	}
	stmt.SetColumn(set.field.DBName, tenant(7), true)
}

type desk struct {
	ID     int64
	Email  string `gorm:"size:100;uniqueIndex"`
	Tenant tenant
}

// GORM asks a model's fields once for each Create, with all of its rows.
func TestAFieldMayChangeTheRows(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&desk{}); err != nil {
			t.Fatal(err)
		}
		for _, orm := range []*gorm.DB{database.G,
			database.G.Clauses(unlessThere).Session(&gorm.Session{})} {
			for _, rows := range []any{&desk{Email: "a"},
				&[]desk{{Email: "b"}, {Email: "c"}}} {
				calls := 0
				err := orm.Set("test:calls",
					&calls).Create(rows).Error
				if err != nil || calls != 1 {
					t.Errorf("asked %d times, %v, want once", calls, err)
				}
			}
			var there int64
			err := database.G.Model(&desk{}).Where("tenant = 7").
				Count(&there).Error
			if err != nil || there != 3 {
				t.Errorf("there are %d, %v, want 3", there, err)
			}
			database.G.Exec(`DELETE FROM desks`)
		}
	})
}

type customer struct {
	ID   int64
	Name string `gorm:"size:40"`
}

type purchase struct {
	ID         int64
	CustomerID int64
	Customer   *customer
	Also       []*customer `gorm:"many2many:purchase_customers"`
}

// Looking at the SQL of what cannot be done does nothing to the rest.
func TestADryRunLeavesTheTransaction(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		for name, run := range transactions(t, database) {
			err := run(func(tx *gorm.DB) error {
				err := tx.Create(new(noteOf("a"))).Error
				tx.ToSQL(func(tx *gorm.DB) *gorm.DB {
					return tx.Clauses(onlyIf()).Create(&member{Email: "a"})
				})
				why := tx.Session(&gorm.Session{DryRun: true}).
					Clauses(onlyIf()).
					Create(&[]member{{Email: "a"}, {Email: "b"}}).Error
				if on := database.G.Name() == "mysql"; on != (why != nil) ||
					on && !names(why, "only on a condition") {
					t.Errorf("%s: a dry run gave %v", name, why)
				}
				return err
			})
			var made int64
			read := database.G.Model(&member{}).Count(&made).Error
			if left := notesIn(t, database); err != nil || left != "a" ||
				read != nil || made != 0 {
				t.Errorf("%s: there are %q and %d, %v, %v", name, left, made,
					err, read)
			}
		}
	})
}

// GORM says which row is no row, and must not panic, for that would keep the
// connection.
func TestARowOfAListMayBeNil(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		for _, orm := range []*gorm.DB{database.G,
			database.G.Clauses(unlessThere).Session(&gorm.Session{})} {
			for _, list := range [][]*member{{nil, {Email: "a"}},
				{{Email: "b"}, nil}} {
				if err := orm.Create(list).Error; err == nil {
					t.Error("err = nil")
				}
			}
		}
		var there int64
		err := database.G.Model(&member{}).Count(&there).Error
		if err != nil || there != 0 {
			t.Errorf("there are %d, %v", there, err)
		}
	})
}

// The database's own result has the same count as GORM's.
func TestAResultCountsAllTheRows(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return // GORM has none where rows are returned
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		if err := database.G.Create(&member{Email: "c"}).Error; err != nil {
			t.Fatal(err)
		}
		result := gorm.WithResult()
		list := []member{{Email: "a"}, {Email: "b"}, {Email: "c"}}
		err := database.G.Clauses(unlessThere, result).Create(&list).Error
		if err != nil {
			t.Fatal(err)
		}
		if count, err := result.Result.RowsAffected(); err != nil ||
			count != 2 || result.RowsAffected != 2 {
			t.Errorf("it counts %d and %d, %v, want 2", count,
				result.RowsAffected, err)
		}
		if id, err := result.Result.LastInsertId(); err == nil {
			t.Errorf("three rows have one id, %d", id)
		}
	})
}
