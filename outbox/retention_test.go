package outbox

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestRetentionDeletesOldFinished(t *testing.T) {
	box, database, clk := newBox(t)
	day := 24 * time.Hour
	finished := func(key, state string, age time.Duration) {
		_, err := database.Writer().Exec(on(`INSERT INTO rastrillo_outbox
			(kind, [key], payload, state, due_at, created_at, finished_at)
			VALUES ('receipt', ?, '{}', ?, 0, 0, ?)`),
			key, state, clk.Now().Add(-age).Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []string{"sent", "cancelled"} {
		finished(state+"-31", state, 31*day)
		finished(state+"-30", state, 30*day)
		finished(state+"-29", state, 29*day)
	}
	finished("failed-400", "failed", 400*day)
	finished("held-400", "held", 400*day)
	for index := range 600 {
		finished(fmt.Sprint("bulk-", index), "sent", 40*day)
	}
	for _, want := range []int64{500, 104, 0} {
		deleted, err := box.deleteFinished(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if deleted != want {
			t.Fatalf("deleted %d, want %d", deleted, want)
		}
	}
	rows, err := database.Reader().Query(on(
		`SELECT [key] FROM rastrillo_outbox ORDER BY [key]`))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var kept []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, key)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := "[cancelled-29 failed-400 held-400 sent-29]"
	if got := fmt.Sprint(kept); got != want {
		t.Fatalf("kept %s, want %s", got, want)
	}
}
