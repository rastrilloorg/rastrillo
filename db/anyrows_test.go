package db_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"amadan.net/rastrillo/rastrillo/db"
)

// try is one Create of several members, and what is to come of it.
type try struct {
	rows     []member
	given    []member
	rules    []clause.Expression
	how      string
	affected int64
	// after is what each email is to have counted, and told what each row
	// is to be told the id of: its own, or none.
	after map[string]int
	told  []bool
	full  bool
	// remade is whether only rows that were made are in the list then.
	remade bool
}

func (one *try) String() string {
	return fmt.Sprintf("%s of %v with %+v", one.how, one.given, one.rules)
}

// anyTry chooses one. Those there have even numbers for a name, and count
// that number.
func anyTry(random *rand.Rand, postgres bool) *try {
	one := &try{after: map[string]int{}}
	const all = 8
	for number := 0; number < all; number += 2 {
		one.after[fmt.Sprint(number)] = number
	}
	rule := clause.OnConflict{Columns: []clause.Column{{Name: "email"}}}
	policy := []string{"none", "nothing", "all", "count", "add", "both",
		"newer", "add if"}[random.IntN(8)]
	if (policy == "newer" || policy == "add if") && !postgres {
		policy = "add"
	}
	switch policy {
	case "nothing":
		rule.DoNothing = true
	case "all":
		rule.UpdateAll = true
	case "both":
		rule.DoNothing = true
		fallthrough
	case "count", "newer":
		rule.DoUpdates = clause.AssignmentColumns([]string{"count"})
	}
	if policy == "newer" {
		rule.Where.Exprs = []clause.Expression{
			clause.Expr{SQL: "members.count < excluded.count"}}
	}
	if random.IntN(3) == 0 {
		one.rules = append(one.rules, clause.Returning{})
		one.full = postgres
	}
	one.how = []string{"values", "pointer", "pointers", "maps",
		"batches"}[random.IntN(5)]
	remakes := one.full && one.how != "maps" &&
		(policy == "none" || policy == "nothing" || policy == "both")
	if remakes && (one.how == "values" || policy != "none") {
		// GORM makes the list anew of the rows that are returned. It panics
		// if it cannot, and in batches it would put them in others' places.
		one.how = "pointer"
	}
	first := random.IntN(10)
	for _, number := range random.Perm(all)[:1+random.IntN(5)] {
		one.add(random, policy, number, first)
	}
	one.given = slices.Clone(one.rows)
	one.remade = remakes
	if policy == "add if" {
		rule.Where.Exprs = []clause.Expression{clause.Expr{SQL: "true"}}
	}
	if strings.HasPrefix(policy, "add") && len(one.rows) > 0 {
		by := &one.rows[0].Count // which is told the sum
		if one.how == "batches" {
			by = &one.given[0].Count
		}
		rule.DoUpdates = clause.Assignments(map[string]any{
			"count": gorm.Expr("members.count + ?", by)})
	}
	if policy != "none" {
		one.rules = append(one.rules, rule)
	}
	return one
}

// add is a row, and what policy makes of it. The first counts first.
func (one *try) add(random *rand.Rand, policy string, number, first int) {
	email, count := fmt.Sprint(number), random.IntN(10)
	if len(one.rows) == 0 {
		count = first
	}
	is, there := one.after[email]
	if there && policy == "none" {
		return
	}
	row := member{Email: email, Count: count}
	if !there && random.IntN(4) == 0 {
		row.ID = int64(1_000_000 + random.IntN(1<<40))
	}
	changed := true
	switch {
	case !there || policy == "all" || policy == "count":
		one.after[email] = count
	case strings.HasPrefix(policy, "add"):
		one.after[email] = is + first
	case policy == "newer" && is < count:
		one.after[email] = count
	default:
		changed = false
	}
	if changed {
		one.affected++
	}
	one.rows = append(one.rows, row)
	one.told = append(one.told, changed)
}

// create is one, made on orm, and what the rows have in hand after it.
func (one *try) create(orm *gorm.DB) (*gorm.DB, []member) {
	orm = orm.Clauses(one.rules...)
	rows := one.rows
	switch one.how {
	case "values":
		return orm.Create(rows), rows
	case "batches":
		return orm.CreateInBatches(&rows, 2), rows
	case "pointers":
		var list []*member
		for at := range rows {
			list = append(list, &rows[at])
		}
		made := orm.Create(&list)
		for at := range list { // GORM may put others there
			rows[at] = *list[at]
		}
		return made, rows
	case "maps":
		var list []map[string]any
		for _, row := range rows {
			each := map[string]any{"email": row.Email, "count": row.Count}
			if row.ID != 0 {
				each["id"] = row.ID
			}
			list = append(list, each)
		}
		made := orm.Model(&member{}).Create(&list)
		for at, each := range list {
			rows[at] = one.read(at, each)
		}
		return made, rows
	}
	made := orm.Create(&rows)
	return made, rows
}

// read is what the map that was made of row at has in hand. What it lacks, or
// has beside that, is not as it should be: -1.
func (one *try) read(at int, each map[string]any) member {
	row, has := member{Count: -1}, 2
	row.Email, _ = each["email"].(string)
	id, told := each["id"]
	if told {
		has++
		var is bool
		if row.ID, is = id.(int64); !is {
			row.ID = -1
		}
	}
	is, ok := each["count"].(int)
	if ok && (one.full && one.told[at] || is == one.given[at].Count) {
		row.Count = is // which is the app's own if none was returned
	}
	if len(each) != has || told != (one.told[at] || one.given[at].ID != 0) {
		row.Count = -1
	}
	return row
}

// check has made as it was to be.
func (one *try) check(t *testing.T, orm, made *gorm.DB, rows []member) {
	t.Helper()
	var there []member
	if err := orm.Find(&there).Error; err != nil {
		t.Fatal(err)
	}
	stored := map[string]member{}
	for _, each := range there {
		stored[each.Email] = each
		if want, ok := one.after[each.Email]; !ok || each.Count != want {
			t.Errorf("%v: there is %v, want %d", one, each, want)
		}
	}
	if made.Error != nil || made.RowsAffected != one.affected ||
		len(there) != len(one.after) {
		t.Errorf("%v: made %d of %d, %v, and there are %d of %d", one,
			made.RowsAffected, one.affected, made.Error, len(there),
			len(one.after))
	}
	if one.remade {
		var given []member
		for at, row := range one.given {
			if one.told[at] {
				given = append(given, row)
			}
		}
		one.given, one.told = given, slices.Repeat([]bool{true}, len(given))
	}
	if len(rows) != len(one.given) {
		t.Fatalf("%v: %v are in hand", one, rows)
	}
	for at, row := range rows {
		is := stored[one.given[at].Email]
		if row.Email != one.given[at].Email {
			t.Errorf("%v: row %d is %v", one, at, row)
		}
		if one.told[at] && row.ID != is.ID || !one.told[at] && row.ID != 0 {
			t.Errorf("%v: row %d was told %d, and it has %d", one, at,
				row.ID, is.ID)
		}
		if row.Count < 0 {
			t.Errorf("%v: row %d has in hand %v", one, at, row)
		}
		if one.full && one.told[at] && row != is {
			t.Errorf("%v: row %d is %v, and there is %v", one, at, row, is)
		}
	}
}

// Whichever rows there are and whatever is to happen to them, each has its
// own id or none, and the rest is as if they had been sent one by one.
func TestAnyRowsAreMadeAsTheyShouldBe(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		if err := database.G.AutoMigrate(&member{}); err != nil {
			t.Fatal(err)
		}
		random := rand.New(rand.NewPCG(1, 2))
		for range 400 {
			one := anyTry(random, database.G.Name() == "postgres")
			if len(one.rows) == 0 {
				continue
			}
			for number := 0; number < 8; number += 2 {
				err := database.G.Create(&member{Count: number,
					Email: fmt.Sprint(number)}).Error
				if err != nil {
					t.Fatal(err)
				}
			}
			made, rows := one.create(database.G)
			one.check(t, database.G, made, rows)
			err := database.G.Exec(`DELETE FROM members`).Error
			if err != nil || t.Failed() {
				t.Fatal(err)
			}
		}
	})
}
