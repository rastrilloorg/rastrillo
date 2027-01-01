package migrate

import (
	"strings"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// An app's own table may have the name that a framework's has on SQLite.
func TestRetireIsOfOneTable(t *testing.T) {
	names := func(set *Set, on dialect.Dialect) string {
		var all []string
		for _, decl := range set.DeclarationsOn(on) {
			all = append(all, decl.Namespace+":"+decl.Name)
		}
		return strings.Join(all, " ")
	}
	empty := fstest.MapFS{}
	hits := MustFromFS(empty, "ratelimit").Declare(Data{Name: "hits"})
	own := MustFromFS(empty, "app").On(dialect.MySQL).
		Declare(Data{Name: "hits"})
	for name, test := range map[string]struct {
		retires *Set
		left    string
	}{
		"the app's": {MustFromFS(empty, "later").On(dialect.MySQL).
			Retire("hits"), "ratelimit:rastrillo_hits"},
		"the app's, said before On": {MustFromFS(empty, "later").
			Retire("hits").On(dialect.MySQL), "ratelimit:rastrillo_hits"},
		"the framework's, by the app": {MustFromFS(empty, "later").
			On(dialect.MySQL).Retire("rastrillo_hits"), "app:hits"},
		"the framework's, by itself": {MustFromFS(empty, "later").
			Retire("hits"), "app:hits"},
	} {
		if is := names(Merge(hits, own, test.retires),
			dialect.MySQL); is != test.left {
			t.Errorf("%s: left %q, want %q", name, is, test.left)
		}
	}
}

// What is added to a merged set is for one database, and is missed on others.
func TestAMigrationAddedAfterMergeIsNotLost(t *testing.T) {
	files := fstest.MapFS{
		"migrations/0001_a.sql": {Data: []byte("CREATE TABLE a (b INT)")},
		"migrations/mysql/0001_a.sql": {
			Data: []byte("CREATE TABLE a (b INT)")},
	}
	framework := MustFromFS(files, "framework")
	late := Migration{ID: "app/0001_late", SQL: "SELECT 1"}
	set := Merge(framework).Add(late)
	if all := set.All(); len(all) != 2 || all[1].ID != late.ID {
		t.Errorf("on SQLite there are %v", all)
	}
	for _, one := range []*Set{set, Merge(set)} {
		_, err := one.AllOn(dialect.MySQL)
		if err == nil || !strings.Contains(err.Error(), late.ID) {
			t.Errorf("err = %v, which is not of %s", err, late.ID)
		}
	}
	app := MustFromFS(fstest.MapFS{}, "app").On(dialect.MySQL).
		Add(Migration{ID: "0001_first", SQL: "SELECT 1"})
	all, err := Merge(framework, app).Add(late).AllOn(dialect.MySQL)
	if err != nil || len(all) != 3 {
		t.Errorf("on MySQL there are %v, %v", all, err)
	}
	if all, err := Merge(framework).AllOn(dialect.MySQL); err != nil ||
		len(all) != 1 {
		t.Errorf("without it there are %v, %v", all, err)
	}
}
