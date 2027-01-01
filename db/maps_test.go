package db_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

type graded struct {
	ID    int64
	Kind  *string `gorm:"size:40;default:standard"`
	Level string  `gorm:"size:40;not null;default:low"`
}

// What a map has nothing for gets the column's default, whichever other maps
// it is made with, and in whichever order.
func TestAMapWithoutAColumnGetsItsDefault(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&graded{}); err != nil {
			t.Fatal(err)
		}
		for _, orm := range []*gorm.DB{database.G.Table("gradeds"),
			database.G.Model(&graded{})} {
			list := []map[string]any{{"kind": "priority"}, {},
				{"kind": nil}, {"level": "high"}}
			for range 2 {
				made := orm.Session(&gorm.Session{}).Create(&list)
				if made.Error != nil || made.RowsAffected != 4 {
					t.Fatalf("made %d, %v", made.RowsAffected, made.Error)
				}
				slices.Reverse(list)
				for _, one := range list {
					delete(one, "id")
					delete(one, "@id")
				}
			}
			var read []string
			err := database.G.Raw(`SELECT CONCAT(COALESCE(kind, 'none'),
				' ', level) FROM gradeds ORDER BY id`).Scan(&read).Error
			want := []string{"priority low", "standard low", "none low",
				"standard high"}
			back := slices.Clone(want)
			slices.Reverse(back)
			if want = append(want, back...); err != nil ||
				!slices.Equal(read, want) {
				t.Errorf("there are %q, %v, want %q", read, err, want)
			}
			database.G.Exec(`DELETE FROM gradeds`)
		}
	})
}

// GORM puts the new row's id in the map, which it cannot if there is none,
// and a panic then would keep the connection.
func TestOneMapThatIsNil(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&graded{}); err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		orm := database.G.WithContext(ctx)
		create := func(row any) (err error) {
			defer func() {
				if why := recover(); why != nil {
					t.Errorf("a panic: %v", why)
				}
			}()
			return orm.Model(&graded{}).Create(row).Error
		}
		var none, given map[string]any
		if err := create(none); !errors.Is(err, gorm.ErrInvalidData) {
			t.Errorf("err = %v, want that there is no map", err)
		}
		if err := create(&given); err != nil || given["id"] == nil {
			t.Errorf("the map has %v, %v", given, err)
		}
		var there int64
		err := orm.Model(&graded{}).Count(&there).Error
		if err != nil || there != 1 {
			t.Errorf("there are %d, %v", there, err)
		}
	})
}

// Without a model there is no key to say that the row stays as it is.
func TestMapsForATableAreIgnoredIfThere(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		err := database.G.AutoMigrate(&member{}, &graded{})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []int64{2, 1, 0} {
			list := []map[string]any{{"email": "a"}, {"email": "b"}}
			if want < 2 {
				list[1]["email"] = "c"
			}
			made := database.G.Table("members").Clauses(unlessThere).
				Create(list)
			if made.Error != nil || made.RowsAffected != want {
				t.Errorf("made %d, %v, want %d", made.RowsAffected,
					made.Error, want)
			}
		}
		var there int64
		err = database.G.Model(&member{}).Count(&there).Error
		if err != nil || there != 3 {
			t.Errorf("there are %d, %v", there, err)
		}
		if database.G.Name() != "mysql" {
			return
		}
		err = database.G.Table("gradeds").Clauses(unlessThere).
			Create(map[string]any{}).Error
		if err == nil || !errors.Is(err, gorm.ErrModelValueRequired) {
			t.Errorf("err = %v, want that it needs a model", err)
		}
	})
}

type bill struct {
	ID       int64
	MemberID int64
	Member   member
}

type family struct {
	ID   int64
	Kids []kid
}

type kid struct {
	ID       int64
	FamilyID int64
}

func (*kid) BeforeCreate(tx *gorm.DB) error {
	tx.Statement.AddClause(onlyIf())
	return nil
}

func onlyIf() clause.OnConflict {
	return clause.OnConflict{UpdateAll: true, Where: clause.Where{
		Exprs: []clause.Expression{clause.Expr{SQL: "id > 1"}}}}
}

func (*bill) BeforeCreate(tx *gorm.DB) error {
	tx.Statement.AddClause(onlyIf())
	return nil
}

// lateOn has a condition added to an order when its member has been made. A
// migration's GORM has none of the app's callbacks.
func lateOn(orm *gorm.DB) error {
	create := orm.Callback().Create()
	if create.Get("test:late") != nil {
		return nil
	}
	return create.After("gorm:save_before_associations").
		Before("gorm:create").
		Register("test:late", func(tx *gorm.DB) {
			if tx.Statement.Table == "orders" {
				tx.Statement.AddClause(onlyIf())
			}
		})
}

// What a refused row belongs to may be there by then, or it may belong to one
// that is. So the transaction saves nothing, whatever the app does.
func TestAConditionAddedLateLeavesNothing(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return
		}
		err := database.G.AutoMigrate(&member{}, &bill{}, &order{},
			&family{}, &kid{})
		if err != nil {
			t.Fatal(err)
		}
		for name, run := range transactions(t, database) {
			for _, row := range []any{&bill{Member: member{Email: "a"}},
				&order{Member: member{Email: "b"}},
				&family{Kids: []kid{{}, {}}}} {
				ran := false
				err := run(func(tx *gorm.DB) error {
					err := errors.Join(lateOn(tx), tx.Create(row).Error)
					ran = err != nil &&
						strings.Contains(err.Error(), "only on a condition")
					return nil
				})
				left := 0
				for _, table := range []string{"members", "families",
					"bills", "orders", "kids"} {
					var there int64
					counted := database.G.Table(table).Count(&there).Error
					if left += int(there); counted != nil {
						t.Error(counted)
					}
				}
				if !ran || err == nil || left != 0 {
					t.Errorf("%s of %T: refused: %t, %v, and there are %d",
						name, row, ran, err, left)
				}
				database.G.Exec(`DELETE FROM members`)
				database.G.Exec(`DELETE FROM families`)
			}
		}
	})
}
