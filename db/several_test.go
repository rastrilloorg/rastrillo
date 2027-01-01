package db_test

import (
	"testing"

	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func TestMapsAreToldTheirOwnIDs(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "sqlite" {
			return // GORM adds a map for each id there
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		all := []map[string]any{{"email": "a"}, {"email": "b"}, {"email": "c"}}
		made := database.G.Model(&member{}).CreateInBatches(all, 2)
		if made.Error != nil || made.RowsAffected != 3 {
			t.Fatalf("made %d, %v", made.RowsAffected, made.Error)
		}
		more := []map[string]any{{"email": "d"}, {"email": "e"}}
		if err := database.G.Model(&member{}).Create(&more).Error; err != nil {
			t.Fatal(err)
		}
		if len(more) != 2 {
			t.Fatalf("there are %d maps, want 2", len(more))
		}
		for _, one := range append(all, more...) {
			id, _ := one["id"].(int64)
			sameIDs(t, database, member{ID: id, Email: one["email"].(string)})
		}
	})
}

// spaced is for a server that leaves gaps, as GORM has it.
type spaced struct {
	ID    int64  `gorm:"primaryKey;autoIncrementIncrement:2"`
	Email string `gorm:"size:100;uniqueIndex"`
}

func (spaced) TableName() string { return "members" }

func TestGapsThatAModelKnowsOf(t *testing.T) {
	database, err := mysqldb.Open(t.Context(), servertest.MySQL(t)+
		"?auto_increment_increment=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.G.AutoMigrate(&spaced{}); err != nil {
		t.Fatal(err)
	}
	list := []map[string]any{{"email": "a"}, {"email": "b"}}
	people := []spaced{{Email: "c"}, {Email: "d"}}
	err = database.G.Model(&spaced{}).Create(list).Error
	if err != nil {
		t.Fatal(err)
	}
	if err := database.G.Create(&people).Error; err != nil {
		t.Fatal(err)
	}
	for _, one := range list {
		people = append(people, spaced{ID: one["id"].(int64),
			Email: one["email"].(string)})
	}
	for _, one := range people {
		var read spaced
		err := database.G.First(&read, "email = ?", one.Email).Error
		if err != nil || read.ID != one.ID {
			t.Errorf("%s was told id %d and has %d, %v", one.Email, one.ID,
				read.ID, err)
		}
	}
}

type joined struct {
	ID    int64
	Email string `gorm:"size:100;uniqueIndex"`
	Rank  string `gorm:"size:40;default:(concat('a','b'))"`
}

// The last batch of an import may have one row.
func TestAListOfOneIsToldItsID(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "sqlite" {
			return // GORM takes it for one that was there
		}
		if err := database.G.AutoMigrate(&joined{}); err != nil {
			t.Fatal(err)
		}
		one := []joined{{Email: "a", Rank: "c"}}
		made := database.G.Clauses(unlessThere).Create(&one)
		if made.Error != nil || made.RowsAffected != 1 || one[0].ID == 0 {
			t.Errorf("made %d, %v, with id %d", made.RowsAffected, made.Error,
				one[0].ID)
		}
	})
}

type ticket struct {
	ID   int64
	Kind string `gorm:"size:40;default:(concat('a','b'))"`
}

// With nothing to say about any of them, SQL has no way to make several.
func TestRowsOfOnlyDefaultsAreAllMade(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "sqlite" {
			return // GORM makes one there
		}
		if err := database.G.AutoMigrate(&ticket{}); err != nil {
			t.Fatal(err)
		}
		tickets := make([]ticket, 3)
		made := database.G.Create(&tickets)
		if made.Error != nil || made.RowsAffected != 3 {
			t.Errorf("made %d, %v", made.RowsAffected, made.Error)
		}
		seen := map[int64]bool{}
		for _, one := range tickets {
			err := database.G.First(new(ticket), one.ID).Error
			if err != nil || one.ID == 0 || seen[one.ID] {
				t.Errorf("a ticket has id %d, %v", one.ID, err)
			}
			seen[one.ID] = true
		}
	})
}

// An old message must not undo a newer one. MySQL has no such statement, and
// GORM would leave the condition out.
func TestAConditionOnAnUpsertIsKept(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Create(&member{Email: "a", Count: 12}).Error
		if err != nil {
			t.Fatal(err)
		}
		late := member{Email: "a", Count: 11}
		err = database.G.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "email"}},
			DoUpdates: clause.AssignmentColumns([]string{"count"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Lt{
				Column: clause.Column{Table: "members", Name: "count"},
				Value:  late.Count}}},
		}).Create(&late).Error
		if refused := err != nil; refused != (database.G.Name() == "mysql") {
			t.Errorf("err = %v", err)
		}
		var read member
		err = database.G.First(&read, "email = ?", "a").Error
		if err != nil || read.Count != 12 {
			t.Errorf("read %d, %v, want 12", read.Count, err)
		}
	})
}
