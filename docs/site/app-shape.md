# 🤖 The shape of an app

Before you change a new app, read these files in order.

```text
cmd/<app>/main.go              Resolve, db.Open, New, Serve
internal/<app>/app.go          App, New and Router
internal/<app>/routes.go       Routes: every path the app serves
internal/<app>/handlers.go     the actions
internal/<app>/render.go       the pages, contextFor and ErrorPage
internal/<app>/api.go          the JSON API at /api/v1
internal/<app>/models.go       plain GORM structs
internal/<app>/migrations.go   Schema and BootSchema
```

An `accounts` app (`--scaffold accounts`, the same as `--auth=signin`)
also has `auth.go`, which signs people in by emailed link and holds the
`owned` seam. A `bare` app is smaller: a page and a route on Go's
`http.ServeMux`, with no database.

## main.go

```go
func main() {
	started := time.Now()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	options, err := rastrillo.Resolve(rastrillo.Options{
		DBPath:        "notes.db",
		Logger:        logger,
		Locales:       genlocales.Locales,
		DefaultLocale: genlocales.DefaultLocale,
	})
	exitOnError(logger, "resolve activation", err)
	database, err := db.Open(options.DBPath, logger)
	exitOnError(logger, "open database", err)
	options, err = build(options, database, started, logger)
	if err == nil {
		err = rastrillo.Serve(options)
	}
	// Not deferred: exiting on an error would skip it.
	err = errors.Join(err, database.Close())
	exitOnError(logger, "stopped", err)
}

// build returns its errors, so that main closes the database.
func build(
	options rastrillo.Options, database *db.DB, started time.Time,
	logger *slog.Logger,
) (_ rastrillo.Options, err error) {
	origin := rastrillo.Origin("NOTES_ORIGIN", logger)
	options.BasePath, err = basepath.FromEnv(origin, os.Getenv)
	if err != nil {
		return options, fmt.Errorf("base path: %w", err)
	}
	mux, hub, err := notes.New(
		database, origin, logger)
	if err != nil {
		return options, fmt.Errorf("build app: %w", err)
	}
	notes.Configure(&options, mux, hub, started)
	// The app opened the database itself: Serve must not open another.
	options.DBPath = ""
	return options, nil
}
```

`exitOnError` logs the error and calls `os.Exit`, which skips deferred
calls. So after `db.Open` works, do not exit until the database is
closed. Return errors from `build`, and keep the `Close` line after
`Serve`. Put anything that must run after the database closes after
the `Close` line.

Keep the call to `Serve` in `func main` itself. `rastrillo generate`
looks for it there before it [compiles your
templates](/docs/reference/tmpl#capture).

Keep these two lines: `Configure` sets `options.Mux` to the app, and
`options.Live` to its [live pages](/docs/live) hub, so shutdown ends
the open streams instead of waiting for them.
`options.DBPath = ""` stops `Serve` from opening the database file a
second time.

### Use Resolve and Serve

Use `Resolve` and `Serve` because this app opens its database with
`db.Open`.

`Run` re-parses argv and fills in `Options.DBPath` again, so `Serve`
would open a second connection to the file opened by `db.Open`. Use
`Resolve` to do the activation-argv and `$STATE_DIRECTORY` work without
serving; it returns the resolved options.

### What you get from Resolve and Serve

Use the framework's start-up support for activation argv in both shapes
the platform uses, `LISTEN_FDS` socket activation, `$STATE_DIRECTORY`
resolution for a relative database path, `GET /healthz` and
`GET /api/version`, the SIGTERM drain, and baseline security headers.
Your own `Set` wins.

[Deploying](/docs/deploying) covers what the platform does with all of
that.

## app.go

`App` holds what the actions need. Its fields are unexported.

```go
type App struct {
	database *db.DB
	logger   *slog.Logger
	origin   string
	api      http.Handler
	mcp      http.Handler
}
```

`New` builds the app and returns the `*http.ServeMux` that `Configure`
hands to `Serve`. It calls `Router`, which does the work:

```go
migrated, err := migrate.Apply(context.Background(), database, BootSchema)
// ...
api, mcp, err := newDoors(database, logger)
// ...
app := &App{database: database, logger: logger, origin: origin,
	api: api, mcp: mcp}
router := chi.NewRouter()
Routes(action.NewRoutes(router, app.contextFor), app)
```

`migrate.Apply` runs before anything reads a table.
[Migrations](/docs/migrations) explains `BootSchema`. The perf test
calls `Router` too, so build anything the app needs at boot there.

## routes.go

```go
const homePage action.Path = "/"

func Routes(routes *action.Routes, app *App) {
	routes.Mount("/static", assets.Handler(), "static")
	routes.Mount("/api/v1/mcp", app.mcp, "mcp")
	routes.Mount("/api/v1", app.api, "api")
	routes.Group(func(guarded *action.Routes) {
		guarded.Guard("csrf", csrf.Protect(app.origin))
		guarded.Guard("origin", ui.WithOrigin(app.origin))
		guarded.Guard("pages", pages.Middleware)
		guarded.Get(homePage, app.home)
	})
}
```

`Routes` registers everything the app serves. Put every page and form
in the guarded group: its `csrf` guard refuses a write from another
origin, and its `origin` guard gives each page the address a
[link preview](/docs/templates#icons-and-link-previews) needs. Keep the
static files, API and MCP endpoints outside it. A
bearer token is the only credential the API and MCP accept, so neither
gets a CSRF check.

`Routes` must only register routes. `rastrillo routes` calls it with an
empty `App` to list them, and `make routes` fails for an action that no
route mounts. See [CLI](/docs/cli#rastrillo-routes).

In an `--auth=signin` app, put sign-in in the guarded group and pages
that need a session in their own group. A signed-out visitor who opens
one of those pages is sent to sign in.

```go
guarded.Group(func(owned *action.Routes) {
	owned.Guard("session", app.auth.RequireSession)
	owned.Get(accountPage, app.account)
})
```

## handlers.go

Each page is an action: a method on `App` that takes one
`*action.Visit`.

```go
func (app *App) home(visit *action.Visit) {
	visit.Render("index", http.StatusOK, nil)
}
```

An action reads its input, runs one operation, answers a refusal, and
says what success looks like. [action](/docs/reference/action) shows
an action with a form.

In an `--auth=signin` app, every query on an owned row goes through
`app.owned`, in `auth.go`:

```go
func (app *App) owned(request *http.Request) *gorm.DB {
	return scope.OwnedBy(app.database.G, "owner", ownerOf(request))
}
```

Use this method to scope owned rows. [Scoping](/docs/scoping) explains
what goes wrong without it.

## render.go

`render.go` parses every page once, at boot. Add a new page's name to
the list in `newPages`. `site`, at the top, holds the app's name and
description, which browser tabs and link previews show.

`contextFor` builds each request's `Ctx`. Its `Render` draws through
that request, so `visit.Render` uses the request's language and base
path.

`ErrorPage` draws `templates/errors.html` for a refusal and, through
`Options.ErrorPage`, for a panic. A 500 from an action looks the same
as a 500 from a panic. [Templates](/docs/templates) covers what a page
can use.

## api.go

`newDoors` builds the JSON API at `/api/v1` and MCP at `/api/v1/mcp`
from one config, so both apply the same checks. `authorize` is the one
policy for pages, the API and MCP. The API and MCP endpoints cannot see
page middleware, so add page rules to `authorize` too. [JSON API](/docs/api)
and [MCP](/docs/mcp) cover the rest.

## Before you call it done

1. Every action on an owned model goes through `app.owned`.
2. Every update names its columns in `.Select(...)`.
3. Every page and form is in the guarded group in `Routes`.
4. Signed-in pages are behind the session guard.
5. One `migrate.Apply` runs at boot, and `TestModelsMatchMigrations`
   passes.
6. `options.DBPath` is blanked before `Serve`.
7. Not-found and not-yours both answer 404.
8. `make ci` passes, `make code` and `make routes` included.
