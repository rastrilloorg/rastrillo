package main

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/sessions"
)

var noteFields = []form.Field{
	{Name: "title", Required: true},
	{Name: "body", Kind: form.Textarea},
}

// noteForm is the form that creates or changes a note. It has no address,
// because a browser sends such a form back to the page it is on.
type noteForm struct{ parsed *form.Parsed }

func (again noteForm) ShowAgain(
	visit *action.Visit, status int, errors form.Errors,
) {
	visit.Render("note", status, map[string]any{
		"Title":  again.parsed.String("title"),
		"Body":   again.parsed.String("body"),
		"Errors": errors,
	})
}

func (app *App) noteList(visit *action.Visit) {
	notes, err := listNotes(app.owned(visit.Request()))
	if visit.Refused(err) {
		return
	}
	visit.Render("notes", http.StatusOK, map[string]any{
		"Notes": notes, "Errors": form.Errors{},
	})
}

func (app *App) noteCreate(visit *action.Visit) {
	parsed, err := visit.ReadForm(noteFields...)
	if visit.RefusedShowing(err, noteForm{parsed}) {
		return
	}
	viewer, _ := sessions.Current(visit.Request())
	id, err := app.createNote(visit.Context(), viewer.Subject,
		parsed.String("title"), parsed.String("body"))
	if visit.Refused(err) {
		return
	}
	visit.Flash("Note created.")
	visit.Redirect(notePage.For(id))
}

func (app *App) noteShow(visit *action.Visit) {
	id, err := visit.PathID("id")
	if visit.Refused(err) {
		return
	}
	note, err := findNote(app.owned(visit.Request()), id)
	if visit.Refused(err) {
		return
	}
	visit.Render("note", http.StatusOK, map[string]any{
		"Title": note.Title, "Body": note.Body, "Errors": form.Errors{},
	})
}

func (app *App) noteUpdate(visit *action.Visit) {
	parsed, err := visit.ReadForm(noteFields...)
	if visit.RefusedShowing(err, noteForm{parsed}) {
		return
	}
	id, err := visit.PathID("id")
	if visit.Refused(err) {
		return
	}
	err = updateNote(app.owned(visit.Request()), id,
		parsed.String("title"), parsed.String("body"))
	if visit.Refused(err) {
		return
	}
	visit.Redirect(notePage.For(id))
}

func (app *App) noteDelete(visit *action.Visit) {
	if visit.Refused(visit.ReadBody()) {
		return
	}
	id, err := visit.PathID("id")
	if visit.Refused(err) {
		return
	}
	if visit.Refused(deleteNote(app.owned(visit.Request()), id)) {
		return
	}
	visit.Redirect(string(notesPage))
}
