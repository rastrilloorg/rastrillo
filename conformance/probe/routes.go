package main

import (
	"time"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/csrf"
	"amadan.net/rastrillo/rastrillo/ui"
)

const (
	homePage    action.Path = "/"
	signinPage  action.Path = "/signin"
	notesPage   action.Path = "/notes"
	notePage    action.Path = "/notes/{id}"
	deletePath  action.Path = "/notes/{id}/delete"
	accountPage action.Path = "/account"
	hookPath    action.Path = "/hook"
	innerPath   action.Path = "/hook/inner"
)

// recentSignIn is how lately /account wants the person to have proved who
// they are.
const recentSignIn = 15 * time.Minute

// Routes registers everything the app serves, in the shape that
// docs/site/app-shape.md gives. Where that shape breaks a rule,
// conform.toml says so: repairing it here would hide it.
func Routes(routes *action.Routes, app *App) {
	routes.Mount("/static", assets.Handler(), "static")
	routes.Group(func(guarded *action.Routes) {
		guarded.Guard("csrf",
			csrf.Protect(app.origin, csrf.Exempt(string(hookPath))))
		guarded.Guard("origin", ui.WithOrigin(app.origin))
		guarded.Guard("pages", pages.Middleware)
		visitorRoutes(guarded, app)
		guarded.Group(func(owned *action.Routes) {
			owned.Guard("session", app.sessions.Require)
			noteRoutes(owned, app)
		})
		guarded.Group(func(recent *action.Routes) {
			recent.Guard("recent session",
				app.sessions.RequireFresh(recentSignIn))
			recent.Get(accountPage, app.account)
		})
	})
}

func visitorRoutes(routes *action.Routes, app *App) {
	routes.Get(homePage, app.home)
	routes.Get(signinPage, app.signinScreen)
	routes.Post("/probe/sign-in", app.signIn)
	routes.Post("/signout", app.signOut)
	routes.Post(hookPath, app.hook)
	// The guard has to check this one: it exempts whole paths, not
	// everything that begins with one.
	routes.Post(innerPath, app.hook)
	routes.Get("/probe/header", app.ownHeader)
	routes.Get("/probe/slow", app.slow)
	routes.Get("/probe/panic", app.crash)
	routes.Get("/probe/fail", app.fail)
	routes.Post("/probe/orphan", app.orphan)
}

func noteRoutes(routes *action.Routes, app *App) {
	routes.Get(notesPage, app.noteList)
	routes.Post(notesPage, app.noteCreate)
	routes.Get(notePage, app.noteShow)
	routes.Post(notePage, app.noteUpdate)
	routes.Post(deletePath, app.noteDelete)
}
