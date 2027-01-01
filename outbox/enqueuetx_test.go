package outbox

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

type note struct{ Text string }

// foreign is a pool an app opened itself, without the settings of ours.
func foreign(t *testing.T, at string) *sql.DB {
	t.Helper()
	driver, dsn := "sqlite", at
	switch servertest.Server() {
	case dialect.MySQL:
		config, err := mysql.ParseDSN(at)
		if err != nil {
			t.Fatal(err)
		}
		config.Params = map[string]string{"sql_mode": "''"}
		if err := config.Apply(
			mysql.Charset("latin1", "latin1_swedish_ci")); err != nil {
			t.Fatal(err)
		}
		driver, dsn = "mysql", config.FormatDSN()
	case dialect.Postgres:
		driver = "pgx"
		address, err := url.Parse(at)
		if err != nil {
			t.Fatal(err)
		}
		settings := address.Query()
		settings.Set("client_encoding", "LATIN1")
		address.RawQuery = settings.Encode()
		dsn = address.String()
	}
	pool, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return pool
}

func within(t *testing.T, pool *sql.DB, change func(tx *sql.Tx) error) error {
	t.Helper()
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := change(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// An app that writes with database/sql, or through another library on the
// same database, commits an item together with its own change.
func TestEnqueueTxGoesWithTheCallersTransaction(t *testing.T) {
	at := address(t)
	database := open(t, at)
	box, err := New(database, Config{})
	if err != nil {
		t.Fatal(err)
	}
	var sent []Item[note]
	queue := Register(box, Kind[note]{Name: "note",
		Send: func(_ context.Context, item Item[note]) error {
			sent = append(sent, item)
			return nil
		}})
	pool := foreign(t, at)
	const text = "café, naïve, 日本, 🎟️ and \"quotes\""
	boom := errors.New("boom")
	err = within(t, pool, func(tx *sql.Tx) error {
		created, err := queue.EnqueueTx(t.Context(), tx, "lost", note{text})
		if err != nil || !created {
			t.Fatalf("created = %t, %v", created, err)
		}
		return boom
	})
	if !errors.Is(err, boom) || count(t, database) != 0 {
		t.Fatalf("after a rollback: %v, %d rows", err, count(t, database))
	}
	err = within(t, pool, func(tx *sql.Tx) error {
		for _, want := range []bool{true, false} {
			created, err := queue.EnqueueTx(t.Context(), tx, "clé 🎟️",
				note{text}, Owner("Zoë"))
			if err != nil || created != want {
				t.Errorf("created = %t, %v, want %t", created, err, want)
			}
		}
		// The second changed nothing and the transaction goes on.
		_, err := queue.EnqueueTx(t.Context(), tx, "after", note{"after"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t, box)
	if len(sent) != 2 || sent[0].Payload.Text != text ||
		sent[0].Key != "clé 🎟️" || sent[0].Owner != "Zoë" {
		t.Errorf("sent %+v", sent)
	}
}

// A connection may say its text is in one character set and have the server
// turn it into another, and the driver may send values inside the SQL.
func TestEnqueueTxKeepsTextOnAnyMySQLConnection(t *testing.T) {
	if servertest.Server() != dialect.MySQL {
		t.Skip("another server's driver sends bytes as they are")
	}
	at := address(t)
	database := open(t, at)
	for _, inline := range []string{"false", "true"} {
		box, err := New(database, Config{})
		if err != nil {
			t.Fatal(err)
		}
		var sent []Item[note]
		queue := Register(box, Kind[note]{Name: "note",
			Send: func(_ context.Context, item Item[note]) error {
				sent = append(sent, item)
				return nil
			}})
		pool, err := sql.Open("mysql", at+
			"?character_set_client=latin1&interpolateParams="+inline)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		const text = "café, 日本, 🎟️, \"quotes\" and \\"
		key := "clé 🎟️ " + inline
		for _, want := range []bool{true, false} {
			err = within(t, pool, func(tx *sql.Tx) error {
				created, err := queue.EnqueueTx(t.Context(), tx, key,
					note{text}, Owner("Zoë"))
				if created != want {
					t.Errorf("inline %s: created = %t", inline, created)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		created, err := queue.Enqueue(database.G, key, note{text})
		if err != nil || created {
			t.Errorf("inline %s: the key is there twice: %v", inline, err)
		}
		drain(t, box)
		if len(sent) != 1 || sent[0].Payload.Text != text ||
			sent[0].Key != key || sent[0].Owner != "Zoë" {
			t.Errorf("inline %s: sent %+v", inline, sent)
		}
	}
}

// pgx's simple protocol writes the values into the SQL, for a pooler's sake,
// and only does so if it knows how the server will read them.
func TestEnqueueTxWithPgxsSimpleProtocol(t *testing.T) {
	if servertest.Server() != dialect.Postgres {
		t.Skip("pgx is for Postgres")
	}
	at := address(t)
	database := open(t, at)
	box, err := New(database, Config{})
	if err != nil {
		t.Fatal(err)
	}
	queue := Register(box, Kind[note]{Name: "note", Send: noSend[note]})
	for encoding, want := range map[string]bool{
		"UTF8": true, "LATIN1": false} {
		address, err := url.Parse(at)
		if err != nil {
			t.Fatal(err)
		}
		settings := address.Query()
		settings.Set("client_encoding", encoding)
		settings.Set("default_query_exec_mode", "simple_protocol")
		address.RawQuery = settings.Encode()
		pool, err := sql.Open("pgx", address.String())
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		err = within(t, pool, func(tx *sql.Tx) error {
			_, err := queue.EnqueueTx(t.Context(), tx, "clé", note{"é"})
			return err
		})
		if (err == nil) != want {
			t.Errorf("%s: %v", encoding, err)
		}
	}
	if created, err := queue.Enqueue(database.G, "clé", note{"é"}); created ||
		err != nil {
		t.Errorf("created = %t, %v", created, err)
	}
}

// MySQL's usual comparison takes these for one key, and would drop all but
// the first.
func TestKeysThatLookAlikeAreDifferentItems(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	alike := []string{"o7", "O7", "o7 ", "ö7", strings.Repeat("é", 100)}
	for _, key := range alike {
		created, err := enqueue(t, box, queue, key, order{7})
		if err != nil || !created {
			t.Errorf("%q: created = %t, %v", key, created, err)
		}
	}
	if rows := count(t, database); rows != len(alike) {
		t.Errorf("%d rows, want %d", rows, len(alike))
	}
}

// A repeated key is no error to the caller, whose own changes still count.
func TestARepeatedKeyLeavesTheTransactionUsable(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		for _, key := range []string{"o7", "o7", "o8"} {
			if _, err := queue.Enqueue(tx, key, order{7}); err != nil {
				return err
			}
		}
		return tx.Exec(on("UPDATE rastrillo_outbox SET attempts = 3")).Error
	})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, database, "o8"); row.Attempts != 3 {
		t.Errorf("row = %+v, want the caller's change", row)
	}
}

// The other end writes the error, so it can hold anything. The result must
// be recorded all the same, or a send that failed looks as if it hangs.
func TestAnErrorThatIsNotTextIsRecorded(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt",
		Send: failWith(Permanent(errors.New("no \x00 such \xff box")))})
	add(t, box, queue, "o7", order{7})
	drain(t, box)
	row := rowOf(t, database, "o7")
	if row.State != "failed" || !strings.Contains(row.LastError, "such") {
		t.Errorf("row = %+v, want it failed with the error", row)
	}
}

// Postgres cannot store these, and an error from it would end the caller's
// transaction, so they are refused before.
func TestKeysAndOwnersTheServersCannotStoreAreRefused(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite stores anything")
	}
	box, _, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		for _, bad := range []string{"\x00", "\xff"} {
			if _, err := queue.Enqueue(tx, bad, order{7}); err == nil {
				t.Errorf("took the key %q", bad)
			}
			_, err := queue.Enqueue(tx, "k", order{7}, Owner(bad))
			if err == nil {
				t.Errorf("took the owner %q", bad)
			}
		}
		_, err := queue.Enqueue(tx, "good", order{7})
		return err
	})
	if err != nil {
		t.Errorf("the transaction did not go on: %v", err)
	}
}

// The caller's connection may look for tables somewhere else, where another
// app has an outbox too.
func TestEnqueueTxFindsTheBoxsOwnTable(t *testing.T) {
	onServer(t)
	at := address(t)
	database := open(t, at)
	box, err := New(database, Config{})
	if err != nil {
		t.Fatal(err)
	}
	queue := Register(box, Kind[note]{Name: "note", Send: noSend[note]})
	pool := foreign(t, at)
	var elsewhere string
	err = pool.QueryRow(map[dialect.Dialect]string{
		dialect.MySQL:    `SELECT CONCAT(DATABASE(), '_other')`,
		dialect.Postgres: `SELECT 'other'`,
	}[box.on]).Scan(&elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{`CREATE SCHEMA ` + elsewhere,
		`CREATE TABLE ` + elsewhere + `.rastrillo_outbox
			(LIKE rastrillo_outbox INCLUDING ALL)`}
	use := `SET LOCAL search_path = other`
	if box.on == dialect.MySQL {
		statements[1] = `CREATE TABLE ` + elsewhere +
			`.rastrillo_outbox LIKE rastrillo_outbox`
		use = `USE ` + elsewhere
		defer pool.Exec(`DROP SCHEMA ` + elsewhere)
	}
	for _, statement := range statements {
		if _, err := pool.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	err = within(t, pool, func(tx *sql.Tx) error {
		if _, err := tx.Exec(use); err != nil {
			return err
		}
		for _, want := range []bool{true, false} {
			created, err := queue.EnqueueTx(t.Context(), tx, "a", note{"a"})
			if err != nil || created != want {
				t.Errorf("created = %t, %v, want %t", created, err, want)
			}
		}
		return nil
	})
	if rows := count(t, database); err != nil || rows != 1 {
		t.Errorf("%v, and the app's outbox has %d items, want 1", err, rows)
	}
}

// GORM's dry run shows what would be written, and writes nothing.
func TestADryRunEnqueuesNothing(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind(noSend[order]))
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		created, err := queue.Enqueue(
			tx.Session(&gorm.Session{DryRun: true}), "a", order{1})
		if created {
			t.Error("it says that it made the item")
		}
		return err
	})
	if rows := count(t, database); err != nil || rows != 0 {
		t.Errorf("%v, and there are %d items, want none", err, rows)
	}
}

// The end of the answer that says a key is there may never come, on a pool
// that does not have our settings, and the caller's context still counts.
func TestEnqueueTxEndsWithItsContext(t *testing.T) {
	onServer(t)
	at := address(t)
	database := open(t, at)
	box, err := New(database, Config{})
	if err != nil {
		t.Fatal(err)
	}
	queue := Register(box, receiptKind(noSend[order]))
	add(t, box, queue, "o7", order{7})
	through, wire := servertest.Through(t, at)
	pool := foreign(t, through)
	answer := make(chan struct{})
	defer close(answer)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		tx, err := pool.BeginTx(ctx, nil)
		if err != nil {
			done <- err
			return
		}
		wire.HoldLast(servertest.Executes(), 4, func() { <-answer })
		_, err = queue.EnqueueTx(ctx, tx, "o7", order{7})
		tx.Rollback()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || wire.Held() != 1 {
			t.Errorf("err = %v, and %d answers were held", err, wire.Held())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it is still waiting for the server")
	}
}
