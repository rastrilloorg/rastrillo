package db_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// Without a model, too, and a map may be nil as a slice was made with them.
func TestMapsWithNothingInThemAreAllMade(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&ticket{}); err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		orm := database.G.WithContext(ctx)
		empty := []map[string]any{{}, {}, {}}
		none := make([]map[string]any, 3)
		made := orm.Table("tickets").Create(&empty)
		var there int64
		err := orm.Model(&ticket{}).Count(&there).Error
		if made.Error != nil || err != nil || there != 3 {
			t.Errorf("%v, and there are %d, %v", made.Error, there, err)
		}
		if err := orm.Model(&ticket{}).Create(&none).Error; err != nil {
			t.Fatal(err)
		}
		told := map[any]bool{}
		for _, one := range none {
			err := orm.First(new(ticket), "id = ?", one["id"]).Error
			if told[one["id"]] = true; err != nil {
				t.Errorf("a map was told %v, %v", one, err)
			}
		}
		err = orm.Model(&ticket{}).Count(&there).Error
		if err != nil || there != 6 || len(told) != 3 {
			t.Errorf("there are %d, %v, and %d are told", there, err,
				len(told))
		}
	})
}

// All the rows of one Create have the same time, however they are sent.
func TestSeveralRowsHaveOneTime(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&tracked{}); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		orm := database.G.Session(&gorm.Session{NowFunc: func() time.Time {
			now = now.Add(time.Hour)
			return now
		}})
		for _, orm := range []*gorm.DB{orm, orm.Clauses(unlessThere)} {
			list := []tracked{{Name: "a"}, {Name: "b"}}
			if err := orm.Create(&list).Error; err != nil {
				t.Fatal(err)
			}
			if !list[0].UpdatedAt.Equal(list[1].UpdatedAt) {
				t.Errorf("made at %v and %v", list[0].UpdatedAt,
					list[1].UpdatedAt)
			}
		}
	})
}

type order struct {
	ID       int64
	MemberID int64
	Member   member
}

// Create makes what a row belongs to first, and must refuse before that.
func TestARefusedUpsertLeavesNothing(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return
		}
		if err := database.G.AutoMigrate(&member{}, &order{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Transaction(func(tx *gorm.DB) error {
			err := tx.Clauses(clause.OnConflict{UpdateAll: true,
				Where: clause.Where{Exprs: []clause.Expression{
					clause.Expr{SQL: "id > 1"}}},
			}).Create(&order{Member: member{Email: "a"}}).Error
			if err == nil {
				t.Error("it was not refused")
			}
			return nil
		})
		var there int64
		counted := database.G.Model(&member{}).Count(&there).Error
		if err == nil || counted != nil || there != 0 {
			t.Errorf("%v, and there are %d, %v", err, there, counted)
		}
	})
}

// A server has room for so many prepared statements, for all its apps.
func TestPreparedRowsDoNotAddUp(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		prepared := func() (count int) {
			var name string
			err := database.Writer().QueryRow(`SHOW GLOBAL STATUS LIKE
				'Prepared_stmt_count'`).Scan(&name, &count)
			if err != nil {
				t.Fatal(err)
			}
			return count
		}
		list, more := make([]member, 200), make([]member, 200)
		for at := range list {
			list[at].Email = strconv.Itoa(at)
			more[at].Email = "more " + strconv.Itoa(at)
		}
		orm := database.G.Session(&gorm.Session{PrepareStmt: true})
		err := orm.Transaction(func(tx *gorm.DB) error {
			before := prepared()
			err := tx.Clauses(unlessThere).Create(&list).Error
			one := tx.CreateInBatches(more, 1).Error
			// Other packages' tests may use the same server.
			if more := prepared() - before; more > 100 {
				t.Errorf("%d more statements are prepared", more)
			}
			return errors.Join(err, one)
		})
		if err != nil {
			t.Error(err)
		}
	})
}
