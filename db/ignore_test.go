package db_test

import (
	"testing"
	"time"

	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

// MySQL leaves out what INSERT IGNORE ignores, and gives the id of the first
// row it did make.
func TestIgnoredRowsAreNotToldAnId(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		for _, modifier := range []string{"IGNORE", "low_priority ignore"} {
			for there := range 3 {
				list := []member{{Email: "a"}, {Email: "b"}, {Email: "c"}}
				maps := []map[string]any{{"email": "d"}, {"email": "e"},
					{"email": "f"}}
				err := database.G.Create(&[]member{{Email: list[there].Email},
					{Email: maps[there]["email"].(string)}}).Error
				if err != nil {
					t.Fatal(err)
				}
				orm := database.G.Clauses(clause.Insert{Modifier: modifier}).
					Session(&gorm.Session{})
				made := orm.Create(&list)
				also := orm.Model(&member{}).Create(&maps)
				if made.Error != nil || made.RowsAffected != 2 ||
					also.Error != nil || also.RowsAffected != 2 {
					t.Errorf("made %d, %v, and %d, %v", made.RowsAffected,
						made.Error, also.RowsAffected, also.Error)
				}
				for at := range 3 {
					told, _ := maps[at]["id"].(int64)
					if at == there {
						if told != 0 || list[at].ID != 0 {
							t.Errorf("one that was there was told %d, %d",
								list[at].ID, told)
						}
						continue
					}
					isMember(t, database, list[at].ID, list[at].Email)
					isMember(t, database, told, maps[at]["email"].(string))
				}
				database.G.Exec(`DELETE FROM members`)
			}
		}
	})
}

func isMember(t *testing.T, database *db.DB, id int64, email string) {
	t.Helper()
	var read member
	err := database.G.First(&read, "email = ?", email).Error
	if err != nil || read.ID != id {
		t.Errorf("%s was told id %d and has %d, %v", email, id, read.ID, err)
	}
}

// MySQL keeps milliseconds by default and Postgres microseconds, and what an
// app has in hand is to be what it will read.
func TestATimeIsAsTheDatabaseKeepsIt(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		keepsTimes(t, database.G)
	})
	if servertest.Server() != dialect.MySQL {
		return
	}
	pool, err := mysqlpool.Open(t.Context(), servertest.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	whole := 0
	database, err := db.FromPool(pool, gormmysql.New(gormmysql.Config{
		Conn: pool, SkipInitializeWithVersion: true,
		DefaultDatetimePrecision: &whole}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	keepsTimes(t, database.G)
}

func keepsTimes(t *testing.T, orm *gorm.DB) {
	t.Helper()
	if err := orm.AutoMigrate(&tracked{}); err != nil {
		t.Fatal(err)
	}
	sameTimes(t, orm)
}

func sameTimes(t *testing.T, orm *gorm.DB) {
	t.Helper()
	for range 5 {
		made, read := tracked{Name: "a"}, tracked{}
		if err := orm.Create(&made).Error; err != nil {
			t.Fatal(err)
		}
		err := orm.First(&read, made.ID).Error
		if err != nil || !read.UpdatedAt.Equal(made.UpdatedAt) ||
			made.UpdatedAt.Location() != time.UTC {
			t.Errorf("it has %v and reads %v, %v", made.UpdatedAt,
				read.UpdatedAt, err)
		}
	}
}
