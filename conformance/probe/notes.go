package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/op"
	"amadan.net/rastrillo/rastrillo/scope"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// Note has no pinned column, though release 2 adds one: a release has to
// run against tables that a later one changed.
type Note struct {
	ID        int64
	Owner     string
	Title     string
	Body      string
	CreatedAt time.Time
}

// ProbeChild is a row that belongs to a note.
type ProbeChild struct {
	ID     int64
	NoteID int64
}

// noNote is the ID of no note, because SQLite counts up from 1.
const noNote = -1

// owned scopes every read and write of a note to the viewer.
func (app *App) owned(request *http.Request) *gorm.DB {
	viewer, _ := sessions.Current(request)
	return scope.OwnedBy(app.database.G.WithContext(request.Context()),
		"owner", viewer.Subject)
}

func listNotes(owned *gorm.DB) ([]Note, error) {
	var notes []Note
	err := owned.Order("id").Find(&notes).Error
	return notes, err
}

func findNote(owned *gorm.DB, id int64) (Note, error) {
	var note Note
	err := owned.First(&note, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Note{}, op.NotFound{}
	}
	return note, err
}

func (app *App) createNote(
	ctx context.Context, owner, title, body string,
) (int64, error) {
	note := Note{Owner: owner, Title: title, Body: body}
	err := app.database.G.WithContext(ctx).Create(&note).Error
	return note.ID, err
}

func updateNote(owned *gorm.DB, id int64, title, body string) error {
	return changedOne(owned.Model(&Note{}).Where("id = ?", id).
		Select("Title", "Body").Updates(Note{Title: title, Body: body}))
}

func deleteNote(owned *gorm.DB, id int64) error {
	return changedOne(owned.Where("id = ?", id).Delete(&Note{}))
}

// changedOne turns a write that found no row into op.NotFound, which
// also covers a note deleted since it was read.
func changedOne(result *gorm.DB) error {
	if result.Error == nil && result.RowsAffected == 0 {
		return op.NotFound{}
	}
	return result.Error
}

func (app *App) addOrphan(ctx context.Context) error {
	return app.database.G.WithContext(ctx).
		Create(&ProbeChild{NoteID: noNote}).Error
}
