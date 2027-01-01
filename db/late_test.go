package db_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/gormlite"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

type place struct {
	ID   int64
	Name string `gorm:"size:40"`
	City string `gorm:"size:40"`
}

// GORM adds to the assignments an app gives, which may have room for more.
func TestMapsUpdateOnlyWhatTheyHave(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&place{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Create(&[]place{{1, "ada", "cork"},
			{2, "bob", "cork"}}).Error
		if err != nil {
			t.Fatal(err)
		}
		rule := clause.OnConflict{UpdateAll: true,
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: make(clause.Set, 0, 4)}
		err = database.G.Model(&place{}).Clauses(rule).Create(
			[]map[string]any{{"id": 1, "name": "eve"},
				{"id": 2, "city": "dublin"}}).Error
		var there []place
		read := database.G.Order("id").Find(&there).Error
		want := "[{1 eve cork} {2 bob dublin}]"
		if err != nil || read != nil || fmt.Sprint(there) != want {
			t.Errorf("there are %v, %v, %v, want %s", there, err, read, want)
		}
	})
}

// How rows are sent, and what GORM does with the answer, goes by the rule
// there was before their values were written.
func TestARuleThatComesAsRowsAreWrittenIsRefused(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&parcel{}); err != nil {
			t.Fatal(err)
		}
		err := database.G.Create(&parcel{ID: 1, Email: "a",
			Version: late{number: 12}}).Error
		if err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		email := []clause.Column{{Name: "email"}}
		first := database.G.Clauses(updateTo(7)).Session(&gorm.Session{})
		for name, rule := range map[string]clause.Interface{
			"do nothing": unlessThere, "another update": updateTo(9),
			"a condition": newest(0).CreateClauses(nil)[0],
			"all of it":   clause.OnConflict{UpdateAll: true, Columns: email},
			"all columns": clause.Returning{},
		} {
			one := parcel{ID: 1, Email: "a", Version: late{13, rule}}
			for _, rows := range []any{&one, []parcel{one}, &[]parcel{one},
				[]parcel{{ID: 2, Email: "b"}, one}} {
				for _, orm := range []*gorm.DB{database.G, first} {
					version, err := versionAfter(t, orm, rows)
					if !names(err, "CreateClauses") || version != 12 {
						t.Errorf("%s, %T: %v, and there is version %d", name,
							rows, err, version)
					}
				}
			}
		}
	})
}

func updateTo(version int) clause.OnConflict {
	return clause.OnConflict{Columns: []clause.Column{{Name: "email"}},
		DoUpdates: clause.Assignments(map[string]any{"version": version})}
}

// versionAfter is that of the only parcel there is to be once rows are made.
func versionAfter(
	t *testing.T, orm *gorm.DB, rows any,
) (version int64, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	func() {
		defer func() {
			if why := recover(); why != nil {
				err = fmt.Errorf("panic: %v", why)
			}
		}()
		err = orm.WithContext(ctx).Create(rows).Error
	}()
	var versions []int64
	read := orm.Session(&gorm.Session{NewDB: true, Context: ctx}).
		Raw(`SELECT version FROM parcels`).Scan(&versions).Error
	if read != nil || len(versions) != 1 {
		t.Fatalf("there are versions %v, %v", versions, read)
	}
	return versions[0], err
}

type bent struct {
	ID      int64
	Version int64
	Note    asking
}

// written is an expression, and as a func equal to no other.
type written func(clause.Builder)

func (write written) Build(builder clause.Builder) { write(builder) }

// A list in a rule can be changed where it is.
func TestARuleIsNotChangedFromInside(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&bent{}); err != nil {
			t.Fatal(err)
		}
		zero := asking{func(*gorm.DB) any { return 0 }}
		err := database.G.Create(&[]bent{{1, 1, zero}, {2, 1, zero}}).Error
		if err != nil {
			t.Fatal(err)
		}
		to := func(value any) clause.OnConflict {
			return clause.OnConflict{Columns: []clause.Column{{Name: "id"}},
				DoUpdates: clause.Set{{Column: clause.Column{
					Name: "version"}, Value: value}}}
		}
		seven := written(func(builder clause.Builder) {
			builder.WriteString("7")
		})
		conflict := func(tx *gorm.DB) clause.Set {
			return tx.Statement.Clauses["ON CONFLICT"].
				Expression.(clause.OnConflict).DoUpdates
		}
		for name, each := range map[string]struct {
			rules  []clause.Expression
			change func(tx *gorm.DB)
			want   string
		}{
			"a value": {[]clause.Expression{to(7)}, func(tx *gorm.DB) {
				conflict(tx)[0].Value = 9
			}, "[1 1]"},
			"an argument": {[]clause.Expression{to(gorm.Expr("? + 1", 6))},
				func(tx *gorm.DB) {
					conflict(tx)[0].Value.(clause.Expr).Vars[0] = 8
				}, "[7 7]"},
			"an inner one": {[]clause.Expression{to(gorm.Expr("? + 1",
				gorm.Expr("?", 6)))}, func(tx *gorm.DB) {
				outer := conflict(tx)[0].Value.(clause.Expr)
				outer.Vars[0].(clause.Expr).Vars[0] = 8
			}, "[7 7]"},
			"a column": {[]clause.Expression{to(7), clause.Returning{
				Columns: []clause.Column{{Name: "id"}}}},
				func(tx *gorm.DB) {
					tx.Statement.Clauses["RETURNING"].Expression.(clause.
						Returning).Columns[0].Name = "version"
				}, "[1 1]"},
			"nothing":         {[]clause.Expression{to(7)}, nil, "[7 7]"},
			"nothing, a func": {[]clause.Expression{to(seven)}, nil, "[7 7]"},
			"a func's value": {[]clause.Expression{to(seven)},
				func(tx *gorm.DB) { conflict(tx)[0].Value = 9 }, "[1 1]"},
		} {
			note := asking{func(tx *gorm.DB) any {
				if each.change != nil {
					each.change(tx)
				}
				return 0
			}}
			err := database.G.Clauses(each.rules...).Create(
				&[]bent{{1, 2, note}, {2, 2, zero}}).Error
			var versions []int64
			read := database.G.Raw(`SELECT version FROM bents ORDER BY id`).
				Scan(&versions).Error
			refused := each.want == "[1 1]"
			if read != nil || fmt.Sprint(versions) != each.want ||
				refused != (err != nil) ||
				refused && !names(err, "CreateClauses") {
				t.Errorf("%s: %v, and there are %v, %v, want %s", name, err,
					versions, read, each.want)
			}
			database.G.Exec(`UPDATE bents SET version = 1`)
			if each.change != nil && !refused {
				continue // the app has changed its own rule, as in GORM
			}
			// The app may use its rule again.
			versions = nil
			err = errors.Join(database.G.Clauses(each.rules...).Create(
				&bent{1, 2, zero}).Error, database.G.Raw(`SELECT version
				FROM bents WHERE id = 1`).Scan(&versions).Error)
			if err != nil || fmt.Sprint(versions) != "[7]" {
				t.Errorf("%s: %v, and then %v", name, err, versions)
			}
			database.G.Exec(`UPDATE bents SET version = 1`)
		}
	})
}

// A condition has rows sent one at a time, and the first is not to change it
// for the next.
func TestARowDoesNotChangeTheConditionForOthers(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if database.G.Name() != "postgres" {
			return // MySQL has none
		}
		if err := database.G.AutoMigrate(&bent{}); err != nil {
			t.Fatal(err)
		}
		zero := asking{func(*gorm.DB) any { return 0 }}
		err := database.G.Create(&[]bent{{1, 1, zero}, {2, 1, zero}}).Error
		if err != nil {
			t.Fatal(err)
		}
		limit := []any{5}
		rule := updateTo(7)
		rule.Columns[0].Name = "id"
		rule.Where.Exprs = []clause.Expression{clause.Or(
			clause.Expr{SQL: "bents.version < ?", Vars: limit},
			clause.Expr{SQL: "bents.version < ?", Vars: limit})}
		note := asking{func(*gorm.DB) any { limit[0] = 0; return 0 }}
		made := database.G.Clauses(rule).Create(
			&[]bent{{1, 2, note}, {2, 2, zero}})
		var versions []int64
		read := database.G.Raw(`SELECT version FROM bents ORDER BY id`).
			Scan(&versions).Error
		if made.Error != nil || made.RowsAffected != 2 || read != nil ||
			fmt.Sprint(versions) != "[7 7]" {
			t.Errorf("changed %d, %v, and there are %v, %v",
				made.RowsAffected, made.Error, versions, read)
		}
	})
}

// A value in the rule is the app's code too. It may still change what comes
// after it, as in GORM, but for all the rows alike.
func TestARuleIsTheSameForAllRows(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&bent{}); err != nil {
			t.Fatal(err)
		}
		database.Writer().SetMaxOpenConns(1)
		zero := asking{func(*gorm.DB) any { return 0 }}
		err := database.G.Create(&[]bent{{1, 1, zero}, {2, 1, zero}}).Error
		if err != nil {
			t.Fatal(err)
		}
		for version, change := range map[int]func(stmt *gorm.Statement){
			9: func(stmt *gorm.Statement) {
				stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict).
					DoUpdates[1].Value = 9
			},
			7: func(stmt *gorm.Statement) {
				stmt.AddClause(unlessThere)
				delete(stmt.Clauses, "RETURNING")
			},
		} {
			rule := updateTo(7)
			rule.Columns[0].Name = "id"
			rule.DoUpdates = append(clause.Set{{Column: clause.Column{
				Name: "note"}, Value: asking{func(tx *gorm.DB) any {
				change(tx.Statement)
				return 3
			}}}}, rule.DoUpdates...)
			for _, rows := range [][]bent{{{1, 2, zero}},
				{{1, 2, zero}, {2, 2, zero}}} {
				ctx, cancel := context.WithTimeout(t.Context(),
					5*time.Second)
				err := func() (err error) {
					defer func() {
						if why := recover(); why != nil {
							err = fmt.Errorf("panic: %v", why)
						}
					}()
					return database.G.WithContext(ctx).Clauses(rule,
						clause.Returning{}).Create(rows).Error
				}()
				var versions []int64
				read := database.G.WithContext(ctx).Raw(`SELECT version
					FROM bents ORDER BY id`).Scan(&versions).Error
				cancel()
				want := []int{version, 1}
				if len(rows) == 2 {
					want[1] = version
				}
				if err != nil || read != nil ||
					fmt.Sprint(versions) != fmt.Sprint(want) {
					t.Errorf("%v, and there are %v, %v, want %v", err,
						versions, read, want)
				}
				database.G.Exec(`UPDATE bents SET version = 1`)
			}
		}
	})
}

func names(err error, what string) bool {
	return err != nil && strings.Contains(err.Error(), what)
}

func TestSeveralMapsHaveOneTime(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&tracked{}); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		orm := database.G.Session(&gorm.Session{NowFunc: func() time.Time {
			now = now.Add(time.Hour)
			return now
		}})
		var maps []map[string]any
		for id, name := range []string{"a", "b"} {
			made := orm.Create(&tracked{ID: int64(id + 1), Name: name})
			if made.Error != nil {
				t.Fatal(made.Error)
			}
			maps = append(maps, map[string]any{"id": id + 1,
				"name": name + name, "updated_at": now})
		}
		before := now
		err := orm.Model(&tracked{}).Clauses(clause.OnConflict{
			UpdateAll: true}).Create(maps).Error
		var there []tracked
		read := orm.Order("id").Find(&there).Error
		if err != nil || read != nil || len(there) != 2 {
			t.Fatalf("there are %v, %v, %v", there, err, read)
		}
		for at, one := range there {
			if want := before.Add(time.Hour); one.ID != int64(at+1) ||
				one.Name != []string{"aa", "bb"}[at] ||
				!one.UpdatedAt.Equal(want) || !now.Equal(want) {
				t.Errorf("there is %v, want %v, and it is %v", one, want, now)
			}
		}
	})
}

// holding is a value that is asked for as the driver sends it, and still has
// the handle its field was given.
type holding struct {
	look func()
	err  error
}

func (value holding) Value() (driver.Value, error) {
	value.look()
	return int64(7), value.err
}

func TestAFieldsHandleStaysAsItWas(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&invoice{}); err != nil {
			t.Fatal(err)
		}
		looked := 0
		number := asking{func(tx *gorm.DB) any {
			return holding{look: func() {
				looked++
				_, inside := tx.Statement.ConnPool.(gorm.TxCommitter)
				if !inside || tx.Statement.Unscoped {
					t.Errorf("it has %T, and unscoped is %v",
						tx.Statement.ConnPool, tx.Statement.Unscoped)
				}
			}}
		}}
		err := database.G.Create(&invoice{Number: number}).Error
		if err != nil || looked == 0 {
			t.Errorf("%v, and it looked %d times", err, looked)
		}
	})
}

// An error may be added so late, too.
func TestAFieldMayStillFailAsItIsSent(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&invoice{}); err != nil {
			t.Fatal(err)
		}
		boom, bang := errors.New("boom"), errors.New("bang")
		for _, second := range []error{nil, bang} {
			err := database.G.Create(&invoice{Number: asking{
				func(tx *gorm.DB) any {
					return holding{func() { tx.AddError(boom) }, second}
				}}}).Error
			var there int64
			read := database.G.Model(&invoice{}).Count(&there).Error
			if !errors.Is(err, boom) || second != nil &&
				!names(err, "bang") || read != nil || there != 0 {
				t.Errorf("%v, and there are %d, %v", err, there, read)
			}
		}
	})
}

type crew struct {
	ID        int64
	UpdatedAt time.Time
	Sailors   []sailor
}

type sailor struct {
	ID        int64
	CrewID    int64
	UpdatedAt time.Time
}

// Save sets the time of what it is given, and of what that has only with
// FullSaveAssociations.
func TestSaveKeepsTheTimesOfWhatBelongsToARow(t *testing.T) {
	everyDB(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&crew{}, &sailor{}); err != nil {
			t.Fatal(err)
		}
		old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		full := database.G.Session(&gorm.Session{FullSaveAssociations: true})
		for orm, want := range map[*gorm.DB]int64{database.G: 3, full: 0} {
			crews := []crew{{UpdatedAt: old, Sailors: []sailor{
				{UpdatedAt: old}, {UpdatedAt: old}}}, {UpdatedAt: old,
				Sailors: []sailor{{UpdatedAt: old}}}}
			if err := orm.Save(&crews).Error; err != nil {
				t.Fatal(err)
			}
			var all, sailors, saved int64
			err := errors.Join(
				database.G.Model(&sailor{}).Count(&all).Error,
				database.G.Model(&sailor{}).Where("updated_at = ?", old).
					Count(&sailors).Error,
				database.G.Model(&crew{}).Where("updated_at > ?", old).
					Count(&saved).Error)
			var kept int64
			for _, one := range slices.Concat(crews[0].Sailors,
				crews[1].Sailors) {
				if one.UpdatedAt.Equal(old) {
					kept++
				}
				var stored sailor
				err = errors.Join(err, database.G.First(&stored, one.ID).Error)
				if !stored.UpdatedAt.Equal(one.UpdatedAt) {
					t.Errorf("a sailor has %v and is stored with %v",
						one.UpdatedAt, stored.UpdatedAt)
				}
			}
			if err != nil || all != 3 || sailors != want || kept != want ||
				saved != 2 {
				t.Errorf("%d and %d of %d sailors kept their time, want %d, "+
					"and %d crews have a new one, %v", sailors, kept, all,
					want, saved, err)
			}
			database.G.Exec(`DELETE FROM sailors`)
			database.G.Exec(`DELETE FROM crews`)
		}
	})
}

func TestFromPoolWantsAPoolAndADialector(t *testing.T) {
	for name, dialector := range map[string]gorm.Dialector{
		"none": nil, "a nil one": (*gormmysql.Dialector)(nil)} {
		pool := servertest.OpenSQLite(t)
		func() {
			defer func() {
				if why := recover(); why != nil {
					t.Errorf("%s: %v", name, why)
				}
			}()
			if _, err := db.FromPool(pool, dialector, nil); err == nil {
				t.Errorf("it opened with %s", name)
			}
			if pool.Ping() == nil {
				t.Errorf("%s: the pool is still open", name)
			}
		}()
	}
	if _, err := db.FromPool(nil, gormlite.Dialector{}, nil); err == nil {
		t.Error("it opened without a pool")
	}
}

// A pool opened another way has not the settings that all this relies on.
func TestFromPoolRefusesAPoolThatIsNotOurs(t *testing.T) {
	dsn, ok := servertest.Address(t)
	if !ok {
		return
	}
	name, on := "mysql", servertest.Server()
	if on == dialect.Postgres {
		name = "pgx"
	}
	pool, err := sql.Open(name, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var dialector gorm.Dialector = gormmysql.New(gormmysql.Config{
		Conn: pool, SkipInitializeWithVersion: true})
	if on == dialect.Postgres {
		dialector = gormpostgres.New(gormpostgres.Config{Conn: pool})
	}
	if _, err := db.FromPool(pool, dialector, nil); !names(err,
		"db/"+on.String()+"pool") {
		t.Errorf("err = %v, want one that says how to open it", err)
	}
}
