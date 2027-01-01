package db_test

import (
	"errors"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// A sheet's lines go by its key, its marks by its code.
type sheet struct {
	ID      int64
	Code    string `gorm:"size:40;unique;default:gen_random_uuid()"`
	Name    string `gorm:"size:40;uniqueIndex"`
	Version int    `gorm:"default:1"`
	Lines   []line
	Marks   []mark `gorm:"foreignKey:SheetCode;references:Code"`
}

type line struct {
	ID      int64
	SheetID int64
}

type mark struct {
	ID        int64
	SheetCode string `gorm:"size:40"`
}

// newerSheet updates what is there if it is older.
var newerSheet = clause.OnConflict{
	Columns:   []clause.Column{{Name: "name"}},
	DoUpdates: clause.AssignmentColumns([]string{"version"}),
	Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
		SQL: "sheets.version < excluded.version"}}}}

// What the app asks to have returned may leave out what tells one row from
// another. In one statement Postgres refuses to change a row twice; sent
// apart they may, and then what belongs to them must be that row's.
func TestWhatBelongsToARowIsNeverAnothers(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // the others have GORM's own way, or refuse the rule
		}
		err := database.G.AutoMigrate(&sheet{}, &line{}, &mark{})
		first := sheet{Name: "first"}
		err = errors.Join(err, database.G.Create(&first).Error)
		if err != nil {
			t.Fatal(err)
		}
		for name, omit := range map[string][]string{
			"no key": {"ID"}, "no code": {"Code"}, "neither": {"ID", "Code"},
			"both": nil,
		} {
			for _, versions := range [][2]int{{2, 3}, {3, 2}} {
				if omit == nil && versions[0] > versions[1] {
					continue // the app itself says it is the first
				}
				for _, asked := range []string{"", "version", "*"} {
					rules := []clause.Expression{newerSheet}
					if asked != "" {
						rules = append(rules, clause.Returning{
							Columns: []clause.Column{{Name: asked,
								Raw: asked == "*"}}})
					}
					t.Run(name+" "+asked, func(t *testing.T) {
						ownSheets(t, database.G.Omit(omit...).
							Clauses(rules...), database.G, first, versions)
					})
				}
			}
		}
	})
}

// ownSheets saves two of one name, the first with a key and a code of its own
// and the second with those of first, each with a line and a mark.
func ownSheets(
	t *testing.T, saving, orm *gorm.DB, first sheet, versions [2]int,
) {
	list := []sheet{
		{ID: 1_000_000, Code: "own", Name: "a", Version: versions[0]},
		{ID: first.ID, Code: first.Code, Name: "a", Version: versions[1]}}
	for at := range list {
		list[at].Lines, list[at].Marks = []line{{}}, []mark{{}}
	}
	saved := saving.Create(&list)
	var stored sheet
	var lines, marks, wrongLines, wrongMarks int64
	err := errors.Join(
		orm.Where("name = ?", "a").Limit(1).Find(&stored).Error,
		orm.Model(&line{}).Count(&lines).Error,
		orm.Model(&mark{}).Count(&marks).Error,
		orm.Model(&line{}).Where("sheet_id = ?", first.ID).
			Count(&wrongLines).Error,
		orm.Model(&mark{}).Where("sheet_code = ?", first.Code).
			Count(&wrongMarks).Error)
	if err != nil || wrongLines+wrongMarks != 0 {
		t.Errorf("%v: the first has %d lines and %d marks, %v", versions,
			wrongLines, wrongMarks, err)
	}
	if versions[0] < versions[1] && (saved.Error != nil || lines != 2 ||
		marks != 2 || stored.Version != versions[1]) {
		t.Errorf("%v: %v; there are %d lines and %d marks of %+v", versions,
			saved.Error, lines, marks, stored)
	}
	for at, one := range list {
		if saved.Error == nil && (one.ID != stored.ID ||
			one.Code != stored.Code) {
			t.Errorf("%v: row %d is %+v in hand, and stored as %+v",
				versions, at, one, stored)
		}
	}
	err = errors.Join(orm.Exec("DELETE FROM lines").Error,
		orm.Exec("DELETE FROM marks").Error,
		orm.Delete(&sheet{}, "id <> ?", first.ID).Error)
	if err != nil {
		t.Fatal(err)
	}
}

// An array that is not given by its address cannot be told anything, so its
// rows keep what they have of another.
func TestAnArrayThatCannotBeToldIsRefused(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return
		}
		err := database.G.AutoMigrate(&sheet{}, &line{}, &mark{})
		first := sheet{Name: "first"}
		err = errors.Join(err, database.G.Create(&first).Error)
		copies := [2]sheet{
			{ID: first.ID, Name: "a", Version: 2, Lines: []line{{}}},
			{ID: first.ID, Name: "a", Version: 3, Lines: []line{{}}}}
		saving := database.G.Omit("ID").Clauses(newerSheet)
		refused := saving.Create(copies).Error
		var wrong int64
		err = errors.Join(err, database.G.Model(&line{}).
			Where("sheet_id = ?", first.ID).Count(&wrong).Error)
		if err != nil || refused == nil || wrong != 0 {
			t.Errorf("the first has %d lines, %v, %v", wrong, refused, err)
		}
		err = database.G.Omit("ID").Clauses(newerSheet).Create(&copies).Error
		if err != nil || copies[0].ID == first.ID ||
			copies[1].ID != copies[0].ID {
			t.Errorf("by its address: %+v, %v", copies, err)
		}
	})
}

// A key that is returned under another name is not told to the row by it.
func TestAKeyMayBeReturnedByAnotherName(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return
		}
		err := database.G.AutoMigrate(&sheet{}, &line{}, &mark{})
		first := sheet{Name: "first"}
		err = errors.Join(err, database.G.Create(&first).Error)
		for name, column := range map[string]clause.Column{
			"an alias":   {Name: "id", Alias: "sheet"},
			"raw":        {Name: "id AS sheet", Raw: true},
			"raw, as is": {Name: "id", Raw: true},
		} {
			copies := []sheet{{ID: first.ID, Name: name, Lines: []line{{}}}}
			err = errors.Join(err, database.G.Omit("ID").Clauses(newerSheet,
				clause.Returning{Columns: []clause.Column{column}}).
				Create(&copies).Error)
			if err != nil || copies[0].ID == first.ID ||
				copies[0].Lines[0].SheetID != copies[0].ID {
				t.Errorf("%s: %+v, %v", name, copies, err)
			}
		}
	})
}
