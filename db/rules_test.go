package db_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// counted is what each member there has counted, by email. It deletes them.
func counted(t *testing.T, database *db.DB) string {
	t.Helper()
	var there []member
	err := errors.Join(database.G.Order("email").Find(&there).Error,
		database.G.Exec(`DELETE FROM members`).Error)
	if err != nil {
		t.Fatal(err)
	}
	counts := ""
	for _, one := range there {
		counts += fmt.Sprintf("%s=%d ", one.Email, one.Count)
	}
	return counts
}

// What a rule refers to may be in the first row, which is told what became
// of it. All the rows are to go by what it was.
func TestEachRowGoesByWhatWasGiven(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		there := []member{{Email: "a", Count: 10}, {Email: "b", Count: 20}}
		if err := database.G.Create(&there).Error; err != nil {
			t.Fatal(err)
		}
		people := []member{{Email: "a", Count: 1}, {Email: "b", Count: 1}}
		rule := clause.OnConflict{Columns: []clause.Column{{Name: "email"}},
			DoUpdates: clause.Assignments(map[string]any{"count": gorm.Expr(
				"members.count + ?", &people[0].Count)})}
		rules := []clause.Expression{rule}
		postgres := database.G.Name() == "postgres"
		if postgres {
			rule.Where.Exprs = []clause.Expression{
				clause.Expr{SQL: "members.count >= 0"}}
			rules = []clause.Expression{rule, clause.Returning{}}
		}
		err := database.G.Clauses(rules...).Create(&people).Error
		if postgres && (people[0].Count != 11 || people[1].Count != 21) {
			t.Errorf("they were told %v", people)
		}
		is := counted(t, database)
		if err != nil || is != "a=11 b=21 " {
			t.Errorf("%v, and there are %s", err, is)
		}
	})
}

// GORM puts the first condition that is not a single Or before the others.
func TestAConditionMayBeginWithOr(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // MySQL has none
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		for many := 1; many <= 3; many++ {
			there := []member{{Email: "a"}, {Email: "b", Count: 9},
				{Email: "c", Count: 1}}
			if err := database.G.Create(&there).Error; err != nil {
				t.Fatal(err)
			}
			rule := clause.OnConflict{
				Columns:   []clause.Column{{Name: "email"}},
				DoUpdates: clause.AssignmentColumns([]string{"count"})}
			rule.Where.Exprs = []clause.Expression{
				clause.Or(clause.Expr{SQL: "members.count = 0"}),
				clause.Expr{SQL: "members.count < excluded.count"}}
			people := []member{{Email: "a", Count: 5},
				{Email: "b", Count: 5}, {Email: "c", Count: 5}}[:many]
			err := database.G.Clauses(rule).Create(&people).Error
			want := []string{"a=5 b=9 c=1 ", "a=5 b=9 c=1 ",
				"a=5 b=9 c=5 "}[many-1]
			if is := counted(t, database); err != nil || is != want {
				t.Errorf("%v, and there are %s, want %s", err, is, want)
			}
		}
	})
}

// DoNothing says so on every database, whatever is to be updated without it.
func TestDoNothingGoesBeforeUpdates(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		for there := range 3 {
			people := []member{{Email: "a", Count: 5},
				{Email: "b", Count: 5}, {Email: "c", Count: 5}}
			one := member{Email: people[there].Email, Count: 1}
			if err := database.G.Create(&one).Error; err != nil {
				t.Fatal(err)
			}
			rule := clause.OnConflict{DoNothing: true,
				Columns:   []clause.Column{{Name: "email"}},
				DoUpdates: clause.AssignmentColumns([]string{"count"})}
			made := database.G.Clauses(rule).Create(&people)
			if database.G.Name() != "sqlite" { // GORM's own tells wrong ids
				for at := range people {
					if at != there {
						isMember(t, database, people[at].ID, people[at].Email)
					} else if people[at].ID != 0 {
						t.Errorf("it was told id %d", people[at].ID)
					}
				}
			}
			want := []string{"a=1 b=5 c=5 ", "a=5 b=1 c=5 ",
				"a=5 b=5 c=1 "}[there]
			is := counted(t, database)
			if made.Error != nil || made.RowsAffected != 2 || is != want {
				t.Errorf("made %d, %v, and there are %s, want %s",
					made.RowsAffected, made.Error, is, want)
			}
		}
	})
}

// A migration's GORM has the same clock as the app's.
func TestATimeInAMigrationIsAsTheDatabaseKeepsIt(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&tracked{}); err != nil {
			t.Fatal(err)
		}
		saved, err := fill(database, func(orm *gorm.DB) error {
			sameTimes(t, orm)
			return nil
		})
		if err != nil || !saved {
			t.Errorf("saved is %v, %v", saved, err)
		}
	})
}

type snapshot struct {
	ID      int64
	Name    string         `gorm:"size:40;uniqueIndex"`
	Payload map[string]any `gorm:"type:jsonb"`
	Reading float64
}

// What a row holds of another is what the app gave, not what the other was
// told when it was made.
func TestARowHoldsAnotherAsItWasGiven(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // MySQL's driver sends no maps
		}
		if err := database.G.AutoMigrate(&snapshot{}); err != nil {
			t.Fatal(err)
		}
		first := map[string]any{"name": "a", "payload": nil}
		made := database.G.Table("snapshots").Clauses(clause.Returning{
			Columns: []clause.Column{{Name: "id"}}}).Create(
			&[]map[string]any{first, {"name": "b", "payload": first}})
		is := payload(t, database, "b")
		if made.Error != nil || first["id"] == nil ||
			is != `{"name": "a", "payload": null}` {
			t.Errorf("%v, it was told %v, and the other has %s", made.Error,
				first["id"], is)
		}
		// Each is updated with what the first had for it.
		rows := []map[string]any{{"name": "a", "payload": 1},
			{"name": "b", "payload": 2}}
		rule := clause.OnConflict{Columns: []clause.Column{{Name: "name"}},
			DoUpdates: clause.Assignments(map[string]any{
				"payload": gorm.Expr("?::jsonb", rows[0])})}
		rule.Where.Exprs = []clause.Expression{clause.Expr{SQL: "true"}}
		err := database.G.Table("snapshots").Clauses(rule,
			clause.Returning{}).Create(&rows).Error
		for _, name := range []string{"a", "b"} {
			is := payload(t, database, name)
			if err != nil || is != `{"name": "a", "payload": 1}` {
				t.Errorf("%v, and %s has %s", err, name, is)
			}
		}
	})
}

func payload(t *testing.T, database *db.DB, name string) (is string) {
	t.Helper()
	err := database.G.Raw(`SELECT payload::text FROM snapshots
		WHERE name = ?`, name).Scan(&is).Error
	if err != nil {
		t.Fatal(err)
	}
	return is
}

// Some of what a rule may have in it is equal to nothing, not even itself.
func TestARuleThatCannotBeComparedIsNotRefused(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		seven := written(func(builder clause.Builder) {
			builder.WriteString("7")
		})
		values := map[string]any{"a=8 b=8 ": gorm.Expr("? + 1", seven),
			"a=7 b=7 ": seven}
		if database.G.Name() == "postgres" {
			values["a=1 b=1 "] = gorm.Expr("CASE WHEN ?::float8 = 'NaN' "+
				"THEN 1 ELSE 0 END", math.NaN())
		}
		for want, value := range values {
			rule := clause.OnConflict{
				Columns: []clause.Column{{Name: "email"}},
				DoUpdates: clause.Assignments(
					map[string]any{"count": value})}
			err := database.G.Transaction(func(tx *gorm.DB) error {
				return errors.Join(tx.Create(&[]member{{Email: "a"},
					{Email: "b"}}).Error, tx.Clauses(rule).Create(
					&[]member{{Email: "a"}, {Email: "b"}}).Error)
			})
			if is := counted(t, database); err != nil || is != want {
				t.Errorf("%v, and there are %s, want %s", err, is, want)
			}
		}
	})
}

type Counts struct {
	Count int64
}

// tally has its count in something it only points to.
type tally struct {
	ID    int64
	Email string `gorm:"size:100;uniqueIndex"`
	*Counts
}

func (tally) TableName() string { return "tallies" }

func TestWhatARowPointsToIsNotToldEarly(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // MySQL tells no more than the id
		}
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Exec(`ALTER TABLE members RENAME TO tallies`).Error
		if err != nil {
			t.Fatal(err)
		}
		for _, email := range []string{"b", strings.Repeat("c", 101)} {
			err := database.G.Create(&[]tally{{Email: "a", Counts: &Counts{10}},
				{Email: "b", Counts: &Counts{20}}}).Error
			if err != nil {
				t.Fatal(err)
			}
			rows := []tally{{Email: "a", Counts: &Counts{1}},
				{Email: email, Counts: &Counts{1}}}
			rule := clause.OnConflict{
				Columns: []clause.Column{{Name: "email"}},
				DoUpdates: clause.Assignments(map[string]any{"count": gorm.
					Expr("tallies.count + ?", &rows[0].Count)}),
				Where: clause.Where{Exprs: []clause.Expression{
					clause.Expr{SQL: "tallies.count >= 0"}}}}
			err = database.G.Clauses(rule, clause.Returning{}).
				Create(&rows).Error
			var there []int64
			read := database.G.Raw(`SELECT count FROM tallies
				ORDER BY email`).Scan(&there).Error
			is := fmt.Sprint(err == nil, there, rows[0].Count, rows[1].Count)
			want := "true [11 21] 11 21"
			if email != "b" {
				want = "false [10 20] 1 1"
			}
			if read != nil || is != want {
				t.Errorf("%s, %v, %v, want %s", is, err, read, want)
			}
			database.G.Exec(`DELETE FROM tallies`)
		}
	})
}

type buyer struct {
	ID    int64
	Email string `gorm:"size:100;uniqueIndex"`
	Name  string `gorm:"size:40"`
}

type sale struct {
	ID      int64
	BuyerID int64
	Buyer   *buyer
}

// Of several updates of one row the last is what stays, though one before it
// is in the list twice.
func TestRowsAreUpdatedInTheirOrder(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "mysql" {
			return // Postgres updates no row twice in a statement
		}
		if err := database.G.AutoMigrate(&buyer{}, &sale{}); err != nil {
			t.Fatal(err)
		}
		for _, order := range []string{"001", "010", "100", "011", "0110"} {
			people := []*buyer{{Email: "a", Name: "0"},
				{Email: "a", Name: "1"}}
			var sales []sale
			for _, which := range order {
				sales = append(sales, sale{Buyer: people[which-'0']})
			}
			err := database.G.Session(&gorm.Session{
				FullSaveAssociations: true}).Create(&sales).Error
			var buyers []buyer
			var stored []sale
			err = errors.Join(err, database.G.Find(&buyers).Error,
				database.G.Find(&stored).Error)
			if err != nil || len(buyers) != 1 || len(stored) != len(order) ||
				buyers[0].Name != order[len(order)-1:] {
				t.Errorf("%s: %v, and there are %v", order, err, buyers)
			}
			for _, each := range slices.Concat(sales, stored) {
				if len(buyers) == 0 || each.BuyerID != buyers[0].ID {
					t.Errorf("%s: a sale is to %d", order, each.BuyerID)
				}
			}
			err = errors.Join(database.G.Exec(`DELETE FROM sales`).Error,
				database.G.Exec(`DELETE FROM buyers`).Error)
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}

type owner struct {
	ID   int64  `gorm:"->"`
	Name string `gorm:"size:40"`
}

type house struct {
	ID      int64
	OwnerID int64
	Owner   *owner
}

// ownersByServer has the tables for houses and their owners, whose ids
// Postgres takes from nobody.
func ownersByServer(t *testing.T, database *db.DB) {
	t.Helper()
	err := database.G.AutoMigrate(&owner{}, &house{})
	if err == nil && database.G.Name() == "postgres" {
		err = database.G.Exec(`DROP TABLE owners CASCADE;
			CREATE TABLE owners (id BIGINT GENERATED ALWAYS AS IDENTITY
				PRIMARY KEY, name VARCHAR(40) NOT NULL)`).Error
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The key may be one that only the server gives.
func TestAKeyThatOnlyTheServerGivesIsNotSent(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		ownersByServer(t, database)
		ada := &owner{Name: "ada"}
		var houses []house
		for range 300 {
			houses = append(houses, house{Owner: ada})
		}
		err := database.G.Create(&houses).Error
		var owners, right int64
		err = errors.Join(err, database.G.Model(&owner{}).
			Count(&owners).Error, database.G.Model(&house{}).
			Where("owner_id = ?", ada.ID).Count(&right).Error)
		if err != nil || owners != 300 || right != 300 || ada.ID == 0 {
			t.Errorf("%v, there are %d, and %d houses are of %d", err,
				owners, right, ada.ID)
		}
	})
}
