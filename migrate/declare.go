package migrate

import (
	"slices"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Kind says whose data a table holds, which decides whether erasure
// ever has to look at it.
type Kind int

const (
	// Personal tables hold data about people and answer to erasure.
	Personal Kind = iota + 1
	// Shared tables hold data that belongs to no one person.
	Shared
	// System tables are the framework's own bookkeeping.
	System
)

// Holds says what sort of personal value a column carries, because an
// address and a free-text note are found and erased differently.
type Holds int

const (
	// HoldsSubject is the identifier of the person the row is about.
	HoldsSubject Holds = iota + 1
	// HoldsAddress is a contact address such as an email.
	HoldsAddress
	// HoldsUserID is the id of a signed-in user.
	HoldsUserID
	// HoldsFreeText is text a person typed, which may name anyone.
	HoldsFreeText
)

// Treatment is how erasure deals with a value, so the choice is
// written down once per table or field instead of decided at erase time.
type Treatment int

const (
	// EraseRow deletes the whole row.
	EraseRow Treatment = iota + 1
	// EraseNull clears the value and keeps the row.
	EraseNull
	// EraseTombstone replaces the value with a marker that it was erased.
	EraseTombstone
	// EraseKeep leaves the value alone and must say why in KeepReason.
	EraseKeep
)

// Owner names the column that ties a row to the person it belongs to,
// so erasing a person can find their rows. Via reaches the person
// through a parent table instead, for rows with no column of their own.
type Owner struct {
	// Column is the column on this table, or the foreign key column
	// for Via.
	Column string
	Holds  Holds
	// Parent is non-empty for Via: the table whose row owns this one.
	Parent string
}

// Subject owns a row by the column holding its subject.
func Subject(column string) Owner {
	return Owner{Column: column, Holds: HoldsSubject}
}

// Address owns a row by the column holding a contact address.
func Address(column string) Owner {
	return Owner{Column: column, Holds: HoldsAddress}
}

// UserID owns a row by the column holding a user's id.
func UserID(column string) Owner {
	return Owner{Column: column, Holds: HoldsUserID}
}

// Via owns a row through the parent table its foreign key points at.
func Via(column, parent string) Owner {
	return Owner{Column: column, Parent: parent}
}

// Field is a personal column that is not the owner, with how erasure
// treats it. It is not called Column because migrate.Column already
// describes a column in a schema snapshot.
type Field struct {
	Name  string
	Holds Holds
	Erase Treatment
}

// Data declares what one table holds, whose it is, whether changes to
// it are audited and how it is erased. It is not called Table because
// migrate.Table already describes a table in a schema snapshot.
type Data struct {
	Name string
	// Key is the primary key columns; "rowid" alone for a table
	// without one.
	Key  []string
	Kind Kind
	// Owner is zero when the table has no owner.
	Owner    Owner
	Fields   []Field
	Recorded []string
	// NotAudited is the reason the table is left out of the audit log;
	// empty means it is audited.
	NotAudited string
	Erase      Treatment
	// KeepReason is required when Erase is EraseKeep.
	KeepReason string
	Export     bool
	// Namespace is set by Declare from the Set, never by callers, so a
	// merged schema still knows which package declared each table.
	Namespace string
}

// declared is a declaration and the database whose table names it uses.
type declared struct {
	Data
	home dialect.Dialect
}

// Declare records what a table holds beside the migrations that create
// it, and stamps the Set's namespace on the declaration. It returns the
// Set so it chains like Add.
func (set *Set) Declare(decl Data) *Set {
	decl.Namespace = set.namespace
	set.declarations = append(slices.Clip(set.declarations),
		declared{decl, set.home})
	return set
}

// Retire records that this set's migrations drop tables another
// package declared. A set whose migration drops another package's table
// retires its declaration, so the declaration ends where the table
// does. Merge applies it to earlier inputs only. The names are those on the
// set's own database; see On.
func (set *Set) Retire(names ...string) *Set {
	set.retired = slices.Clip(set.retired)
	for _, name := range names {
		set.retired = append(set.retired, declared{Data{Name: name},
			set.home})
	}
	return set
}

// retire removes the accumulated declarations of the named tables.
func (set *Set) retire(names []declared) {
	set.declarations = slices.DeleteFunc(set.declarations,
		func(decl declared) bool {
			return slices.ContainsFunc(names, decl.is)
		})
}

// is whether both are one table. An app's own may have the name that a
// framework's has on SQLite, and that is another elsewhere.
func (one declared) is(other declared) bool {
	on := max(one.home, other.home) // the one that is not SQLite, if any
	return one.nameOn(on) == other.nameOn(on)
}

func (one declared) nameOn(database dialect.Dialect) string {
	if one.home == database {
		return one.Name
	}
	return database.Table(one.Name)
}

// Declarations returns the declarations in composed order, each with
// its Namespace filled.
func (set *Set) Declarations() []Data {
	var out []Data
	for _, each := range set.declarations {
		out = append(out, each.Data)
	}
	return out
}

// DeclarationsOn is Declarations with the names the tables have on
// database. A package declares its tables once, as SQLite has them;
// elsewhere they start with rastrillo_, and one that SQLite keys on its
// rowid has an id column.
func (set *Set) DeclarationsOn(database dialect.Dialect) []Data {
	out := set.Declarations()
	for index := range out {
		decl := &out[index]
		decl.Key = slices.Clone(decl.Key)
		decl.Fields = slices.Clone(decl.Fields)
		decl.Recorded = slices.Clone(decl.Recorded)
		if set.declarations[index].home == database {
			continue
		}
		decl.Name = set.declarations[index].nameOn(database)
		if decl.Owner.Parent != "" {
			decl.Owner.Parent = database.Table(decl.Owner.Parent)
		}
		for at, column := range decl.Key {
			if column == "rowid" {
				decl.Key[at] = "id"
			}
		}
	}
	return out
}
