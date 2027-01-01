package migrate

import (
	"context"
	"database/sql"
	"slices"
)

// knownPriors are the ledger-less schemas deployed databases are known
// to have besides the two adoption always tries (the whole set, and the
// set without its post-adoption migrations). Each names the
// post-adoption migrations such a database had already run. Adoption is
// never inferred from other combinations: a backfill changes rows, not
// tables, so a schema that matches cannot say whether it ran.
var knownPriors = [][]string{
	// Before sessions' parent_hash: passkey's credential details had
	// run, through passkey's own post-adoption migration.
	{"passkey/0002_credential_details"},
}

// tablesSince are the migrations of Rastrillo's packages that only add
// tables, and came after a release that adopted a database that had run the
// whole set. Without them the set is what that release had, so a match says
// what it said there: everything else has run, an app's own post-adoption
// migrations included.
var tablesSince = []string{"passkey/0003_discover"}

// adoptedBefore is the set without tablesSince, the set without its
// post-adoption migrations, or the set as a known prior schema had it:
// what a ledger-less database that matches it has already run, to stamp,
// the rest running after as pending migrations, backfills included. It is
// nil when the database matches none of them. A candidate that will not
// replay, an app's index on a column a post-adoption migration adds say,
// is no match, and the next is tried; only the context's error returns
// early, so a timed-out boot is not reported as a schema mismatch.
func adoptedBefore(
	ctx context.Context, live Snapshot, migrations []Migration,
) ([]Migration, error) {
	var shapes [][]Migration
	if before := withoutTablesSince(migrations); len(before) <
		len(migrations) {
		shapes = append(shapes, before)
	}
	for _, ran := range append([][]string{nil}, knownPriors...) {
		if subset, ok := withRan(migrations, ran); ok {
			shapes = append(shapes, subset)
		}
	}
	for _, subset := range shapes {
		lines, err := adoptionDiff(ctx, live, subset)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && len(lines) == 0 {
			return subset, nil
		}
	}
	return nil, nil
}

// adoptBefore stamps what adoptedBefore matched and says how many. The
// post-adoption migrations left out stay unrecorded for the caller to
// run, in order, each in its own transaction like any pending
// migration. done is false, with nothing written, when nothing matched.
func adoptBefore(
	ctx context.Context, conn *sql.Conn, live Snapshot,
	migrations []Migration,
) (stamped int, done bool, err error) {
	matched, err := adoptedBefore(ctx, live, migrations)
	if err != nil {
		return 0, true, err
	}
	if matched == nil {
		return 0, false, nil
	}
	return len(matched), true, stampRows(ctx, conn, matched, "")
}

func withoutTablesSince(migrations []Migration) []Migration {
	return slices.DeleteFunc(slices.Clone(migrations),
		func(migration Migration) bool {
			return slices.Contains(tablesSince, migration.ID)
		})
}

// withRan is migrations with only the post-adoption ones named in ran.
// ok is false when the result is the whole set, which adopt has tried,
// or when migrations lacks one ran names, so the prior is not this set's.
func withRan(migrations []Migration, ran []string) ([]Migration, bool) {
	keep := map[string]bool{}
	for _, id := range ran {
		keep[id] = true
	}
	var subset []Migration
	for _, migration := range migrations {
		if !migration.PostAdoption || keep[migration.ID] {
			subset = append(subset, migration)
			delete(keep, migration.ID)
		}
	}
	whole := len(subset) == len(migrations)
	return subset, len(keep) == 0 && !whole
}
