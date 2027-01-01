package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// MySQL commits at every change to a schema, so a migration that stops
// halfway cannot be undone. It is run one statement at a time instead,
// and goes on where it stopped.
//
// mysqlSteps has a row while a migration is under way. done counts the
// statements that have run, and done_sum is the checksum of their text. A
// statement that changes data commits together with its count. One that
// changes the schema cannot, so before it runs, before_sum records what
// the tables it names look like: after a crash, tables that look the same
// mean it did not run, and tables that do not mean it did. MySQL does
// each such statement whole or not at all. shown_by is what decided how
// they looked, since another version may write the same table differently.
// settings are what the statements that ran went by, and so must the rest.
const mysqlSteps = `CREATE TABLE IF NOT EXISTS rastrillo_migration_steps (
	id VARCHAR(200) PRIMARY KEY,
	done INT NOT NULL,
	done_sum VARCHAR(64) NOT NULL,
	next_sum VARCHAR(64) NOT NULL,
	before_sum VARCHAR(64) NOT NULL,
	shown_by VARCHAR(400) NOT NULL,
	settings VARCHAR(1000) NOT NULL) ENGINE = InnoDB ROW_FORMAT = DYNAMIC
	CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin`

const forget = `DELETE FROM rastrillo_migration_steps WHERE id = ?`

// progress is a row of it. next is the checksum of the schema statement
// being run, or empty between statements.
type progress struct {
	done         int
	sum          string
	next, before string
	shown        string
	settings     string
}

// shownBy is what SHOW CREATE TABLE depends on besides the table and what is
// in settings.
func (run server) shownBy(ctx context.Context) (string, error) {
	return variables(ctx, run.conn, `'version', 'sql_quote_show_create',
		'show_create_table_verbosity',
		'show_create_table_skip_secondary_engine',
		'show_gipk_in_create_table_and_information_schema'`)
}

func (run server) steps(ctx context.Context, migration Migration) error {
	was, err := run.began(ctx, migration.ID)
	if err != nil {
		return err
	}
	list, err := resumable(migration.SQL, run.quotes)
	if err != nil {
		return err
	}
	at, err := run.resume(ctx, migration.ID, was, list)
	if err != nil {
		return err
	}
	// All that is left is looked at before any of it runs, and each
	// statement once more just before it does.
	var check undoable
	for index := at; index < len(list); index++ {
		if err := check.refuse(ctx, run.conn, list[index]); err != nil {
			return fmt.Errorf("statement %d: %w", index+1, err)
		}
	}
	for ; at < len(list); at++ {
		step := run.data
		if list[at].tables != nil {
			step = run.schema
		}
		if err := step(ctx, migration.ID, list, at); err != nil {
			return fmt.Errorf("statement %d: %w", at+1, err)
		}
	}
	return run.finish(ctx, migration)
}

// finish turns the progress into the ledger's row.
func (run server) finish(ctx context.Context, migration Migration) error {
	if err := checkpoint(ctx); err != nil {
		return err
	}
	return run.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, forget, migration.ID)
		if err == nil {
			err = checkpoint(ctx)
		}
		if err == nil {
			err = run.record(ctx, tx, migration)
		}
		if err == nil {
			err = checkpoint(ctx)
		}
		return err
	})
}

// fits refuses a file that has changed what ran, or may have.
func (was progress) fits(list []statement) error {
	if was.done > len(list) || was.sum != sumOf(list[:was.done]) {
		return fmt.Errorf("the first %d statements have already run, "+
			"and MySQL cannot undo them, but the file has changed "+
			"them since; put them back as they were and change only "+
			"what comes after", was.done)
	}
	if was.next != "" && (was.done == len(list) ||
		was.next != sumOf(list[was.done:was.done+1])) {
		return fmt.Errorf("it stopped while statement %d was running, "+
			"and the file has changed that statement since; put it "+
			"back as it was", was.done+1)
	}
	return nil
}

// began is how far a migration got. What it did went by the settings of its
// connection, and under others the rest may be about other rows, or read as
// another file, so those are compared before anything else.
func (run server) began(
	ctx context.Context, id string,
) (was progress, err error) {
	err = run.conn.QueryRowContext(ctx, `SELECT done, done_sum, next_sum,
		before_sum, shown_by, settings FROM rastrillo_migration_steps
		WHERE id = ?`, id).Scan(&was.done, &was.sum, &was.next, &was.before,
		&was.shown, &was.settings)
	if errors.Is(err, sql.ErrNoRows) {
		return progress{sum: sumOf(nil)}, nil
	}
	if err == nil && was.settings != run.settings {
		err = fmt.Errorf("it stopped halfway, and MySQL cannot undo "+
			"what it did; that was with the settings %s, and this "+
			"connection has %s, so the rest might mean something else; "+
			"connect with those it began with until it has finished",
			was.settings, run.settings)
	}
	return was, err
}

// resume is how many of list's statements have run already.
func (run server) resume(
	ctx context.Context, id string, was progress, list []statement,
) (int, error) {
	if err := was.fits(list); err != nil || was.next == "" {
		return was.done, err
	}
	shown, err := run.shownBy(ctx)
	if err != nil {
		return 0, err
	}
	if shown != was.shown {
		return 0, fmt.Errorf("it stopped while statement %d was running, "+
			"on a MySQL with %s, and this one has %s, so nothing shows "+
			"whether the statement ran; finish it where it stopped",
			was.done+1, was.shown, shown)
	}
	now, err := run.look(ctx, list[was.done].tables)
	if err != nil {
		return 0, err
	}
	if now == was.before {
		return was.done, nil
	}
	return was.done + 1, run.save(ctx, run.conn, id,
		progress{done: was.done + 1, sum: sumOf(list[:was.done+1])})
}

func (run server) data(
	ctx context.Context, id string, list []statement, at int,
) error {
	if err := checkpoint(ctx); err != nil {
		return err
	}
	return run.transaction(ctx, func(tx *sql.Tx) error {
		if err := new(undoable).refuse(ctx, tx, list[at]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, list[at].text); err != nil {
			return err
		}
		if err := checkpoint(ctx); err != nil {
			return err
		}
		if err := run.save(ctx, tx, id,
			progress{done: at + 1, sum: sumOf(list[:at+1])}); err != nil {
			return err
		}
		return checkpoint(ctx)
	})
}

func (run server) schema(
	ctx context.Context, id string, list []statement, at int,
) error {
	if err := new(undoable).refuse(ctx, run.conn, list[at]); err != nil {
		return err
	}
	before, err := run.look(ctx, list[at].tables)
	if err != nil {
		return err
	}
	between := progress{done: at, sum: sumOf(list[:at])}
	running := between
	running.next, running.before = sumOf(list[at:at+1]), before
	if running.shown, err = run.shownBy(ctx); err != nil {
		return err
	}
	if err := run.save(ctx, run.conn, id, running); err != nil {
		return err
	}
	if err := checkpoint(ctx); err != nil {
		return err
	}
	if _, err := run.conn.ExecContext(ctx, list[at].text); err != nil {
		return errors.Join(err,
			run.unchanged(ctx, id, between, before, list[at].tables))
	}
	if err := checkpoint(ctx); err != nil {
		return err
	}
	return run.save(ctx, run.conn, id,
		progress{done: at + 1, sum: sumOf(list[:at+1])})
}

// unchanged is after a schema statement that failed. If its tables are as
// they were, the next release may change it, and if nothing ran before it, do
// anything about the migration. If they cannot be read, or
// changed all the same, the row stays and says what was running.
func (run server) unchanged(
	ctx context.Context, id string, between progress, before string,
	tables []string,
) error {
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), wholetx.Patience())
	defer cancel()
	after, err := run.look(ctx, tables)
	switch {
	case err != nil || after != before:
	case between.done == 0:
		_, err = run.conn.ExecContext(ctx, forget, id)
	default:
		err = run.save(ctx, run.conn, id, between)
	}
	if err != nil {
		return fmt.Errorf("and it is not known whether it did anything, so "+
			"start this same file once more before you change it: %w", err)
	}
	return nil
}

func (run server) save(
	ctx context.Context, tx Tx, id string, now progress,
) error {
	_, err := tx.ExecContext(ctx, `REPLACE INTO rastrillo_migration_steps
		(id, done, done_sum, next_sum, before_sum, shown_by, settings)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, now.done, now.sum, now.next,
		now.before, now.shown, run.settings)
	return err
}

// counter is part of SHOW CREATE TABLE, and moves with every insert.
var counter = regexp.MustCompile(` AUTO_INCREMENT=\d+`)

// look is a checksum of how the tables are made, or that they are not.
func (run server) look(
	ctx context.Context, tables []string,
) (string, error) {
	var seen strings.Builder
	for _, table := range tables {
		var name, made string
		err := run.conn.QueryRowContext(ctx, `SHOW CREATE TABLE `+table).
			Scan(&name, &made)
		if err != nil && !noSuchTable(err) {
			return "", err
		}
		fmt.Fprintf(&seen, "%s\n%s\n", table,
			counter.ReplaceAllString(made, ""))
	}
	sum := sha256.Sum256([]byte(seen.String()))
	return hex.EncodeToString(sum[:]), nil
}

// sumOf is a checksum of the statements as they are written. Unlike
// Checksum it takes every space for a change: what has run stays as it
// was, so what follows must not be written for something else.
func sumOf(list []statement) string {
	sum := sha256.New()
	for _, each := range list {
		fmt.Fprintf(sum, "%d %s", len(each.text), each.text)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// halfDoneFirst puts a migration that an earlier release began before the
// rest, which may change the same tables, so that how those look still
// says how far it got. It is an error when this release does not have it.
func (run server) halfDoneFirst(
	ctx context.Context, migrations []Migration,
) ([]Migration, error) {
	rows, err := run.conn.QueryContext(ctx,
		`SELECT id FROM rastrillo_migration_steps ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var begun, rest []Migration
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	for _, each := range migrations {
		if ids[each.ID] && each.Fn == nil {
			begun = append(begun, each)
			delete(ids, each.ID)
		} else {
			rest = append(rest, each)
		}
	}
	for id := range ids {
		return nil, fmt.Errorf("migrate: %s stopped halfway, and MySQL "+
			"cannot undo it; put its SQL file back, under the same name, "+
			"so that it can finish, or if it is another app's in this "+
			"database, start that one first", id)
	}
	return append(begun, rest...), rows.Err()
}

type pauseKey struct{}

// withPause has checkpoint call stop, which is how the tests end a migration
// at each point where a process can die.
func withPause(ctx context.Context, stop func() error) context.Context {
	return context.WithValue(ctx, pauseKey{}, stop)
}

func checkpoint(ctx context.Context) error {
	if stop, ok := ctx.Value(pauseKey{}).(func() error); ok {
		return stop()
	}
	return nil
}
