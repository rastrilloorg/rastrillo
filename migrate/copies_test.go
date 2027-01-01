package migrate

import (
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// A set is a value: what is added to a copy is in no other, though there may
// be room for it after the list they share.
func TestCopiesOfASetShareNothing(t *testing.T) {
	base := &Set{namespace: "app",
		declarations: make([]declared, 0, 8),
		retired:      make([]declared, 0, 8)}
	base.lists[dialect.SQLite] = make([]Migration, 0, 8)
	base.Add(Migration{ID: "0"}).Declare(Data{Name: "0"}).Retire("0")
	one, two, moved := *base, *base, *base
	sets := map[string]*Set{"0": base, "1": &one, "2": &two, "3": &moved}
	moved.On(dialect.Postgres)
	for _, name := range []string{"1", "2", "3"} {
		sets[name].Add(Migration{ID: name}).Declare(Data{Name: name}).
			Retire(name)
	}
	for name, set := range sets {
		want := []string{"0", name}
		if name == "0" {
			want = want[:1]
		}
		list := set.lists[set.home]
		if len(list) != len(want) || len(set.declarations) != len(want) ||
			len(set.retired) != len(want) {
			t.Fatalf("%s is %+v", name, set)
		}
		for at, want := range want {
			declared, retired := set.declarations[at], set.retired[at]
			if list[at].ID != want || declared.Name != want ||
				retired.Name != want || declared.home != set.home ||
				retired.home != set.home {
				t.Errorf("%s: at %d are %s, %+v and %+v", name, at,
					list[at].ID, declared, retired)
			}
		}
	}
}
