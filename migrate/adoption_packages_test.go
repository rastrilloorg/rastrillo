package migrate_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/apitoken"
	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/blobs"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/eventlog"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/migrate/modeldiff"
	"amadan.net/rastrillo/rastrillo/passkey"
	"amadan.net/rastrillo/rastrillo/ratelimit"
	"amadan.net/rastrillo/rastrillo/secondfactor"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/rastrillo/signin"
	"amadan.net/rastrillo/rastrillo/totp"
)

// legacySQL is each package's schema exactly as it shipped before the
// migrate conversion — main's `Migrations []string` as of v0.16.0,
// copied verbatim. A deployed database was built from these
// statements, so adopting one must produce zero DDL.
//
// These lists track main, not history: when main adds a statement to a
// package's Migrations (eventlog_writer, passkey_recovery_codes), it
// lands here too, or the test proves adoption against a schema nobody
// runs any more.
var legacySQL = map[string][]string{
	"sessions": {`CREATE TABLE IF NOT EXISTS sessions (
	  token_hash TEXT PRIMARY KEY,
	  subject    TEXT NOT NULL,
	  method     TEXT NOT NULL DEFAULT '',
	  auth_time  TEXT NOT NULL DEFAULT '',
	  created_at TEXT NOT NULL,
	  expires_at TEXT NOT NULL
	);`},
	"blobs": {`CREATE TABLE IF NOT EXISTS blobs (
	  hash         TEXT    PRIMARY KEY,
	  content_type TEXT    NOT NULL,
	  size         INTEGER NOT NULL,
	  data         BLOB    NOT NULL
	);`},
	"eventlog": {`CREATE TABLE IF NOT EXISTS eventlog (
	  stream  TEXT    NOT NULL,
	  writer  TEXT    NOT NULL,
	  seq     INTEGER NOT NULL,
	  lamport INTEGER NOT NULL,
	  ts      TEXT    NOT NULL,
	  actor   TEXT    NOT NULL,
	  kind    TEXT    NOT NULL,
	  payload TEXT    NOT NULL,
	  PRIMARY KEY (stream, writer, seq)
	);`,
		`CREATE INDEX IF NOT EXISTS eventlog_merge_order
	  ON eventlog (stream, lamport, ts, writer, seq);`,
		`CREATE TABLE IF NOT EXISTS eventlog_writer (
	  id     INTEGER PRIMARY KEY CHECK (id = 1),
	  writer TEXT    NOT NULL
	);`},
	"passkey": {`CREATE TABLE IF NOT EXISTS passkey_credentials (
	  id         TEXT PRIMARY KEY,
	  subject    TEXT NOT NULL,
	  public_key BLOB NOT NULL,
	  sign_count INTEGER NOT NULL DEFAULT 0,
	  created_at TEXT NOT NULL
	);`,
		`CREATE INDEX IF NOT EXISTS passkey_credentials_subject
	  ON passkey_credentials (subject);`,
		`CREATE TABLE IF NOT EXISTS passkey_challenges (
	  challenge  TEXT PRIMARY KEY,
	  subject    TEXT NOT NULL,
	  purpose    TEXT NOT NULL,
	  expires_at TEXT NOT NULL
	);`,
		`CREATE TABLE IF NOT EXISTS passkey_pending (
	  token_hash TEXT PRIMARY KEY,
	  subject    TEXT NOT NULL,
	  method     TEXT NOT NULL DEFAULT '',
	  return_to  TEXT NOT NULL DEFAULT '',
	  expires_at TEXT NOT NULL
	);`,
		`CREATE TABLE IF NOT EXISTS passkey_recovery_codes (
	  code_hash  TEXT PRIMARY KEY,
	  subject    TEXT NOT NULL,
	  created_at TEXT NOT NULL
	);`,
		`CREATE INDEX IF NOT EXISTS passkey_recovery_codes_subject
	  ON passkey_recovery_codes (subject);`},
}

// legacyAuthSQL is auth's pre-conversion Migrations. It gets its own
// variable rather than a legacySQL entry because auth is the one
// package whose Set cannot be adopted alone: auth/0002 backfills into
// the `sessions` table, so replaying auth.Schema by itself fails on a
// table no auth migration creates. A real deployed app composes
// migrate.Merge(sessions.Schema, auth.Schema), and that is what the
// test below adopts.
var legacyAuthSQL = []string{
	`CREATE TABLE IF NOT EXISTS auth_links (
	  hash       TEXT PRIMARY KEY,
	  address    TEXT NOT NULL,
	  purpose    TEXT NOT NULL,
	  expires_at TEXT NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS auth_sessions (
	  token_hash TEXT PRIMARY KEY,
	  address    TEXT NOT NULL,
	  method     TEXT NOT NULL,
	  auth_time  TEXT NOT NULL DEFAULT '',
	  created_at TEXT NOT NULL,
	  expires_at TEXT NOT NULL
	);`,
}

func TestPackagesAdoptLegacyDatabases(t *testing.T) {
	sets := map[string]*migrate.Set{
		"sessions": sessions.Schema,
		"blobs":    blobs.Schema,
		"eventlog": eventlog.Schema,
		"passkey":  passkey.Schema,
	}
	for name, stmts := range legacySQL {
		t.Run(name, func(t *testing.T) {
			d, err := db.Open(filepath.Join(t.TempDir(), name+".db"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			for _, s := range stmts {
				if err := d.G.Exec(s).Error; err != nil {
					t.Fatal(err)
				}
			}
			r, err := migrate.Apply(context.Background(), d, sets[name])
			if err != nil {
				t.Fatalf("a database built from the shipped Migrations must adopt cleanly: %v", err)
			}
			// Adoption runs no DDL against a live database — except a
			// migration that declares itself post-adoption, which is
			// the one kind allowed to touch an adopted table.
			later := map[string]bool{}
			for _, m := range sets[name].All() {
				if m.PostAdoption {
					later[m.ID] = true
				}
			}
			for _, id := range r.Applied {
				if !later[id] {
					t.Fatalf("Result = %+v: %s ran against a live database", r, id)
				}
			}
			if !r.Adopted {
				t.Fatalf("Result = %+v, want adopted", r)
			}
			// Idempotent second boot.
			if r2, err := migrate.Apply(context.Background(), d, sets[name]); err != nil || len(r2.Applied) != 0 {
				t.Fatalf("second boot: %+v, %v", r2, err)
			}
		})
	}
}

// TestPostAdoptionMigrationRunsOnAnAdoptedDatabase pins the one way an
// adoption-era table can change: a database built from passkey's old
// Migrations []string adopts through 0001 and then RUNS 0002, so the
// columns 0002 adds exist afterwards — and a ledger-less database that
// already has them adopts whole.
func TestPostAdoptionMigrationRunsOnAnAdoptedDatabase(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "legacy.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, s := range legacySQL["passkey"] {
		if err := d.G.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := d.G.Exec(`INSERT INTO passkey_credentials (id, subject, public_key, sign_count, created_at) VALUES ('c1', 'alice', x'00', 0, 'then')`).Error; err != nil {
		t.Fatal(err)
	}
	r, err := migrate.Apply(context.Background(), d, passkey.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"passkey/0002_credential_details",
		"passkey/0003_discover"}; !r.Adopted ||
		!slices.Equal(r.Applied, want) {
		t.Fatalf("Result = %+v, want adopted through 0001 with %v applied",
			r, want)
	}
	var label string
	if err := d.G.Raw(`SELECT label FROM passkey_credentials WHERE id = 'c1'`).Scan(&label).Error; err != nil {
		t.Fatalf("the post-adoption column is missing: %v", err)
	}
	// A ledger-less database already at the full shape adopts whole.
	d2, err := db.Open(filepath.Join(t.TempDir(), "current.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	for _, m := range passkey.Schema.All() {
		if err := d2.G.Exec(m.SQL).Error; err != nil {
			t.Fatal(err)
		}
	}
	r2, err := migrate.Apply(context.Background(), d2, passkey.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if !r2.Adopted || len(r2.Applied) != 0 {
		t.Fatalf("Result = %+v, want adopted whole", r2)
	}
}

func TestPackagesApplyToEmptyDatabase(t *testing.T) {
	for name, s := range map[string]*migrate.Set{
		"sessions":     sessions.Schema,
		"blobs":        blobs.Schema,
		"eventlog":     eventlog.Schema,
		"passkey":      passkey.Schema,
		"secondfactor": secondfactor.Schema,
		"totp":         totp.Schema,
		"apitoken":     apitoken.Schema,
		"signin":       signin.Schema,
		"ratelimit":    ratelimit.Schema,
	} {
		t.Run(name, func(t *testing.T) {
			d, err := db.Open(filepath.Join(t.TempDir(), name+".db"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if _, err := migrate.Apply(context.Background(), d, s); err != nil {
				t.Fatal(err)
			}
			// Idempotent second boot.
			if _, err := migrate.Apply(context.Background(), d, s); err != nil {
				t.Fatalf("second boot: %v", err)
			}
		})
	}
}

// TestAuthAdoptsLegacyDatabase is design §7's per-package adoption
// test for auth, the one package it could not be written for in the
// obvious shape. auth/0002 backfills into the `sessions` table, so
// replaying auth.Schema alone fails on a table no auth migration
// creates — the set only makes sense composed, exactly as a real app
// composes it, and that composition is what a deployed database has
// to adopt.
//
// Adoption stamps 0002 without running it, which is correct here: the
// database already has the sessions core, so its rows were moved by
// the old Migrations []string long before this boot. The pre-
// sessions-core database, where that is not true, is covered in
// auth/auth_test.go — Apply refuses it outright.
func TestAuthAdoptsLegacyDatabase(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "auth.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, s := range append(append([]string{}, legacySQL["sessions"]...), legacyAuthSQL...) {
		if err := d.G.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	r, err := migrate.Apply(context.Background(), d, migrate.Merge(sessions.Schema, auth.Schema))
	if err != nil {
		t.Fatalf("a database built from the shipped Migrations must adopt cleanly: %v", err)
	}
	composed := migrate.Merge(sessions.Schema, auth.Schema)
	if !r.Adopted || ranBeyondPostAdoption(composed, r.Applied) {
		t.Fatalf("Result = %+v, want adopted with no DDL but the "+
			"post-adoption migrations applied", r)
	}
}

// ranBeyondPostAdoption reports whether applied names a migration of
// set that is not post-adoption: the only kind adoption may run against
// a live database, the one way an adoption-era table gains a column.
func ranBeyondPostAdoption(set *migrate.Set, applied []string) bool {
	later := map[string]bool{}
	for _, migration := range set.All() {
		if migration.PostAdoption {
			later[migration.ID] = true
		}
	}
	for _, id := range applied {
		if !later[id] {
			return true
		}
	}
	return false
}

// storeMigrations stands in for a manifest resource's generated
// gen/store/<name>/migrations.go: a raw []string the app wraps into a
// *migrate.Set by hand, the way examples/notes does.
var storeMigrations = []string{
	`CREATE TABLE IF NOT EXISTS invoices (
	  id       INTEGER PRIMARY KEY AUTOINCREMENT,
	  user_id  INTEGER NOT NULL,
	  cents    INTEGER NOT NULL
	);`,
	`CREATE INDEX IF NOT EXISTS idx_invoices_user_id ON invoices (user_id);`,
}

// appNote is the app's own GORM model — the third of the three ways a
// table gets into a real database.
type appNote struct {
	ID     int64
	UserID int64 `gorm:"index:idx_app_notes_user_id"`
	Title  string
}

func (appNote) TableName() string { return "app_notes" }

// TestWholeAppAdoptsItsComposedBootSchema is the shape of every real
// deployed database, and nothing else covered it.
//
// The per-package tests above each adopt one Set against one package's
// legacy SQL. A real app is all three mechanisms at once: GORM
// AutoMigrate for its own models, a framework subsystem's raw
// Migrations, and a manifest resource's generated store — built
// separately, by three different code paths, into one file with no
// ledger. Boot then hands migrate.Apply a single composed BootSchema
// and every one of those tables has to be recognised, or the app
// refuses to boot on a fleet it was supposed to adopt silently.
//
// The assertion that matters is Applied being empty: adoption must
// stamp, never run. A single CREATE TABLE escaping here would fail
// against a live database on the first wake after deploy.
func TestWholeAppAdoptsItsComposedBootSchema(t *testing.T) {
	ctx := context.Background()

	// The app's own migration is what `rastrillo migration generate`
	// writes for these models on a fresh app — generated rather than
	// transcribed, so it cannot drift from what AutoMigrate builds
	// below.
	changes, err := modeldiff.Generate(ctx, nil, []any{&appNote{}})
	if err != nil {
		t.Fatal(err)
	}
	var appSQL strings.Builder
	for _, c := range changes {
		appSQL.WriteString(strings.TrimSpace(c.SQL))
		appSQL.WriteString("\n")
	}

	storeSet := &migrate.Set{}
	storeSet.Add(migrate.Migration{ID: "0001_init", SQL: strings.Join(storeMigrations, "\n")})
	appSet := &migrate.Set{}
	appSet.Add(migrate.Migration{ID: "0001_init", SQL: appSQL.String()})

	// migrate.Set's namespace is unexported, so the namespaces come
	// from FromFS in real code; here Merge is fed sets built through
	// the exported Add, which leaves them unqualified. Qualify them by
	// hand so the composed IDs look like an app's real boot set and
	// the two 0001_inits do not collide.
	boot := migrate.Merge(sessions.Schema, eventlog.Schema,
		namespaced("store", storeSet), namespaced("app", appSet))

	d, err := db.Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Built the pre-branch way, by all three mechanisms.
	for _, s := range append(append([]string{}, legacySQL["sessions"]...), // the subsystems'
		legacySQL["eventlog"]...) { // raw Migrations
		if err := d.G.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range storeMigrations { // the generated store's raw Migrations
		if err := d.G.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := d.G.AutoMigrate(&appNote{}); err != nil { // the app's own models
		t.Fatal(err)
	}
	// A row in each, so a rebuild or a re-created table cannot pass
	// unnoticed.
	if err := d.G.Exec(`INSERT INTO app_notes (id, user_id, title) VALUES (1, 7, 'hi')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := d.G.Exec(`INSERT INTO invoices (id, user_id, cents) VALUES (1, 7, 500)`).Error; err != nil {
		t.Fatal(err)
	}

	r, err := migrate.Apply(ctx, d, boot)
	if err != nil {
		t.Fatalf("a real deployed database must adopt its composed BootSchema: %v", err)
	}
	if !r.Adopted {
		t.Fatalf("Result = %+v, want Adopted", r)
	}
	if ranBeyondPostAdoption(boot, r.Applied) {
		t.Fatalf("Applied = %v, want only post-adoption migrations — "+
			"adoption runs no other DDL against a live database", r.Applied)
	}
	if r.Skipped+len(r.Applied) != len(boot.All()) {
		t.Fatalf("Skipped = %d and applied %d, want all %d accounted for",
			r.Skipped, len(r.Applied), len(boot.All()))
	}
	for _, table := range []string{"app_notes", "invoices"} {
		var n int64
		d.G.Raw("SELECT count(*) FROM " + table).Scan(&n)
		if n != 1 {
			t.Fatalf("%s has %d rows, want the pre-existing row intact", table, n)
		}
	}
	// And the second boot is a plain no-op, not a second adoption.
	r2, err := migrate.Apply(ctx, d, boot)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Adopted || len(r2.Applied) != 0 {
		t.Fatalf("second boot = %+v, want a quiet skip of everything", r2)
	}
}

// namespaced qualifies a hand-built Set's IDs the way FromFS's
// namespace would. Merge is the only exported thing that qualifies,
// and it qualifies from the Set's own unexported namespace field.
func namespaced(ns string, s *migrate.Set) *migrate.Set {
	out := &migrate.Set{}
	for _, m := range s.All() {
		m.ID = ns + "/" + m.ID
		out.Add(m)
	}
	return out
}

// A ledger-less database can already hold one package's post-adoption
// columns and not another's: here sessions as it shipped before
// parent_hash, beside passkey with its credential details. It matches
// neither the whole set nor the set without every post-adoption
// migration, and must still adopt, running only sessions' 0002 and what
// passkey has added since.
func TestAdoptionRunsOnlyThePostAdoptionMigrationsADatabaseLacks(
	t *testing.T,
) {
	database, err := db.Open(filepath.Join(t.TempDir(), "prior.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	prior := append([]string{}, legacySQL["sessions"]...)
	for _, migration := range passkey.Schema.All()[:2] {
		prior = append(prior, migration.SQL)
	}
	for _, statement := range prior {
		if err := database.G.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	set := migrate.Merge(sessions.Schema, passkey.Schema)
	result, err := migrate.Apply(context.Background(), database, set)
	if err != nil {
		t.Fatalf("the prior sessions-and-passkey schema must adopt: %v", err)
	}
	if want := []string{"sessions/0002_parent",
		"passkey/0003_discover"}; !result.Adopted ||
		!slices.Equal(result.Applied, want) {
		t.Fatalf("Result = %+v, want adopted with %v applied and "+
			"nothing else", result, want)
	}
	if err := database.G.Exec(
		`SELECT parent_hash FROM sessions LIMIT 1`).Error; err != nil {
		t.Fatalf("parent_hash is missing after adoption: %v", err)
	}
}

// A database without a ledger that had run everything in v0.69.0 was adopted
// there, whatever packages and migrations of its own it had. It must still
// be, and gain only what passkey has added since. The app's own 0002 would
// count twice if it ran again.
func TestAdoptionTakesTheSchemaBeforePasskeysDiscoverTables(t *testing.T) {
	app := migrate.MustFromFS(fstest.MapFS{
		"migrations/0001_init.sql": {Data: []byte(
			`CREATE TABLE tallies (total INTEGER NOT NULL);`)},
		"migrations/0002_double.sql": {Data: []byte(
			"-- rastrillo: post-adoption\n" +
				`UPDATE tallies SET total = total * 2;`)},
	}, "app")
	money := migrate.Merge(eventlog.Schema, eventlog.MoneySchema)
	for name, others := range map[string]*migrate.Set{
		"passkey alone": {},
		"sessions":      sessions.Schema,
		"money":         money,
		"everything":    migrate.Merge(sessions.Schema, money, app),
	} {
		t.Run(name, func(t *testing.T) {
			adoptsAllButDiscover(t, migrate.Merge(others, passkey.Schema))
		})
	}
}

func adoptsAllButDiscover(t *testing.T, set *migrate.Set) {
	const added = "passkey/0003_discover"
	database, err := db.Open(filepath.Join(t.TempDir(), "prior.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, migration := range set.All() {
		if migration.ID == added {
			continue
		}
		if err := database.G.Exec(migration.SQL).Error; err != nil {
			t.Fatal(err)
		}
	}
	result, err := migrate.Apply(context.Background(), database, set)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Adopted || !slices.Equal(result.Applied, []string{added}) {
		t.Fatalf("Result = %+v, want adopted with only %s applied", result,
			added)
	}
}

// A post-adoption backfill must run on a database from before it, even
// when replaying it alone would leave the schema just as the database
// has it: a backfill changes rows, not tables, so the schema cannot say
// whether it ran. Here 0002 adds a column and 0003 rewrites old rows;
// the database has neither, so both run.
func TestAdoptionNeverStampsABackfillItDidNotRun(t *testing.T) {
	set := migrate.MustFromFS(fstest.MapFS{
		"migrations/0001_init.sql": {Data: []byte(
			`CREATE TABLE notes (body TEXT NOT NULL);`)},
		"migrations/0002_shade.sql": {Data: []byte(
			"-- rastrillo: post-adoption\n" +
				`ALTER TABLE notes ADD COLUMN shade TEXT;`)},
		"migrations/0003_rename.sql": {Data: []byte(
			"-- rastrillo: post-adoption\n" +
				`UPDATE notes SET body = 'new' WHERE body = 'old';`)},
	}, "notes")
	database, err := db.Open(filepath.Join(t.TempDir(), "notes.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, statement := range []string{
		`CREATE TABLE notes (body TEXT NOT NULL);`,
		`INSERT INTO notes (body) VALUES ('old');`,
	} {
		if err := database.G.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	result, err := migrate.Apply(context.Background(), database, set)
	if err != nil {
		t.Fatal(err)
	}
	var body string
	if err := database.G.Raw(`SELECT body FROM notes`).Scan(&body).
		Error; err != nil || body != "new" {
		t.Fatalf("Result = %+v; the row reads %q (%v), want the backfill "+
			"run and \"new\"", result, body, err)
	}
}

// An app's own migration can depend on a post-adoption column, as an
// index on passkey's label does, so the set without the post-adoption
// migrations will not even replay. That is no match, not a refusal:
// adoption goes on to the known prior schema, which this database has.
func TestAdoptionGoesOnPastABaseThatWillNotReplay(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	index := `CREATE INDEX passkey_label ON passkey_credentials (label);`
	app := migrate.MustFromFS(fstest.MapFS{
		"migrations/0001_label_index.sql": {Data: []byte(index)},
	}, "app")
	prior := append([]string{}, legacySQL["sessions"]...)
	for _, migration := range passkey.Schema.All()[:2] {
		prior = append(prior, migration.SQL)
	}
	for _, statement := range append(prior, index) {
		if err := database.G.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	set := migrate.Merge(sessions.Schema, passkey.Schema, app)
	result, err := migrate.Apply(context.Background(), database, set)
	if err != nil {
		t.Fatalf("the prior schema with the app's index must adopt: %v", err)
	}
	if want := []string{"sessions/0002_parent",
		"passkey/0003_discover"}; !result.Adopted ||
		!slices.Equal(result.Applied, want) {
		t.Fatalf("Result = %+v, want adopted with %v applied and "+
			"nothing else", result, want)
	}
}
