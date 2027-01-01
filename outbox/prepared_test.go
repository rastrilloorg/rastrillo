package outbox

import (
	"context"
	"strconv"
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// A server has room for so many prepared statements, for all its apps, and
// an app may enqueue many items in one transaction.
func TestPreparedEnqueuesDoNotAddUp(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	if box.on != dialect.MySQL {
		t.Skip("each connection to Postgres has its own")
	}
	queue := Register(box, receiptKind(noSend[order]))
	prepared := func() (count int) {
		var name string
		err := database.Writer().QueryRow(`SHOW GLOBAL STATUS LIKE
			'Prepared_stmt_count'`).Scan(&name, &count)
		if err != nil {
			t.Fatal(err)
		}
		return count
	}
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		tx = tx.Session(&gorm.Session{PrepareStmt: true})
		before := prepared()
		for at := range 200 {
			_, err := queue.Enqueue(tx, strconv.Itoa(at), order{at})
			if err != nil {
				return err
			}
		}
		// Other packages' tests may use the same server.
		if more := prepared() - before; more > 100 {
			t.Errorf("%d more statements are prepared", more)
		}
		return nil
	})
	if items := count(t, database); err != nil || items != 200 {
		t.Errorf("%d items, %v", items, err)
	}
}

// An inner transaction may have less time than the one round it.
func TestAnInnerTransactionIsUndoneWhenItsContextEnds(t *testing.T) {
	onServer(t)
	box, database, _ := newBox(t)
	queue := Register(box, receiptKind(noSend[order]))
	err := box.Transaction(t.Context(), func(tx *gorm.DB) error {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		inner := tx.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			_, err := queue.Enqueue(tx, "inner", order{1})
			if err != nil {
				t.Error(err)
			}
			cancel()
			return ctx.Err()
		})
		if inner == nil {
			t.Error("the inner one did not fail")
		}
		_, err := queue.Enqueue(tx, "outer", order{2})
		return err
	})
	var key string
	read := database.Writer().QueryRow(box.whole(
		`SELECT [key] FROM rastrillo_outbox`)).Scan(&key)
	if items := count(t, database); err != nil || read != nil ||
		items != 1 || key != "outer" {
		t.Errorf("%d items, %v, one is %q, %v", items, err, key, read)
	}
}
