package db_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// event has a key of its own, and MySQL counts no ids for it.
type event struct {
	ID string `gorm:"primaryKey;size:40"`
}

type member struct {
	ID    int64
	Email string `gorm:"size:100;uniqueIndex"`
	Count int
}

var unlessThere = clause.OnConflict{DoNothing: true}

// An app that hears of something twice acts on it when the row is new.
func TestARowThatWasThereIsNotCounted(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&event{}, &member{}); err != nil {
			t.Fatal(err)
		}
		credit := 0
		for range 3 {
			err := database.Exclusive(t.Context(), "events",
				func(tx *gorm.DB) error {
					made := tx.Clauses(unlessThere).Create(&event{"paid-7"})
					if made.RowsAffected == 1 {
						credit++
					}
					return made.Error
				})
			if err != nil {
				t.Fatal(err)
			}
		}
		if credit != 1 {
			t.Errorf("the event counted %d times", credit)
		}
		ada := member{Email: "ada@example.com", Count: 1}
		again := member{Email: ada.Email, Count: 2}
		for _, one := range []struct {
			who  *member
			want int64
		}{{&ada, 1}, {&again, 0}} {
			made := database.G.Clauses(unlessThere).Create(one.who)
			if made.Error != nil || made.RowsAffected != one.want {
				t.Errorf("made %d, %v, want %d", made.RowsAffected,
					made.Error, one.want)
			}
		}
		// An update that finds its row and changes nothing does count.
		same := database.G.Model(&ada).Update("count", 1)
		if same.Error != nil || same.RowsAffected != 1 {
			t.Errorf("updated %d, %v", same.RowsAffected, same.Error)
		}
	})
}

func TestOfSeveralRowsOnlyTheNewAreCounted(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&event{}, &member{}); err != nil {
			t.Fatal(err)
		}
		if err := database.G.Create(&event{"two"}).Error; err != nil {
			t.Fatal(err)
		}
		for _, conflict := range []clause.OnConflict{unlessThere,
			{UpdateAll: true}} {
			made := database.G.Clauses(conflict).Create([]event{
				{"one"}, {"two"}, {"three"}})
			if made.Error != nil || made.RowsAffected != 2 {
				t.Errorf("made %d, %v, want 2", made.RowsAffected, made.Error)
			}
			err := database.G.Delete(&event{}, "id <> ?", "two").Error
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := database.G.Create(&member{Email: "b"}).Error; err != nil {
			t.Fatal(err)
		}
		people := []*member{{Email: "a"}, {Email: "b"}, {Email: "c"}}
		made := database.G.Clauses(unlessThere).Create(people)
		if made.Error != nil || made.RowsAffected != 2 {
			t.Errorf("made %d, %v, want 2", made.RowsAffected, made.Error)
		}
		if database.G.Name() == "sqlite" {
			return // GORM tells the one that was there another's id
		}
		sameIDs(t, database, *people[0], *people[2])
		if people[1].ID != 0 {
			t.Errorf("the one that was there was told id %d", people[1].ID)
		}
	})
}

// sameIDs is whether each of people was told the id its row has.
func sameIDs(t *testing.T, database *db.DB, people ...member) {
	t.Helper()
	for _, one := range people {
		var read member
		err := database.G.First(&read, "email = ?", one.Email).Error
		if err != nil || one.ID == 0 || read.ID != one.ID {
			t.Errorf("%s was told id %d and has %d, %v", one.Email, one.ID,
				read.ID, err)
		}
	}
}

// Of rows that are made or changed, each is told the id of its own.
func TestAnUpsertIsToldTheRightIDs(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		upsert := func(members any) error {
			made := database.G.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "email"}},
				DoUpdates: clause.AssignmentColumns([]string{"count"}),
			}).Create(members)
			want := int64(1)
			if list, ok := members.(*[]member); ok {
				want = int64(len(*list))
			}
			if made.RowsAffected != want {
				t.Errorf("it counts %d rows, want %d", made.RowsAffected, want)
			}
			return made.Error
		}
		members := []member{{Email: "a"}, {Email: "b"}}
		if err := upsert(&members); err != nil {
			t.Fatal(err)
		}
		sameIDs(t, database, members...)
		members = []member{{Email: "c"}, {Email: "b", Count: 2}, {Email: "d"},
			{Email: "a", Count: 3}}
		if err := upsert(&members); err != nil {
			t.Fatal(err)
		}
		sameIDs(t, database, members...)
		for range 2 { // the second time, nothing changes
			one := member{Email: "b", Count: 4}
			if err := upsert(&one); err != nil {
				t.Fatal(err)
			}
			sameIDs(t, database, one)
		}
	})
}

type team struct {
	ID      int64
	Name    string `gorm:"size:40"`
	Players []player
	Colours []colour `gorm:"many2many:team_colours"`
}

type player struct {
	ID     int64
	TeamID int64
	Name   string `gorm:"size:40"`
}

type colour struct {
	ID   int64
	Name string `gorm:"size:40"`
}

// GORM creates what belongs to a row with conflict clauses of its own.
func TestWhatBelongsToARowIsMadeWithIt(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		err := database.G.AutoMigrate(&team{}, &player{}, &colour{})
		if err != nil {
			t.Fatal(err)
		}
		made := team{Name: "Reds", Players: []player{{Name: "Ada"},
			{Name: "Grace"}}, Colours: []colour{{Name: "red"},
			{Name: "white"}}}
		if err := database.G.Create(&made).Error; err != nil {
			t.Fatal(err)
		}
		made.Players = append(made.Players, player{Name: "Edsger"})
		if err := database.G.Save(&made).Error; err != nil {
			t.Fatal(err)
		}
		var read team
		err = database.G.Preload("Players").Preload("Colours").
			First(&read, made.ID).Error
		if err != nil || !reflect.DeepEqual(read, made) {
			t.Errorf("read %+v, %v, want %+v", read, err, made)
		}
	})
}

// A server may leave gaps between the ids it gives out.
func TestEveryRowIsToldItsOwnID(t *testing.T) {
	database, err := mysqldb.Open(t.Context(), servertest.MySQL(t)+
		"?auto_increment_increment=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.G.AutoMigrate(&member{}); err != nil {
		t.Fatal(err)
	}
	people := []member{{Email: "a"}, {Email: "b"}, {Email: "c"}}
	made := database.G.Create(&people)
	if made.Error != nil || made.RowsAffected != 3 {
		t.Fatalf("made %d, %v", made.RowsAffected, made.Error)
	}
	sameIDs(t, database, people...)
	list := []map[string]any{{"email": "d"}, {"email": "e"}}
	err = database.G.Model(&member{}).Create(list).Error
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range list {
		sameIDs(t, database, member{Email: one["email"].(string),
			ID: one["id"].(int64)})
	}
}

// The next connection may be to another server, after a failover.
func TestGapsAreLookedForEachTime(t *testing.T) {
	database, err := mysqldb.Open(t.Context(), servertest.MySQL(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.Writer().SetMaxOpenConns(1)
	if err := database.G.AutoMigrate(&member{}); err != nil {
		t.Fatal(err)
	}
	for _, two := range [][]member{{{Email: "a"}, {Email: "b"}},
		{{Email: "c"}, {Email: "d"}}} {
		if err := database.G.Create(&two).Error; err != nil {
			t.Fatal(err)
		}
		sameIDs(t, database, two...)
		_, err := database.Writer().Exec(
			`SET SESSION auto_increment_increment = 5`)
		if err != nil {
			t.Fatal(err)
		}
	}
}

// An import may bring some rows with their ids and make others.
func TestSomeRowsMayComeWithAnID(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		members := []member{{Email: "a"}, {ID: 50, Email: "b"},
			{Email: "c"}}
		if err := database.G.Create(&members).Error; err != nil {
			t.Fatal(err)
		}
		sameIDs(t, database, members...)
		if database.G.Name() != "mysql" {
			return // GORM does not tell a map there
		}
		for _, list := range [][]map[string]any{
			{{"email": "d"}, {"id": int64(70), "email": "e"}, {"email": "f"}},
			{{"id": int64(90), "email": "g"}, {"id": int64(80), "email": "h"}},
			{{"Id": nil, "email": "i"}, {"Id": int64(150), "email": "j"}},
		} {
			err := database.G.Model(&member{}).Create(list).Error
			if err != nil {
				t.Fatal(err)
			}
			for _, one := range list {
				sameIDs(t, database, member{Email: one["email"].(string),
					ID: one["id"].(int64)})
			}
		}
		// Without a model GORM does not know the key, and says @id.
		list := []map[string]any{{"Id": nil, "email": "k"},
			{"Id": int64(250), "email": "l"}}
		if err := database.G.Table("members").Create(list).Error; err != nil {
			t.Fatal(err)
		}
		for _, one := range list {
			sameIDs(t, database, member{Email: one["email"].(string),
				ID: one["@id"].(int64)})
		}
	})
}

// receipt has a column that UpdateAll never sets, so there it does nothing.
type receipt struct {
	ID        string `gorm:"primaryKey;size:40"`
	CreatedAt time.Time
}

func TestUpdateAllMayHaveNothingToUpdate(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&receipt{}); err != nil {
			t.Fatal(err)
		}
		all := clause.OnConflict{UpdateAll: true}
		for _, step := range []struct {
			ids  []receipt
			want int64
		}{{[]receipt{{ID: "b"}}, 1},
			{[]receipt{{ID: "a"}, {ID: "b"}, {ID: "c"}}, 2}} {
			made := database.G.Clauses(all).Create(&step.ids)
			if made.Error != nil || made.RowsAffected != step.want {
				t.Errorf("made %d, %v, want %d", made.RowsAffected,
					made.Error, step.want)
			}
		}
		var there int64
		err := database.G.Model(&receipt{}).Count(&there).Error
		if err != nil || there != 3 {
			t.Errorf("there are %d, %v, want 3", there, err)
		}
	})
}

type tracked struct {
	ID        int64
	Name      string `gorm:"size:40"`
	UpdatedAt time.Time
}

// GORM changes a statement as it makes a row, and the next row must not find
// it changed.
func TestEachRowIsSavedAsTheFirst(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&tracked{}); err != nil {
			t.Fatal(err)
		}
		last := ""
		err := database.G.Callback().Create().After("gorm:create").
			Register("test:last", func(tx *gorm.DB) {
				last = tx.Statement.SQL.String()
			})
		if err != nil {
			t.Fatal(err)
		}
		old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		list := []tracked{{Name: "a", UpdatedAt: old},
			{Name: "b", UpdatedAt: old}, {Name: "c", UpdatedAt: old}}
		if err := database.G.Save(&list).Error; err != nil {
			t.Fatal(err)
		}
		var stale int64
		err = database.G.Model(&tracked{}).Where("updated_at = ?", old).
			Count(&stale).Error
		if err != nil || stale != 0 {
			t.Errorf("%d rows have their old time, %v", stale, err)
		}
		_, updates, _ := strings.Cut(last, "UPDATE")
		if count := strings.Count(updates, "updated_at"); count > 2 {
			t.Errorf("the time is set %d times: %s", count, last)
		}
	})
}

// If some rows cannot be undone, the app may not save the rest.
func TestAFailedTransactionIsNotSaved(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "sqlite" {
			return // rows are not sent one at a time there
		}
		boom := errors.New("boom")
		err := database.Exclusive(t.Context(), "people",
			func(tx *gorm.DB) error {
				tx.Statement.ConnPool.(wholetx.Failer).Fail(boom)
				return tx.Create(&person{Email: "a", Seen: time.Now()}).Error
			})
		var there int64
		counted := database.G.Model(&person{}).Count(&there).Error
		if !errors.Is(err, boom) || counted != nil || there != 0 {
			t.Errorf("err = %v, and %d rows, %v", err, there, counted)
		}
	})
}

func TestAMigrationCountsOnlyNewRows(t *testing.T) {
	database, err := mysqldb.Open(t.Context(), servertest.MySQL(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.G.AutoMigrate(&event{}, &member{}); err != nil {
		t.Fatal(err)
	}
	var counts []int64
	work := mysqldb.Migration(func(tx *gorm.DB) error {
		for range 2 {
			made := tx.Clauses(unlessThere).Create([]event{{"a"}, {"b"}})
			if made.Error != nil {
				return made.Error
			}
			counts = append(counts, made.RowsAffected)
		}
		return nil
	})
	err = applyGo(database.Writer(), dialect.MySQL, migrate.Migration{
		ID: "app/0001_events", Fn: work})
	if err != nil || len(counts) != 2 || counts[0] != 2 || counts[1] != 0 {
		t.Errorf("made %d, %v, want 2 and 0", counts, err)
	}
}
