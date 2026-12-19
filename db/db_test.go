package db

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestOpenWALAndPing(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var jm string
	if err := d.G.Raw("PRAGMA journal_mode").Scan(&jm).Error; err != nil {
		t.Fatal(err)
	}
	if jm != "wal" {
		t.Fatalf("journal_mode = %q, want wal", jm)
	}
}

// TestSecureDeleteOnTheWriterSticks pins the one actionable half of
// skill/data.md's "deleting a secret from SQLite does not unwrite it".
//
// PRAGMA secure_delete is per-connection, so an app that sets it as a
// statement rather than in the DSN is relying on the writer pool being
// capped at one connection — which it is (Open), and which is exactly
// the kind of fact that gets changed for a good reason by someone who
// has never read the paragraph that depends on it. Raise the writer
// cap and this fails, which is the moment to move the pragma into the
// DSN instead of discovering later that a value an app promised not to
// keep is sitting in a freed page.
//
// What this deliberately does NOT claim is that secure_delete makes
// the file safe. It cleans app.db after a checkpoint and never touches
// app.db-wal, where a written value lands first and where anything
// shipping WAL frames will already have read it. Measured by writing a
// value, deleting it and grepping the raw bytes; the conclusion is in
// SKILL.md because the fix is "do not write it", not a pragma.
// The event log's stream prefixes are byte ranges, which SQLite's
// text order matches only in UTF-8, so Open refuses a UTF-16 file, and
// still opens a UTF-8 one. The refusal and the docs offer no command to
// convert it: .dump and .recover cut text at a NUL in any column, and a
// path pasted into a shell line would be read as shell.
func TestOpenRefusesAUTF16Database(t *testing.T) {
	for encoding, refused := range map[string]bool{
		"UTF-16le": true, "UTF-16be": true, "UTF-8": false,
	} {
		path := filepath.Join(t.TempDir(), "app.db")
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = raw.Exec(`PRAGMA encoding = '` + encoding + `';
			CREATE TABLE fixes_the_encoding (x)`)
		raw.Close()
		if err != nil {
			t.Fatal(err)
		}
		opened, err := Open(path, nil)
		if err == nil {
			opened.Close()
		}
		if refused && (err == nil ||
			!strings.Contains(err.Error(), strconv.Quote(path)) ||
			!strings.Contains(err.Error(), "#a-utf-16-database") ||
			!strings.Contains(err.Error(), "do not convert it")) {
			t.Errorf("Open on a %s database: %v, want a refusal naming "+
				"the quoted path and the docs", encoding, err)
		}
		if !refused && err != nil {
			t.Errorf("Open on a %s database: %v", encoding, err)
		}
	}
	page, err := os.ReadFile("../docs/site/reference/db.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(page),
		"\n### A UTF-16 database\n")
	section, _, _ = strings.Cut(section, "\n## ")
	if !found {
		t.Fatal("the refusal links a section db.md does not have")
	}
	if strings.Contains(section, "```") ||
		!strings.Contains(section, "Do not convert") ||
		!strings.Contains(section, "open an issue") {
		t.Errorf("db.md's UTF-16 section must say keep the file and open "+
			"an issue, with no command to convert it:\n%s", section)
	}
}

func TestSecureDeleteOnTheWriterSticks(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.G.Exec("PRAGMA secure_delete = ON").Error; err != nil {
		t.Fatal(err)
	}
	// Real writes in between: the pragma has to survive the pool
	// handing the connection back and out again, which is the whole
	// question.
	if err := d.G.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if err := d.G.Exec(`INSERT INTO t (v) VALUES (?)`, i).Error; err != nil {
			t.Fatal(err)
		}
	}

	var on int
	// Through the writer's own *sql.DB, not d.G: dbresolver sends a
	// bare Raw to the READER pool, which never had the pragma set and
	// would report 0 no matter what the writer is doing.
	if err := d.writer.QueryRow("PRAGMA secure_delete").Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != 1 {
		t.Errorf("secure_delete on the writer reads %d after eight writes, want 1 — "+
			"the writer pool is no longer one connection, so setting this pragma as a "+
			"statement reaches only whichever connection ran it (skill/data.md)", on)
	}
}

// TestReadDuringOpenRows is the single-connection-deadlock regression:
// with one shared connection, an open *sql.Rows plus any second query
// hangs forever. The reader pool must allow a second concurrent read.
func TestReadDuringOpenRows(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.G.Exec("CREATE TABLE t (n INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	if err := d.G.Exec("INSERT INTO t VALUES (1), (2)").Error; err != nil {
		t.Fatal(err)
	}
	rows, err := d.reader.Query("SELECT n FROM t")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	rows.Next() // hold the first result set open...
	var n int
	// ...and issue a second read; this must not hang.
	if err := d.G.Raw("SELECT count(*) FROM t").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
}

// TestRecordNotFoundNotLogged pins IgnoreRecordNotFoundError: a scoped
// by-ID miss is the 404 contract's routine outcome and must not spam
// the log, while real errors still land there.
func TestRecordNotFoundNotLogged(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.G.Exec("CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT)").Error; err != nil {
		t.Fatal(err)
	}

	// The assertion is about the by-ID miss below, not the setup: a
	// slow CI runner can trip the 200ms SLOW SQL warning on the CREATE
	// TABLE itself (observed at 452ms on a GitHub runner), so start
	// measuring from here.
	buf.Reset()

	var got struct{ ID int64 }
	err = d.G.Table("notes").Where("id = ?", 99).Take(&got).Error
	if err != gorm.ErrRecordNotFound {
		t.Fatalf("err = %v, want ErrRecordNotFound", err)
	}
	if s := buf.String(); s != "" {
		t.Errorf("record-not-found produced log output: %q", s)
	}

	if err := d.G.Exec("SELECT * FROM no_such_table").Error; err == nil {
		t.Fatal("bad SQL did not error")
	}
	if !strings.Contains(buf.String(), "no_such_table") {
		t.Errorf("real error missing from log output: %q", buf.String())
	}
}

// TestConstraintErrorsTranslate pins TranslateError + the fork's
// Translate: a UNIQUE violation surfaces as gorm.ErrDuplicatedKey and
// an FK violation as gorm.ErrForeignKeyViolated — the sentinels GORM
// apps test against with errors.Is.
func TestConstraintErrorsTranslate(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, stmt := range []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT UNIQUE)",
		"CREATE TABLE notes (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id))",
		"INSERT INTO users (id, email) VALUES (1, 'a@example.com')",
	} {
		if err := d.G.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}

	err = d.G.Exec("INSERT INTO users (id, email) VALUES (2, 'a@example.com')").Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Errorf("duplicate email: err = %v, want gorm.ErrDuplicatedKey", err)
	}
	err = d.G.Exec("INSERT INTO notes (user_id) VALUES (99)").Error
	if !errors.Is(err, gorm.ErrForeignKeyViolated) {
		t.Errorf("dangling user_id: err = %v, want gorm.ErrForeignKeyViolated", err)
	}
}

func TestWriterSerialized(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := d.writer.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("writer MaxOpenConnections = %d, want 1", got)
	}
}

// A time.Time in a bare numeric zone (as mail.ParseDate yields for a
// "+0100" Date header) must come back as a time, not a string the
// driver could not parse.
func TestTimesInNumericZonesRoundTrip(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.G.Exec("CREATE TABLE stamps (id INTEGER PRIMARY KEY, at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	in := time.Date(2026, 8, 30, 13, 44, 12, 0, time.FixedZone("", 3600))
	if err := d.G.Exec("INSERT INTO stamps (at) VALUES (?)", in).Error; err != nil {
		t.Fatal(err)
	}
	var out time.Time
	if err := d.G.Raw("SELECT at FROM stamps").Scan(&out).Error; err != nil {
		t.Fatalf("scan: %v", err)
	}
	if !out.Equal(in) {
		t.Fatalf("got %v, want %v", out, in)
	}
}

// SQLite's own date functions must read what the driver writes. The
// driver's default layout, time.Time.String(), made julianday and date
// return NULL, so raw SQL doing date arithmetic in an app got nothing
// back while every scan into a time.Time still worked. A bare
// time.Now() is the worst case: it carries a monotonic reading, which
// String() wrote into the column as " m=+0.000123".
func TestSQLiteDateFunctionsReadStoredTimes(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.G.Exec("CREATE TABLE stamps (id INTEGER PRIMARY KEY, at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if !strings.Contains(now.String(), " m=") {
		t.Fatalf("test premise wrong: time.Now() has no monotonic reading: %v", now)
	}
	earlier := time.Date(2026, 8, 30, 23, 30, 0, 0, time.FixedZone("", 3600))
	for _, at := range []time.Time{now, earlier} {
		if err := d.G.Exec("INSERT INTO stamps (at) VALUES (?)", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	var row struct {
		Seconds *float64
		Day     *string
	}
	if err := d.G.Raw(`SELECT (julianday(MAX(at)) - julianday(MIN(at))) * 86400.0 AS seconds,
		(SELECT date(at) FROM stamps WHERE id = 2) AS day FROM stamps`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Seconds == nil {
		t.Fatal("julianday returned NULL for a stored time")
	}
	if want := now.Sub(earlier).Seconds(); *row.Seconds < want-1 || *row.Seconds > want+1 {
		t.Errorf("julianday difference = %v seconds, want %v", *row.Seconds, want)
	}
	// 23:30 at +01:00 is 22:30 UTC the same day; date() reads the offset.
	if row.Day == nil || *row.Day != "2026-08-30" {
		t.Errorf("date(at) = %v, want 2026-08-30", row.Day)
	}
}

// Every time is stored in UTC, whatever zone it arrives in: a bare
// time.Now() on a machine that is not in UTC, and a parsed Date header's
// "+0900". SQL that compares stored times as text (WHERE at < ?, ORDER BY
// at) agrees with the instants only while every row is in one zone:
// stored as it came, 15:00+09:00 sorts after 12:00+00:00 though it is
// six hours earlier.
func TestTimesAreStoredInUTCWhateverZoneTheyArriveIn(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("CEST", 2*60*60)
	t.Cleanup(func() { time.Local = local })

	d, err := Open(filepath.Join(t.TempDir(), "t.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.G.Exec("CREATE TABLE stamps (id INTEGER PRIMARY KEY, at DATETIME)").Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, off := now.Zone(); off == 0 {
		t.Fatalf("test premise wrong: time.Now() is in UTC: %v", now)
	}
	tokyo := time.Date(2026, 9, 19, 15, 0, 0, 0, time.FixedZone("", 9*60*60)) // 06:00 UTC
	noon := time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{now, tokyo, noon} {
		if err := d.G.Exec("INSERT INTO stamps (at) VALUES (?)", at).Error; err != nil {
			t.Fatal(err)
		}
	}

	var stored []string
	if err := d.G.Raw("SELECT CAST(at AS TEXT) FROM stamps ORDER BY id").Scan(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if want := now.UTC().Format("2006-01-02 15:04:05.999999999-07:00"); stored[0] != want {
		t.Errorf("time.Now() in %s stored as %q, want %q", now.Location(), stored[0], want)
	}
	if want := "2026-09-19 06:00:00+00:00"; stored[1] != want {
		t.Errorf("15:00+09:00 stored as %q, want %q", stored[1], want)
	}

	var order []int64
	if err := d.G.Raw("SELECT id FROM stamps WHERE at < ? ORDER BY at", noon.Add(time.Second)).Scan(&order).Error; err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != 2 || order[1] != 3 {
		t.Errorf("text comparison gave ids %v, want [2 3]: Tokyo's 06:00 UTC before noon", order)
	}

	var back time.Time
	if err := d.G.Raw("SELECT at FROM stamps WHERE id = 2").Scan(&back).Error; err != nil {
		t.Fatal(err)
	}
	if !back.Equal(tokyo) || back.Location() != time.UTC {
		t.Errorf("read back %v (%s), want %v in UTC", back, back.Location(), tokyo.UTC())
	}
}

// Both pools share one DSN, so both connections must say NORMAL: the
// writer because FULL makes every commit wait on an fsync (#234), the
// reader so that no pool opens the file with a different durability
// than the other.
func TestBothPoolsOpenAtSynchronousNormal(t *testing.T) {
	opened, err := Open(filepath.Join(t.TempDir(), "app.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	assertSynchronous(t, opened, 1)
}

// An app that must not lose a commit to a power cut asks for FULL, and
// gets it on both pools (#261).
func TestDurableCommitsOpensBothPoolsAtSynchronousFull(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	opened, err := Open(path, nil, DurableCommits())
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	assertSynchronous(t, opened, 2)
}

// assertSynchronous holds several reader connections at once, so the
// pool must open new ones, and each must carry the level from the DSN.
func assertSynchronous(t *testing.T, opened *DB, want int) {
	t.Helper()
	ctx := context.Background()
	connections := map[string]*sql.Conn{}
	names := []string{"writer", "reader 1", "reader 2", "reader 3"}
	for _, name := range names {
		pool := opened.reader
		if name == "writer" {
			pool = opened.writer
		}
		connection, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()
		connections[name] = connection
	}
	for name, connection := range connections {
		var level int
		row := connection.QueryRowContext(ctx, "PRAGMA synchronous")
		if err := row.Scan(&level); err != nil {
			t.Fatal(err)
		}
		if level != want {
			t.Errorf("%s synchronous = %d, want %d", name, level, want)
		}
	}
}
