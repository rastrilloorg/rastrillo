package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// A migration that is refused may have failed for a reason of its own, too.
func TestARefusedMigrationSaysWhatElseFailed(t *testing.T) {
	onServers(t, func(t *testing.T, database *sql.DB, on dialect.Dialect) {
		apply(t, database, appFiles("app", people).On(on))
		boom := errors.New("boom")
		for name, each := range map[string]struct {
			fail func(refused, row error) error
			also string
		}{
			"another": {func(_, _ error) error { return boom }, "boom"},
			"joined": {func(refused, _ error) error {
				return errors.Join(refused, boom)
			}, "boom"},
			"in its own": {func(refused, _ error) error {
				return fmt.Errorf("while aging: %w", refused)
			}, "while aging"},
			"none":         {func(_, _ error) error { return nil }, ""},
			"only a row's": {func(_, row error) error { return row }, ""},
		} {
			set := appFiles("app", people)
			set.Add(migrate.Migration{ID: "0002_go", Fn: func(
				ctx context.Context, tx migrate.Tx,
			) error {
				_, err := tx.ExecContext(ctx, `COMMIT`)
				row := tx.QueryRowContext(ctx, `COMMIT`).Scan(new(int))
				return each.fail(err, row)
			}})
			set.On(on)
			_, err := migrate.Apply(context.Background(),
				migrate.Pool(database), set)
			refusal := map[dialect.Dialect]string{
				dialect.MySQL:    "one statement at a time",
				dialect.Postgres: "cannot use COMMIT"}[on]
			if err == nil || !strings.Contains(err.Error(), refusal) ||
				!strings.Contains(err.Error(), each.also) ||
				each.also == "" && errors.Is(err, context.Canceled) ||
				each.also == "boom" && !errors.Is(err, boom) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}
