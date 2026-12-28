---
name: rastrillo
description: "Build a CARLOS app or port one: GORM models or plain SQL, chi routes, sessions, owner-scoped queries."
---

# Rastrillo

CARLOS middle layer, not full-stack: you write GORM models (or plain
SQL), actions on a route table (`action`, over chi) and `html/template`
pages; it supplies the database opener, session store, identity
plugins, CSRF, owner scoping, form helpers. Module `amadan.net/rastrillo/rastrillo`; worked
reference `examples/notes` — in the repository, **not** in the
published module, so read it there, never in your checkout, and only
for what the topics leave out. Rare traps get one sentence plus a page:
`docs/site/<page>.md`, or `curl -s https://rastrillo.org/docs/<page>.md`.

## Load a topic before its work

Every task needs this file. The rest is in `skill/`, beside
this file (`$(go list -m -f '{{.Dir}}' amadan.net/rastrillo/rastrillo)/skill/`).
Read the topic first, not the source:

| Before you... | read |
|---|---|
| write an app's code: signatures, and what the framework does by itself | `skill/reference.md` |
| port an app here, or answer doubts about the move: tenancy, lock-in, rich UI | `skill/port.md` |
| write your own JavaScript: drag and drop, a library, a build step | `skill/scripts.md` |
| write or change any Go code: names, function and file size, comments, an action's shape | `skill/code.md` |
| add password sign-in to an app that has none | `skill/add-signin.md` |
| use the session, magic links, a sign-in screen, 2FA | `skill/signin.md` |
| build a first slice, add a page or route, a flow, a test, or meet a perf/budget failure | `skill/screens.md` |
| call a `ui` partial: its keys, at a glance | `skill/partials.md` |
| start a new app, or give one its look | `skill/look.md` |
| choose a shell, style a page, format numbers or dates, add a locale, a menu, a picture grid | `skill/design.md` |
| handle money, numbers, dates, URLs, uploads and rich text with pictures, protect public forms | `skill/forms.md` |
| choose GORM or SQL, store files, write a migration, add teams or roles, serve a tenant under `/<slug>` | `skill/data.md` |
| background or durable (outbox) work, progress, schedule | `skill/background.md` |
| update parts of a page when data changes: live regions, forms that swap in place | `skill/live.md` |
| use the CLI beyond `new`, manifests, doctor, pins, native or PWA | `skill/tooling.md` |
| serve JSON or MCP, mint tokens, connect an agent with Claude Code, Codex, claude.ai or ChatGPT (OAuth needs sign-in; never put a secret in the URL), write `Authorize`, declare an `op.Define` operation, test parity | `skill/api.md`, `skill/mcp.md`, `skill/operations.md` |
| encrypt or sign, in Go or a browser | `skill/encrypt.md` |
| offer, run or record a security review | `skill/security.md` |

At the start of a session run `make security` (or `rastrillo
security`); if it says a review is due, tell the person and offer one.

## Pick a shape

| `--scaffold` | For |
|---|---|
| `bare` | a page or a dashboard: no data, no sign-in |
| `single` (default) | one instance and its data in SQLite; no sign-in |
| `accounts` | sign-in by emailed link; each person sees only their rows |

`home` and `hub` are not built yet.

```sh
go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@latest
rastrillo new notes && cd notes && go mod tidy && go test ./...
```

`rastrillo new` writes the whole app shape, its gate (`make ci`; in
`bare`, `go test ./...`) and its tests, which sign in for you in
`accounts`; it compiles, passes and serves before you write a line, so
never hand-write them. The scaffolded `AGENTS.md` is the source of
truth for that app's code; this file is the framework's.

For a real organisation, product or event, ask for its logo and a
description before it goes public (`skill/tooling.md`). **Never ship
the default look:** offer the person a short design session before
styling a new app (`skill/look.md`), and brand its sign-in
(`skill/signin.md`).

**Strict CSP:** browsers silently drop `style` attributes,
`<style>` blocks, inline scripts and `on*` handlers; use classes and
files in `static/`.

**Look before you build.** Most of what an app needs ships: a
picture grid (`media-grid`), the API token page (`api-tokens`),
money fields.

## App shape

`main.go`, in order: `rastrillo.Resolve(rastrillo.Options{DBPath:
"notes.db", ...})`; `db.Open(options.DBPath, logger)` (`Close`
after `Serve`); `notes.New(database, origin, logger)`;
`notes.Configure(&options, mux, hub, started)`; `options.DBPath = ""`;
`rastrillo.Serve(options)`. **Use `Resolve` + `Serve`, never `Run`,
when the app opens its own database:** `Run` re-parses argv and
repopulates `Options.DBPath`, so `Serve` opens a second connection to
the file `db.Open` owns. Resolve/Serve supply the platform contract
(activation, /healthz, SIGTERM drain, security headers); never
hand-roll it.

`app.go`'s `New` wraps `Router`, which the perf test walks:
`migrate.Apply(ctx, database, BootSchema)`, then `App`, then
`Routes(action.NewRoutes(router, app.contextFor), app)`. `routes.go`
holds named paths and `func Routes(routes *action.Routes, app *App)`,
which registers everything: `/static`,
`routes.Mount("/api/v1/mcp", app.mcp, "mcp")` and
`routes.Mount("/api/v1", app.api, "api")` outside the page group (both
use a bearer token), then every page in a `routes.Group`
starting `Guard("csrf", csrf.Protect(app.origin))`,
`Guard("origin", ui.WithOrigin(app.origin))` and
`Guard("pages", pages.Middleware)`. Owned pages go in a `Group` within,
behind the session guard (`app.auth.RequireSession` with
`--auth=signin`). An action, `func (app *App) home(visit
*action.Visit)`, answers with `visit.Render("index", http.StatusOK,
data)`; its page also goes in `render.go`'s list.

## Owner scoping

One seam, every read and write (`app.database.G` is a
`*gorm.DB`; in an action, `request` is `visit.Request()`):
`func (app *App) owned(request *http.Request) *gorm.DB { userID, _ :=
sessions.UserID(request); return scope.Owned(app.database.G, userID) }`.
An `accounts` app has it already (`auth.go`), over an `Owner`
address column: create rows with `Owner: ownerOf(request)`.
`scope.Owned(g, owner)` adds `WHERE user_id = ?`; `scope.OwnedBy(g,
column, owner)` takes another owner column, panicking unless plain
`lower_snake` (it is interpolated into SQL). Never
First/Find/Update/Delete an owned model without the filter — in a
transaction too: scope the callback's `tx`, never `app.database.G` (a
statement on it there hangs on the writer connection `tx` holds).

Scope the write, not just the read that loaded the row: after
`app.owned(request).First(&note, id)` (map `gorm.ErrRecordNotFound`
to `op.NotFound{}`), `app.owned(request).Model(&note).Select("Title",
"Body", "UpdatedAt").Updates(...)`. A row that isn't yours doesn't
exist: 404, never 403 — malformed `{id}` too. A join table is scoped
through BOTH sides. Creating takes the owner from the session, never
the form: `Note{UserID: userID, ...}`.

Never bind a request body onto a model: write each permitted field
through `.Select(...)` (`skill/forms.md`).

## Sessions in one paragraph

`sessions` owns signed-in state; an identity plugin verifies a
credential and calls `SignIn`. `csrf.Protect(origin)` refuses
cross-origin writes with no tokens. **Under magic links (`auth`),
never `sessions.UserID`:** the subject is an email, so the seam above
would scope to `user_id = 0`.

## Write code that reads like a sentence

`rastrillo budget code` holds Go to four limits. An app's `make ci`
runs it as `make code`, and `make routes` fails an action no route
mounts:

- lines at most 80 columns, a tab reaching the next stop of 4;
- non-test files at most 400 lines;
- non-test functions at most 40 lines; an action,
  `func(*action.Visit)`, 15;
- no one-letter names but a capital type parameter and the testing
  types' `t`, `b`, `f`.

1. Spell names out, except those, `err` and `ctx`: `request`, not `r`.
2. Name things for what the person is doing (`entries.Publish`), not
   how the code does it (`saveEntry`).
3. One route, one intent: two buttons that mean two things post to two
   routes, never to one handler with an `isNew` switch.
4. An action has four beats: read the input, run one operation, answer
   a refusal, say what success looks like.
5. Operations hold the rules and the database work, return `op`
   refusals and never touch HTTP.
6. A helper answers refusals; success stays written out in the action.
7. Comments say why, in one or two full sentences, never what the code
   does.

The other seven, and what each gate message means: `skill/code.md`.

## Never

- Never import `github.com/glebarez/*` or `gorm.io/driver/sqlite`: the
  binary panics at init or needs cgo.
- Never hand-roll a labelled control (use `field-*` partials
  in `<form rst-form>` closed by `form-foot`), an error page or a
  colour toggle: they ship (`skill/design.md`).
- Never add a `<script>` tag for a framework component (your own are
  welcome: `skill/scripts.md`): the `field-*` partials load their own; markup built in Go asks with
  `{{needs "select.js"}}` for the script, and `{{needs "rst-card"}}` for each hook it writes.
- Never add a Menu button, hamburger or drawer: on a phone the
  sections are an index page.
- Never put a dropdown on its own line or above a page title: it sits in a row beside what it acts on (a page header, section head, bar, toolbar or footer row).
- Never save bytes to disk or a column: the filesystem is ephemeral
  (`skill/data.md`).
- Never `git merge` to main, even locally: every change lands through
  your forge's review flow, on its own branch.

## Checklist before you call an app done

1. Every action on an owned model goes through the `owned` seam.
2. Every update names its columns in `.Select(...)`.
3. Pages and forms only inside `Routes`' `csrf.Protect` group.
4. Signed-in routes, jobs' included, behind the session guard.
5. One `migrate.Apply` at boot; `TestModelsMatchMigrations` passes.
6. `options.DBPath` blanked before `Serve` when the app opened its own handle.
7. Not-found and not-yours both answer 404.
8. No screen carries two ways to start work; each action has its own page.
