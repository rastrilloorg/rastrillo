package main

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/flash"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// longestWait is the most that /probe/slow waits, in milliseconds.
const longestWait = 30000

func (app *App) home(visit *action.Visit) {
	// From, not Middleware: no other public page asks who is there.
	viewer, _ := app.sessions.From(visit.Request())
	data := map[string]any{"Viewer": viewer.Subject}
	if shown, ok := flash.Take(visit.Response(), visit.Request()); ok {
		data["Flash"] = shown
	}
	visit.Render("home", http.StatusOK, data)
}

func (app *App) signinScreen(visit *action.Visit) {
	visit.Render("signin", http.StatusOK, nil)
}

// signIn stands in for a sign-in that checks something.
func (app *App) signIn(visit *action.Visit) {
	if visit.Refused(visit.ReadBody()) {
		return
	}
	who, err := whoSignsIn(visit.Request())
	if visit.Refused(err) {
		return
	}
	err = app.sessions.SignIn(visit.Response(), visit.Request(), who)
	if visit.Refused(err) {
		return
	}
	// Not SafeReturn, which would also take a return_to from the query.
	visit.Redirect(sessions.SafeReturnTo(
		visit.Request().PostFormValue("return_to"), string(homePage)))
}

func whoSignsIn(request *http.Request) (sessions.Session, error) {
	proved, err := provedAt(request.PostFormValue("auth_age"))
	// Read as sent, because a trimmed subject could be another person.
	return sessions.Session{Method: "probe", AuthTime: proved,
		Subject: request.PostFormValue("subject")}, err
}

// provedAt is the time that many seconds ago. Below zero is allowed, for
// a check that needs a proof from the future.
func provedAt(age string) (time.Time, error) {
	if age == "" {
		return time.Now(), nil
	}
	seconds, err := strconv.ParseInt(age, 10, 32)
	if err != nil {
		return time.Time{}, action.BadRequest{
			Status:  http.StatusBadRequest,
			Message: "auth_age is a number of seconds.",
		}
	}
	return time.Now().Add(-time.Duration(seconds) * time.Second), nil
}

func (app *App) signOut(visit *action.Visit) {
	if visit.Refused(visit.ReadBody()) {
		return
	}
	app.sessions.SignOut(visit.Response(), visit.Request())
	visit.Redirect(string(homePage))
}

func (app *App) account(visit *action.Visit) {
	visit.Render("plain", http.StatusOK, map[string]any{"Text": "Account"})
}

func (app *App) hook(visit *action.Visit) {
	visit.Response().WriteHeader(http.StatusNoContent)
}

func (app *App) ownHeader(visit *action.Visit) {
	visit.Response().Header().Set("X-Frame-Options", "SAMEORIGIN")
	visit.Render("plain", http.StatusOK,
		map[string]any{"Text": "This page may be framed here"})
}

func (app *App) slow(visit *action.Visit) {
	wait, err := strconv.Atoi(visit.Request().URL.Query().Get("ms"))
	if err != nil || wait < 0 || wait > longestWait {
		visit.Refused(action.BadRequest{Status: http.StatusBadRequest,
			Message: "ms is a number from 0 to 30000."})
		return
	}
	// The kit waits for this text before it stops the probe.
	app.logger.Info("probe-slow-waiting", "ms", wait)
	select {
	case <-time.After(time.Duration(wait) * time.Millisecond):
	case <-visit.Context().Done():
	}
	io.WriteString(visit.Response(), "done")
}

func (app *App) crash(*action.Visit) { panic("probe-secret-panic") }

func (app *App) fail(visit *action.Visit) {
	visit.Refused(errors.New("probe-secret-fail"))
}

func (app *App) orphan(visit *action.Visit) {
	if visit.Refused(visit.ReadBody()) {
		return
	}
	if visit.Refused(app.addOrphan(visit.Context())) {
		return
	}
	visit.Response().WriteHeader(http.StatusNoContent)
}
