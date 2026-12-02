package outbox

import (
	"context"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/audit"
	"amadan.net/rastrillo/rastrillo/migrate"
)

func TestSchemaPassesAuditCheck(t *testing.T) {
	audit.CheckSchema(t, Schema)
}

func TestSchemaShape(t *testing.T) {
	ctx := context.Background()
	db, err := migrate.Replay(ctx, Schema.All())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	snap, err := migrate.Read(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	var table *migrate.Table
	for at := range snap.Tables {
		if snap.Tables[at].Name == "rastrillo_outbox" {
			table = &snap.Tables[at]
		}
	}
	if table == nil {
		t.Fatalf("no rastrillo_outbox table in %+v", snap.Tables)
	}

	var got []string
	for _, column := range table.Columns {
		got = append(got, column.Name)
	}
	want := []string{"id", "kind", "key", "owner", "payload", "state",
		"attempts", "due_at", "lease_until", "manual", "last_error",
		"created_at", "finished_at"}
	if !slices.Equal(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}

	unique := false
	for _, ix := range table.Indexes {
		if ix.Unique && slices.Equal(ix.Columns, []string{"kind", "key"}) {
			unique = true
		}
	}
	if !unique {
		t.Errorf("no unique index over (kind, key): %+v", table.Indexes)
	}

	var partial string
	err = db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master
		WHERE type = 'index' AND tbl_name = 'rastrillo_outbox'
		AND sql LIKE '%WHERE state = ''queued''%'`).Scan(&partial)
	if err != nil {
		t.Fatalf("no partial index on queued rows: %v", err)
	}
	if !strings.Contains(partial, "(due_at)") {
		t.Errorf("partial index is not over due_at: %s", partial)
	}
}

func TestDeclaration(t *testing.T) {
	decls := Schema.Declarations()
	if len(decls) != 1 {
		t.Fatalf("got %d declarations, want 1", len(decls))
	}
	decl := decls[0]
	if decl.Name != "rastrillo_outbox" {
		t.Errorf("Name = %q", decl.Name)
	}
	if decl.Kind != migrate.Personal {
		t.Errorf("Kind = %v, want Personal", decl.Kind)
	}
	if decl.Owner != migrate.Subject("owner") {
		t.Errorf("Owner = %+v", decl.Owner)
	}
	if decl.Erase != migrate.EraseRow {
		t.Errorf("Erase = %v, want EraseRow", decl.Erase)
	}
	wantFields := []migrate.Field{
		{Name: "payload", Holds: migrate.HoldsFreeText,
			Erase: migrate.EraseRow},
		{Name: "last_error", Holds: migrate.HoldsFreeText,
			Erase: migrate.EraseRow},
	}
	if !slices.Equal(decl.Fields, wantFields) {
		t.Errorf("Fields = %+v, want %+v", decl.Fields, wantFields)
	}
	if decl.Export {
		t.Error("Export = true, want false")
	}
	const reason = "delivery bookkeeping; the change that enqueued it " +
		"is audited"
	if decl.NotAudited != reason {
		t.Errorf("NotAudited = %q", decl.NotAudited)
	}
}

// An id named in a saved outbox.retry or outbox.cancel must never name
// a different delivery once retention deletes the newest row.
func TestDeletedTopIDIsNotReused(t *testing.T) {
	box, database, _ := newBox(t)
	queue := Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	add(t, box, queue, "first", order{1})
	var first int64
	err := database.Reader().QueryRow(
		`SELECT id FROM rastrillo_outbox`).Scan(&first)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Writer().Exec(`DELETE FROM rastrillo_outbox`)
	if err != nil {
		t.Fatal(err)
	}
	add(t, box, queue, "second", order{2})
	var second int64
	err = database.Reader().QueryRow(
		`SELECT id FROM rastrillo_outbox`).Scan(&second)
	if err != nil {
		t.Fatal(err)
	}
	if second <= first {
		t.Fatalf("second id %d reuses or precedes deleted id %d",
			second, first)
	}
}

// Retention and recovery read finished and leased rows on every pass;
// without these indexes both scan the whole retained history.
func TestRetentionAndRecoveryUseIndexes(t *testing.T) {
	ctx := context.Background()
	db, err := migrate.Replay(ctx, Schema.All())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for index, query := range map[string]string{
		"rastrillo_outbox_finished": `SELECT id FROM rastrillo_outbox
			WHERE state IN ('sent', 'cancelled') AND finished_at <= 1
			LIMIT 500`,
		"rastrillo_outbox_lease": `SELECT id, kind, attempts
			FROM rastrillo_outbox
			WHERE state = 'sending' AND lease_until <= 1`,
	} {
		var plan strings.Builder
		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan.WriteString(detail + "\n")
		}
		rows.Close()
		if !strings.Contains(plan.String(), "USING INDEX "+index) {
			t.Errorf("plan does not use %s:\n%s", index, plan.String())
		}
	}
}
