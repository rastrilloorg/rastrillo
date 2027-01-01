package db_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// GORM makes what several rows belong to from a list in which it is as often
// as they have it, and makes a new one each time. It is the same wherever the
// rows are sent apart. What was made before is made no more.
func TestRowsShareWhatTheyBelongToAsOnSQLite(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		err := database.G.AutoMigrate(&customer{}, &purchase{})
		if err != nil {
			t.Fatal(err)
		}
		for _, full := range []bool{false, true} {
			for _, order := range []string{"ada ada", "bob ada ada",
				"ada ada bob", "ada bob ada"} {
				for _, first := range []bool{false, true} {
					shares(t, database.G.Session(&gorm.Session{
						FullSaveAssociations: full}), order, first)
				}
			}
		}
	})
}

// shares has purchases by a new Ada, and with a new Cleo, both made first or
// not, and by and with Bob, who is there already.
func shares(t *testing.T, orm *gorm.DB, order string, first bool) {
	t.Helper()
	ada, bob := &customer{Name: "ada"}, &customer{ID: 1_000_000, Name: "bob"}
	cleo := &customer{Name: "cleo"}
	err := orm.Create(bob).Error
	ids := map[string]int64{"bob": 1_000_000}
	want := int64(2)
	if first {
		want = 1
		err = errors.Join(err, orm.Create(ada).Error, orm.Create(cleo).Error)
		ids["ada"], ids["cleo"] = ada.ID, cleo.ID
	}
	var list []purchase
	for _, name := range strings.Fields(order) {
		by, with := ada, cleo
		if name == "bob" {
			by, with = bob, bob
		}
		list = append(list, purchase{Customer: by, Also: []*customer{with}})
	}
	err = errors.Join(err, orm.Create(&list).Error)
	for _, name := range []string{"ada", "cleo"} {
		var are int64
		err = errors.Join(err, orm.Model(&customer{}).
			Where("name = ?", name).Count(&are).Error)
		if err != nil || are != want {
			t.Errorf("%s, made first: %t, all saved: %t: %d of %s, want %d, "+
				"%v", order, first, orm.FullSaveAssociations, are, name, want,
				err)
		}
	}
	var purchases, links int64
	err = errors.Join(err, orm.Model(&purchase{}).Count(&purchases).Error,
		orm.Table("purchase_customers").Count(&links).Error)
	if err != nil || purchases != int64(len(list)) || links != purchases {
		t.Errorf("%s: there are %d purchases and %d links, %v", order,
			purchases, links, err)
	}
	seen := map[int64]bool{}
	for at, name := range strings.Fields(order) {
		if seen[list[at].ID] {
			t.Errorf("%s: two have the id %d", order, list[at].ID)
		}
		seen[list[at].ID] = true
		with := map[string]string{"ada": "cleo", "bob": "bob"}[name]
		var is purchase
		err := orm.Preload("Customer").Preload("Also").
			First(&is, list[at].ID).Error
		// What was there before has the id it had then.
		if err != nil || is.Customer == nil || is.Customer.Name != name ||
			len(is.Also) != 1 || is.Also[0].Name != with ||
			list[at].CustomerID != is.CustomerID ||
			ids[name] != 0 && is.CustomerID != ids[name] ||
			ids[with] != 0 && is.Also[0].ID != ids[with] {
			t.Errorf("%s: purchase %d is %+v by %+v and was to be by %s "+
				"with %s, %v", order, at, is, is.Customer, name, with, err)
		}
	}
	for _, table := range []string{"purchase_customers", "purchases",
		"customers"} {
		if err := orm.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// A unique column shows that the row is there, and no other is made.
func TestRowsShareOneThatHasAUniqueColumn(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&buyer{}, &sale{}); err != nil {
			t.Fatal(err)
		}
		one := &buyer{Email: "a"}
		sales := []sale{{Buyer: one}, {Buyer: one}}
		err := database.G.Create(&sales).Error
		var buyers, right int64
		err = errors.Join(err,
			database.G.Model(&buyer{}).Count(&buyers).Error,
			database.G.Model(&sale{}).Where("buyer_id = ?", one.ID).
				Count(&right).Error)
		if err != nil || buyers != 1 || right != 2 {
			t.Errorf("there are %d, and %d sales are to %d, %v", buyers,
				right, one.ID, err)
		}
	})
}

// A row that was made before, and that GORM makes again since it may not write
// its key, keeps that key: what belongs to it is still its own.
func TestWhatRowsShareKeepsItsKey(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		ownersByServer(t, database)
		for _, houses := range []int{1, 2} {
			ada := &owner{Name: "ada"}
			err := database.G.Create(ada).Error
			id, list := ada.ID, make([]house, houses)
			for at := range list {
				list[at].Owner = ada
			}
			err = errors.Join(err, database.G.Create(&list).Error)
			var right int64
			err = errors.Join(err, database.G.Model(&house{}).
				Where("owner_id = ?", id).Count(&right).Error)
			if err != nil || id == 0 || ada.ID != id ||
				right != int64(houses) {
				t.Errorf("owner %d is now %d and has %d of %d houses, %v",
					id, ada.ID, right, houses, err)
			}
			// Left out, it is not made again.
			err = database.G.Omit("Owner").Create(&[]house{{OwnerID: id},
				{OwnerID: id}}).Error
			var owners int64
			err = errors.Join(err, database.G.Model(&owner{}).
				Count(&owners).Error, database.G.Model(&house{}).
				Where("owner_id = ?", id).Count(&right).Error)
			if err != nil || owners != 2 || right != int64(houses+2) {
				t.Errorf("there are %d owners, and the first has %d houses, "+
					"%v", owners, right, err)
			}
			for _, table := range []string{"houses", "owners"} {
				err := database.G.Exec("DELETE FROM " + table).Error
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

type project struct {
	ID    int64
	Name  string `gorm:"size:40;uniqueIndex"`
	Tasks []task
}

type task struct {
	ID        int64
	ProjectID int64
}

// An app that leaves out an id makes a copy, and what is saved with one never
// belongs to the first. GORM makes the list anew from the rows there are then,
// and saves nothing that belonged to those the app gave it, made or not.
func TestACopyIsToldItsOwnID(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "mysql" {
			return // there GORM lets a struct keep any id it has
		}
		err := database.G.AutoMigrate(&project{}, &task{})
		if err != nil {
			t.Fatal(err)
		}
		first := project{Name: "first"}
		err = errors.Join(database.G.Create(&first).Error,
			database.G.Create(&project{Name: "taken"}).Error)
		for _, names := range []string{"second", "taken", "taken third",
			"fourth taken"} {
			var copies []project
			for _, name := range strings.Fields(names) {
				copies = append(copies, project{ID: first.ID, Name: name,
					Tasks: []task{{}}})
			}
			made := database.G.Omit("ID").Clauses(
				clause.OnConflict{DoNothing: true}, clause.Returning{}).
				Create(&copies)
			left := strings.Fields(strings.ReplaceAll(names, "taken", ""))
			err = errors.Join(err, made.Error)
			if err != nil || len(copies) != len(left) ||
				made.RowsAffected != int64(len(left)) {
				t.Fatalf("%s: made %d, in hand are %+v, %v", names,
					made.RowsAffected, copies, err)
			}
			for at, name := range left {
				var stored project
				err := database.G.First(&stored, "name = ?", name).Error
				if err != nil || copies[at].ID != stored.ID ||
					copies[at].Name != name || stored.ID == first.ID {
					t.Errorf("%s: %+v is stored as %+v, %v", names,
						copies[at], stored, err)
				}
			}
		}
		var tasks int64
		err = database.G.Model(&task{}).Count(&tasks).Error
		if err != nil || tasks != 0 {
			t.Errorf("there are %d tasks, %v", tasks, err)
		}
	})
}

type draft struct {
	ID      int64
	Name    string `gorm:"size:40;uniqueIndex;default:draft"`
	Version int    `gorm:"default:1"`
	Notes   []note
}

type note struct {
	ID      int64
	DraftID int64
}

// A copy that is not made has the first's id still, if the app left that out,
// and its notes would be the first's.
func TestACopyThatIsNotMadeIsRefused(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // GORM's own way with these is another elsewhere
		}
		first := draft{Name: "first"}
		err := errors.Join(database.G.AutoMigrate(&draft{}, &note{}),
			database.G.Create(&first).Error)
		if err != nil {
			t.Fatal(err)
		}
		newer := clause.OnConflict{Columns: []clause.Column{{Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"version"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
				SQL: "drafts.version < excluded.version"}}}}
		nothing := clause.OnConflict{DoNothing: true}
		all := clause.Returning{}
		type rules = []clause.Expression
		for name, test := range map[string]struct {
			rules          rules
			name           string
			versions       []int
			made, affected int64
		}{
			"an older one":  {rules{newer}, "a", []int{3, 2}, 0, 0},
			"it, all asked": {rules{newer, all}, "a", []int{3, 2}, 0, 0},
			"a newer one":   {rules{newer, all}, "a", []int{2, 3}, 1, 2},
			"one there":     {rules{nothing}, "a", []int{1, 1}, 0, 0},
			"only defaults": {rules{nothing, all}, "", []int{0, 0}, 0, 0},
		} {
			omit := []string{"ID"}
			if test.name == "" {
				omit = append(omit, "Name", "Version")
			}
			var copies []draft
			for _, version := range test.versions {
				copies = append(copies, draft{ID: first.ID, Name: test.name,
					Version: version, Notes: []note{{}}})
			}
			made := database.G.Omit(omit...).
				Clauses(test.rules...).Create(&copies)
			var drafts, notes, wrong int64
			err := errors.Join(
				database.G.Model(&draft{}).Count(&drafts).Error,
				database.G.Model(&note{}).Count(&notes).Error,
				database.G.Model(&note{}).Where("draft_id = ?", first.ID).
					Count(&wrong).Error)
			if err != nil || (made.Error == nil) != (test.made > 0) ||
				made.RowsAffected != test.affected ||
				drafts != 1+test.made || notes != test.affected ||
				wrong != 0 {
				t.Errorf("%s: %d were made, %v; there are %d drafts and %d "+
					"notes, %d of them the first's, %v", name,
					made.RowsAffected, made.Error, drafts, notes, wrong, err)
			}
			err = errors.Join(database.G.Exec("DELETE FROM notes").Error,
				database.G.Delete(&draft{}, "id <> ?", first.ID).Error)
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}

type numbered struct {
	ID     int64 `gorm:"->"`
	Number int64 `gorm:"->;default:(-)"`
	Name   string
}

// What a row that was made before has in hand is all of that row.
func TestARowKeepsAllThatTheServerGaveIt(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() == "mysql" {
			return // it returns nothing but an id
		}
		err := database.G.Exec(`CREATE TABLE numbereds (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			number BIGINT GENERATED ALWAYS AS IDENTITY (START 100),
			name TEXT NOT NULL)`).Error
		list := []*numbered{{Name: "ada"}}
		err = errors.Join(err, database.G.Create(list).Error)
		was := *list[0]
		err = errors.Join(err, database.G.Clauses(unlessThere).
			Create(list).Error)
		if err != nil || was.ID == 0 || was.Number != 100 ||
			*list[0] != was {
			t.Errorf("%v was %v, %v", *list[0], was, err)
		}
	})
}

// A row that is there again must not give the next its own id.
func TestARowAfterOneThatIsThereTwiceHasItsOwnID(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&customer{}); err != nil {
			t.Fatal(err)
		}
		ada, bob := &customer{Name: "ada"}, &customer{Name: "bob"}
		made := database.G.Create([]*customer{ada, ada, bob})
		var there int64
		err := errors.Join(made.Error,
			database.G.Model(&customer{}).Count(&there).Error)
		if there != 3 || made.RowsAffected != 3 {
			t.Errorf("made %d, and there are %d", made.RowsAffected, there)
		}
		for _, one := range []*customer{ada, bob} {
			var stored customer
			err = errors.Join(err, database.G.First(&stored, one.ID).Error)
			if err != nil || stored != *one {
				t.Errorf("%v is stored as %v, %v", *one, stored, err)
			}
		}
	})
}

// What a field reads is what was there before the first row, though a row is
// in the list again.
func TestAllTheValuesAreAskedForBeforeARowIsSent(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&invoice{}); err != nil {
			t.Fatal(err)
		}
		var seen []int64
		number := asking{func(tx *gorm.DB) any {
			var there int64
			err := tx.Session(&gorm.Session{NewDB: true}).
				Raw("SELECT count(*) FROM invoices").Scan(&there).Error
			if err != nil {
				t.Error(err)
			}
			seen = append(seen, there)
			return there
		}}
		one, other := &invoice{Number: number}, &invoice{Number: number}
		err := database.G.Clauses(clause.OnConflict{UpdateAll: true}).
			Create([]*invoice{one, one, other}).Error
		var zero int64
		err = errors.Join(err, database.G.Model(&invoice{}).
			Where("number = 0").Count(&zero).Error)
		if err != nil || zero != 3 || len(seen) < 3 || slices.Max(seen) != 0 {
			t.Errorf("fields saw %v, and %d rows have 0, %v", seen, zero, err)
		}
	})
}

// It must not panic halfway either, for that would keep the connection.
func TestAMapWithNothingInItMayComeAgain(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&ticket{}); err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		orm, empty := database.G.WithContext(ctx), map[string]any{}
		err := func() (err error) {
			defer func() {
				if why := recover(); why != nil {
					err = fmt.Errorf("it panics: %v", why)
				}
			}()
			return orm.Model(&ticket{}).Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "id"}},
				DoUpdates: clause.AssignmentColumns([]string{"kind"}),
			}).Create(&[]map[string]any{empty, empty}).Error
		}()
		var there int64
		err = errors.Join(err, orm.Model(&ticket{}).Count(&there).Error)
		if err != nil || there != 2 {
			t.Errorf("there are %d, %v, want 2", there, err)
		}
	})
}

type keyed struct {
	ID    string `gorm:"primaryKey;size:40"`
	Email string `gorm:"size:100;uniqueIndex"`
	Name  string `gorm:"size:40"`
}

// MySQL says which row it updated only if the ids are its own.
func TestAMapKeepsAKeyOfTheApps(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&keyed{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Create(&keyed{ID: "old", Email: "a"}).Error
		row := map[string]any{"id": "new", "email": "a", "name": "ada"}
		err = errors.Join(err, database.G.Model(&keyed{}).
			Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "email"}},
				DoUpdates: clause.AssignmentColumns([]string{"name"}),
			}).Create(row).Error)
		var stored keyed
		err = errors.Join(err, database.G.First(&stored).Error)
		if err != nil || stored.ID != "old" || stored.Name != "ada" ||
			row["id"] != "new" {
			t.Errorf("told %v of %v, %v", row, stored, err)
		}
	})
}

// A map is told the id of the row that was updated, whatever id it had.
func TestAMapIsToldWhichRowWasUpdated(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		for _, more := range []bool{false, true} {
			err := database.G.Create(&member{ID: 7, Email: "a"}).Error
			if err != nil {
				t.Fatal(err)
			}
			list := []map[string]any{{"id": 50, "email": "a", "count": 3}}
			if more {
				list = append(list, map[string]any{"id": 51, "email": "b",
					"count": 4})
			}
			err = database.G.Model(&member{}).Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "email"}},
				DoUpdates: clause.AssignmentColumns([]string{"count"}),
			}).Create(&list).Error
			var stored member
			err = errors.Join(err,
				database.G.First(&stored, "email = 'a'").Error)
			if err != nil || stored.ID != 7 || stored.Count != 3 ||
				list[0]["id"] != int64(7) ||
				more && fmt.Sprint(list[1]["id"]) != "51" {
				t.Errorf("told %v of %v, %v", list, stored, err)
			}
			if err := database.G.Exec("DELETE FROM members").Error; err != nil {
				t.Fatal(err)
			}
		}
	})
}
