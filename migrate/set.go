// Package migrate applies an app's schema exactly once per migration
// and records what it did, replacing the two mechanisms — GORM
// AutoMigrate for models, raw Migrations []string for framework
// subsystems — that a Rastrillo app used to run side by side at boot.
//
// A Set is an ordered, namespaced list. Merge's argument order is
// apply order, which is how a package that must run after another
// (auth after sessions) states that requirement at the call site
// instead of in a comment.
//
// Migrations are forward-only. Production rollback for a CARLOS app
// is a point-in-time restore of the SQLite file the activator
// replicates, not a Down function, so none is offered.
//
// Apply also runs on MySQL and Postgres, from files of their own; see
// FromFS and Set.On.
package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Tx is what a Go migration is handed: the one pinned connection Apply
// runs on, already inside the BEGIN IMMEDIATE that will also write the
// migration's ledger row. *sql.Conn satisfies it, and so does
// gorm.ConnPool's shape, which is how migrate/gormfn builds a *gorm.DB
// on top of it.
//
// There is deliberately no BeginTx. A migration that opened its own
// transaction would be nesting inside Apply's, which SQLite refuses
// ("cannot start a transaction within a transaction"); leaving the
// method off makes that a compile error instead of a failed boot.
//
// It is an interface rather than *sql.Conn so a raw-SQL app is not
// handed Raw or Close — either would let a migration hand the app's
// only writer connection back to the pool in a state Apply cannot see.
//
// On Postgres a statement from PrepareContext is for the tables there were
// when it was prepared: after a change to them, prepare it again.
type Tx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Migration is one step. Exactly one of SQL or Fn is set: SQL is the
// default and the only thing `rastrillo migration generate` emits; Fn
// is the escape hatch for a change SQL cannot express.
//
// A Go migration must not reference the app's live model structs — a
// model changes over time and would silently change the meaning of a
// migration that already ran. Copy the struct into the migration.
type Migration struct {
	ID  string
	SQL string
	// PostAdoption marks a migration that changes a table which
	// existed before this package had a ledger — one a deployed
	// database built from the old Migrations []string already holds.
	// Adoption (adopt.go) compares such a database against the set
	// WITHOUT these, stamps what matches, and then runs these like any
	// other pending migration: the only way an adoption-era table can
	// ever gain a column. A SQL file says so with a comment line
	// reading "-- rastrillo: post-adoption" near the top.
	PostAdoption bool
	// Fn runs on the same pinned connection, inside the same
	// BEGIN IMMEDIATE transaction, as its own ledger row, so a failure
	// rolls Fn's writes back with the ledger row, same as a SQL
	// migration. A migration written against GORM wraps its body in
	// migrate/gormfn.Fn; this package links no ORM, so an app that
	// uses raw SQL can adopt the framework's subsystems without one.
	//
	// That transaction is also the limit of what Fn can do: it cannot
	// perform SQLite's twelve-step table rebuild. A rebuild has to
	// toggle PRAGMA foreign_keys, which SQLite silently ignores inside
	// a transaction, and Apply can only do that around a migration it
	// recognises as a rebuild from its SQL. Write a rebuild as SQL.
	//
	// json:"-": encoding/json refuses to marshal any struct with a
	// func-typed field, even one left nil, so a Migration carrying Fn
	// cannot cross the dump package's process boundary at all unless
	// this is excluded. That's the right shape anyway — a Go
	// migration's behaviour is a closure over app code the CLI binary
	// never links against, so only its identity (ID, and SQL when it
	// has any) can cross; the identity is also all the ledger ever
	// records, since Stamp and Apply both key on ID and checksum the
	// SQL, never the function itself.
	Fn func(ctx context.Context, tx Tx) error `json:"-"`
}

// Set is an ordered list of migrations sharing one namespace.
type Set struct {
	namespace string
	// home is the database the set's Go migrations, and the files
	// directly in migrations/, are for: SQLite, unless On says otherwise.
	home dialect.Dialect
	// chosen is if On has said so, which cannot be changed.
	chosen bool
	// lists has a list for each database. It is an array so that a copy
	// of a Set has its own.
	lists [3][]Migration
	// lacking names, on a merged set, the namespaces that have
	// migrations but none for a database.
	lacking [3][]string
	// unread has why a database's files were not read. It matters only on
	// that database: the files may be another tool's.
	unread [3]error
	// unlisted is why the files directly in migrations/ could not be
	// listed. SQLite has always taken that for none; On does not.
	unlisted error
	merged   bool
	// declarations already carry the namespace Declare stamped, so
	// Merge appends them as they are.
	declarations []declared
	// retired names whose declarations end here; see Retire.
	retired []declared
}

func (set *Set) add(on dialect.Dialect, migrations ...Migration) {
	// Clipped, so that a copy of the set does not write where this does.
	set.lists[on] = append(slices.Clip(set.lists[on]), migrations...)
}

// On says which database an app's own set is for: that the files
// directly in migrations/, its Go migrations and the table names it
// declares are that database's. An app on MySQL writes
//
//	var Schema = migrate.MustFromFS(files, "app").On(dialect.MySQL)
//
// It panics for a merged set, or one with files for another database too,
// which it would lose, and if it has named another one before: call it once,
// on the app's own, before Merge.
func (set *Set) On(database dialect.Dialect) *Set {
	lost := set.merged || set.chosen && database != set.home
	for _, on := range databases {
		// Its files may be in migrations/, or in their own directory.
		lost = lost || len(set.lists[on]) > 0 && on != database &&
			(on != set.home || len(set.lists[database]) > 0)
	}
	if lost {
		panic("migrate: On is for an app's own files, before Merge, " +
			"and not for a set that has another database's")
	}
	set.chosen = true
	if database == set.home {
		return set
	}
	set.add(database, set.lists[set.home]...)
	set.lists[set.home] = nil
	set.unread[database] = errors.Join(set.unread[database], set.unlisted)
	set.home = database
	set.declarations = slices.Clone(set.declarations)
	set.retired = slices.Clone(set.retired)
	for _, all := range [][]declared{set.declarations, set.retired} {
		for index := range all {
			all[index].home = database
		}
	}
	return set
}

// postAdoptionMarker is the comment a SQL migration carries, in its
// first few lines, to declare itself Migration.PostAdoption.
const postAdoptionMarker = "rastrillo: post-adoption"

func postAdoption(sql string) bool {
	lines := strings.SplitN(sql, "\n", 8)
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "--") && strings.Contains(l, postAdoptionMarker) {
			return true
		}
	}
	return false
}

func MustFromFS(fsys fs.FS, namespace string) *Set {
	s, err := FromFS(fsys, namespace)
	if err != nil {
		panic(err)
	}
	return s
}

// Add appends a Go migration. It shares the ID space with the SQL
// files, so ordering between the two is just declaration order. It runs
// only on the database On names, SQLite unless it was called. A merged set
// takes the one of the sets in it, and cannot be used on another afterwards:
// add to the app's own set, before Merge.
func (s *Set) Add(m Migration) *Set {
	s.add(s.home, m)
	for _, on := range databases {
		if s.merged && on != s.home {
			s.lacking[on] = append(slices.Clip(s.lacking[on]), m.ID)
		}
	}
	return s
}

// Merge concatenates sets in argument order, which is apply order.
func Merge(sets ...*Set) *Set {
	out := &Set{merged: true}
	for _, s := range sets {
		if s == nil {
			continue
		}
		for _, on := range databases {
			out.add(on, s.on(on)...)
			out.lacking[on] = append(out.lacking[on], s.without(on)...)
			out.unread[on] = errors.Join(out.unread[on], s.unread[on])
		}
		if s.home != dialect.SQLite {
			out.home = s.home
		}
		out.retire(s.retired)
		out.declarations = append(out.declarations, s.declarations...)
		// Kept so a later Merge of this result still retires the
		// names from sets that come before it.
		out.retired = append(out.retired, s.retired...)
	}
	// Already qualified; All must not qualify a second time.
	out.namespace = ""
	return out
}

// Validate reports the problems a composed Set can carry that its
// constructors cannot refuse. Merge takes *Set and returns *Set with
// no error — that is what lets a call site read as plain apply order,
// migrate.Merge(sessions.Schema, Schema) — so a composed set gets
// checked here instead, and Apply calls this before it touches the
// database.
//
// The problem worth failing a boot over is a repeated ID. The ledger
// keys on ID alone, so to runOne's in-transaction re-check the second
// migration carrying an ID is indistinguishable from one a racing
// instance already applied: it is skipped, quietly, and Apply returns
// success on a boot that created none of its tables. Failing before
// any DDL runs is the only way that surfaces.
func (s *Set) Validate() error { return validate(s.All()) }

func validate(migrations []Migration) error {
	seen := map[string]bool{}
	for _, migration := range migrations {
		id := migration.ID
		if !seen[id] {
			seen[id] = true
			continue
		}
		ns, _, qualified := strings.Cut(id, "/")
		if !qualified {
			return fmt.Errorf("migrate: duplicate migration id %q in this "+
				"boot set: the ledger keys on id alone, so the second one "+
				"would be recorded as already applied and never run", id)
		}
		return fmt.Errorf("migrate: duplicate migration id %q in this boot set: two of the merged sets "+
			"use the namespace %q, so the second %q would be recorded as already applied and never run — "+
			"its tables would never be created and the boot would still report success. An app package "+
			"named after a framework subsystem produces exactly this (`rastrillo new %s` gives the app "+
			"the %q namespace too); rename the app's migrate namespace so the two do not collide",
			id, ns, id, ns, ns)
	}
	return nil
}

var databases = []dialect.Dialect{
	dialect.SQLite, dialect.MySQL, dialect.Postgres,
}

// All returns the migrations in apply order, with namespace-qualified
// IDs: SQLite's, or those of the database On named.
func (s *Set) All() []Migration { return s.on(s.home) }

// AllOn is All for one database. It is an error when a package in the
// set has migrations but none for that database, which means the package
// does not work on it.
func (set *Set) AllOn(database dialect.Dialect) ([]Migration, error) {
	if err := set.unread[database]; err != nil {
		return nil, err
	}
	if lacking := set.without(database); len(lacking) > 0 {
		return nil, fmt.Errorf("migrate: %q has no migrations for %s, so "+
			"it cannot be used on that database yet",
			strings.Join(lacking, `", "`), database)
	}
	return set.on(database), nil
}

// without names the namespaces with no migrations for database.
func (set *Set) without(database dialect.Dialect) []string {
	if set.merged {
		return set.lacking[database]
	}
	some := slices.ContainsFunc(set.lists[:], func(list []Migration) bool {
		return len(list) > 0
	})
	if !some || len(set.lists[database]) > 0 {
		return nil
	}
	if database == dialect.SQLite && set.home == dialect.SQLite {
		// An app's set may be empty, and files for another database, which
		// it may not have put there for us, do not change that.
		return nil
	}
	return []string{set.namespace}
}

func (set *Set) on(database dialect.Dialect) []Migration {
	out := make([]Migration, 0, len(set.lists[database]))
	for _, migration := range set.lists[database] {
		if set.namespace != "" {
			migration.ID = set.namespace + "/" + migration.ID
		}
		out = append(out, migration)
	}
	return out
}

// wsAroundPunct drops whitespace adjacent to punctuation that SQL
// formatters routinely move onto its own line — "(", ")", ",", ";" —
// after whitespace runs have already been collapsed. Without this, a
// token glued to punctuation with no space in one formatting (e.g.
// "(id") tokenises differently than the same spot after a newline is
// inserted there (e.g. "(\n  id"), and Checksum would wrongly treat
// reformatting as an edit.
var wsAroundPunct = regexp.MustCompile(`\s*([(),;])\s*`)

// Checksum detects a migration edited after it was applied. Whitespace
// is normalised — runs collapsed, then dropped around "(", ")", ",",
// ";" — so reformatting does not raise a false alarm; the cost is that
// a change confined to whitespace inside a string literal goes
// unnoticed, which is an acceptable trade for a change-detector.
func Checksum(sql string) string {
	s := strings.Join(strings.Fields(sql), " ")
	s = wsAroundPunct.ReplaceAllString(s, "$1")
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
