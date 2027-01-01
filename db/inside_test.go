package db_test

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
)

// GORM goes back to a savepoint with the context of what failed, which may
// have ended, and does not say if it could not.
func TestASavepointIsGoneBackToWhenTheContextHasEnded(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for name, run := range transactions(t, database) {
			for _, how := range []string{"batches", "inner"} {
				t.Run(name+" "+how, func(t *testing.T) {
					err := run(func(tx *gorm.DB) error {
						ctx, cancel := context.WithCancel(
							tx.Statement.Context)
						defer cancel()
						ended := false
						end := func() {
							ended = true
							var there int64
							err := tx.Model(&noted{}).Count(&there).Error
							want := map[string]int64{"batches": 2,
								"inner": 1}[how]
							if err != nil || there != want {
								t.Errorf("there are %d to undo, %v, want %d",
									there, err, want)
							}
							cancel()
						}
						if endsInside(tx.WithContext(ctx), how,
							end) == nil || !ended {
							t.Errorf("nothing failed; ended: %t", ended)
						}
						return tx.Create(new(noteOf("after"))).Error
					})
					if left := notesIn(t, database); err != nil ||
						left != "after" {
						t.Errorf("there are %q, %v", left, err)
					}
				})
			}
		}
	})
}

// endsInside makes some rows in a savepoint, and cancels its context.
func endsInside(tx *gorm.DB, how string, cancel func()) error {
	if how == "batches" {
		last := noteOf("c")
		last.Note.first = cancel
		return tx.CreateInBatches([]noted{noteOf("a"), noteOf("b"), last},
			2).Error
	}
	return tx.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(new(noteOf("a"))).Error; err != nil {
			return err
		}
		cancel()
		return context.Canceled
	})
}

// If it cannot go back, what was to be undone is not saved.
func TestNothingIsSavedIfASavepointIsNotThere(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for name, run := range transactions(t, database) {
			t.Run(name, func(t *testing.T) {
				err := run(func(tx *gorm.DB) error {
					err := tx.Create(new(noteOf("before"))).Error
					tx.Session(&gorm.Session{NewDB: true}).
						RollbackTo("nowhere")
					return err
				})
				if left := notesIn(t, database); err == nil || left != "" {
					t.Errorf("there are %q, %v", left, err)
				}
			})
		}
	})
}

// GORM tries to begin a transaction inside the one there is, and does not
// take back what it then told the app's result.
func TestAResultHasNoErrorIfThereIsNone(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for name, run := range transactions(t, database) {
			t.Run(name, func(t *testing.T) {
				err := run(func(tx *gorm.DB) error {
					made, changed, gone := gorm.WithResult(),
						gorm.WithResult(), gorm.WithResult()
					one := noteOf("a")
					err := errors.Join(
						tx.Clauses(made).Create(&one).Error,
						tx.Clauses(changed).Model(&one).
							Update("note", "b").Error,
						tx.Clauses(gone).Delete(&one).Error)
					for _, result := range []error{made.Error,
						changed.Error, gone.Error} {
						if result != nil {
							t.Errorf("the result has %v", result)
						}
					}
					return err
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
	})
}

// The transaction is the migration's to end, and one that tries hears so.
func TestAMigrationCannotBeEndedFromInside(t *testing.T) {
	theServer(t, func(t *testing.T, database *db.DB) {
		for _, end := range []func(*gorm.DB) *gorm.DB{(*gorm.DB).Commit,
			(*gorm.DB).Rollback} {
			for _, prepared := range []bool{false, true} {
				tried := false
				recorded, err := fill(database, func(tx *gorm.DB) error {
					defer func() { recover() }()
					ended := end(tx.Session(&gorm.Session{NewDB: true,
						PrepareStmt: prepared}))
					tried = errors.Is(ended.Error,
						gorm.ErrInvalidTransaction)
					return tx.Create(new(noteOf("a"))).Error
				})
				left := notesIn(t, database)
				if !tried || !recorded || err != nil || left != "a" {
					t.Errorf("tried: %t, %t, %v, and there are %q", tried,
						recorded, err, left)
				}
			}
		}
	})
}
