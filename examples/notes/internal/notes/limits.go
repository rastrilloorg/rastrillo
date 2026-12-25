package notes

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/op"
	"amadan.net/rastrillo/rastrillo/scope"
)

// Anyone may sign up, so one account must not be able to fill the disk or
// make a list that takes seconds to show.
const (
	maxTitle = 200
	maxBody  = 20_000
	maxNotes = 1_000
	// maxForm holds the longest note once a browser has escaped it. The
	// note handlers read their fields with PostFormValue, which says nothing
	// of a form that broke off, so view.RequireForm goes before them.
	maxForm = 1 << 20
)

// checkNote returns what is wrong with a note's fields, by field.
func checkNote(title, body string) form.Errors {
	errs := form.Errors{}
	if title == "" {
		errs["Title"] = "Title is required"
	} else if utf8.RuneCountInString(title) > maxTitle {
		errs["Title"] = "Use 200 characters or fewer."
	}
	// A browser sends a line break as two characters, and the person
	// typed one.
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if utf8.RuneCountInString(body) > maxBody {
		errs["Body"] = "Use 20,000 characters or fewer."
	}
	return errs
}

// addNote saves a new note, unless its owner has as many as they may. The
// count and the insert share a transaction on the one writer connection,
// so two posts at once cannot both take the last place.
func (app *app) addNote(ctx context.Context, note *Note) error {
	return app.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		err := scope.Owned(tx, note.UserID).Model(&Note{}).
			Count(&count).Error
		if err != nil {
			return fmt.Errorf("count notes: %w", err)
		}
		if count >= maxNotes {
			return op.Invalid{Fields: map[string]string{"Title": "You " +
				"have 1,000 notes. Delete one to add another."}}
		}
		return tx.Create(note).Error
	})
}
