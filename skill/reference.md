# Reference

The functions an ordinary app calls, and what the framework does by
itself. Tests hold the signatures, statuses, headers, cookie and
template calls to the code, so don't open the source for them. `rastrillo new` writes the wiring; read the
app's own `internal/<app>/*.go` first, then change it into yours. For
anything else: `go doc amadan.net/rastrillo/rastrillo/<package> <Name>`,
or `docs/site/reference/<package>.md` beside this skill.

## Signatures

Each heading is a package or a type; under a type are its methods, and
its fields with no brackets. Import paths are
`amadan.net/rastrillo/rastrillo/<package>`; `rastrillo` is the module.

```text
action.Visit                            // one request; an action is func(visit *action.Visit)
  ReadForm(fields ...form.Field) (*form.Parsed, error)  // 1 MiB, if nothing read it before
  ReadBody() error                      // for a post with no fields
  PathID(name string) (int64, error)    // a bad id is op.NotFound
  PathValue(name string) string
  Refused(err error) bool               // answers err; false for nil
  RefusedShowing(err error, again Form) bool
  Render(page string, status int, data any)  // data: map[string]any
  Flash(message string)                 // before Redirect
  Redirect(path string)                 // 303
  Context() context.Context
  Request() *http.Request
  Response() http.ResponseWriter
  Ctx() *rastrillo.Ctx
action.Form                             // an interface, for RefusedShowing
  ShowAgain(visit *Visit, status int, errors form.Errors)
action.Path                             // const notePage action.Path = "/notes/{id}"
  For(values ...any) string             // notePage.For(id), escaped
action.Routes
  Get(path Path, handler Handler, marks ...route.Mark)   // HEAD too
  Post(path Path, handler Handler, marks ...route.Mark)
  Handle(method string, path Path, handler http.Handler, name string, marks ...route.Mark)
  Mount(prefix Path, handler http.Handler, name string)
  Group(mount func(routes *Routes))
  Route(prefix Path, mount func(routes *Routes))         // paths stay whole
  Guard(name string, middleware func(http.Handler) http.Handler)  // before its routes
  List() []Route

form.Field
  Name string
  Kind Kind                             // Text, Textarea, Money, Number, Date, Time, DateTime, URL
  Required bool
  Location *time.Location               // Date, DateTime; nil is UTC
  Currency string                       // Money; read Minor
  LocaleEcho bool                       // Money, Number: read as the page was drawn
  Negative bool
  Stored *int64                         // Money on an edit form
form.Parsed
  String(name string) string            // Text trimmed, Textarea as typed, URL
  Minor(name string) (minor int64, present bool)
  Number(name string) (value number.Decimal, present bool)
  Date(name string) time.Time
  DateTime(name string) time.Time
  Time(name string) (h, m int, ok bool)
  OK() bool
  Errors() Errors                       // map[string]string by field
  ErrorArgs() map[string]map[string]any
  Echo() map[string]string              // the values to show in the form again
  MoneyInput(name, renderLocale string) (in MoneyInput, reseed bool)
form
  SeedMoney(renderLocale string, minor *int64, code string, strict bool) (MoneyInput, error)
form.MoneyInput                         // field-money's four keys
  Value, Locale, Currency, Seed string

op.Invalid                              // op.Invalid{Fields: map[string]string{"Name": "Enter a name."}}
  Fields map[string]string
op.Conflict
  Message string                        // shown to the person
op.Forbidden
  Reason string                         // logged only
op.NotFound                             // op.NotFound{}: not there, or not theirs

db
  Open(path string, log *slog.Logger, options ...Option) (*DB, error)
db.DB
  G *gorm.DB
  Writer() *sql.DB                      // for packages that take *sql.DB
  Close() error
scope
  Owned(g *gorm.DB, owner int64) *gorm.DB          // WHERE user_id = owner
  OwnedBy(g *gorm.DB, column string, owner any) *gorm.DB

sessions
  New(cfg Config) (*Sessions, error)    // one per app; sessions.Schema in BootSchema
  Current(r *http.Request) (Session, bool)         // behind Middleware or Require
  UserID(r *http.Request) (int64, bool)            // Subject as a number
  WithSession(request *http.Request, session Session) *http.Request  // in a test
sessions.Config
  DB *sql.DB                            // database.Writer()
  Origin string
  TTL time.Duration                     // 30 days
  SigninPath string                     // "/signin"
sessions.Session
  Subject string                        // whose it is
  Method string                         // how they signed in, such as "password"
  AuthTime time.Time
sessions.Sessions
  SignIn(w http.ResponseWriter, r *http.Request, sess Session) error  // ends the old one
  SignOut(response http.ResponseWriter, request *http.Request)
  From(r *http.Request) (Session, bool)            // anywhere, by the cookie
  Middleware(next http.Handler) http.Handler       // lets signed-out people through
  Require(next http.Handler) http.Handler          // 303 to SigninPath, or 403 for a post
  RevokeOthers(r *http.Request, subject string) (int, error)
  Sweep(now time.Time) error
csrf
  Protect(origin string, opts ...Option) func(http.Handler) http.Handler
  Exempt(paths ...string) Option        // exact paths; check a signature there

rastrillo
  Resolve(opts Options) (Options, error)
  Serve(opts Options) error
  Origin(variable string, logger *slog.Logger) string
  NewAssets(fsys fs.FS) *Assets
rastrillo.Assets
  Handler() http.Handler                // Mount("/static", assets.Handler(), "static")
  Path(name string) string              // "static/app.css" to "/static/app.<hash>.css"
rastrillo.Options                       // the rest: go doc ... Options
  DBPath string
  Mux *http.ServeMux
  Wrap func(http.Handler) http.Handler
  Background *background.Group
  CSPAllow map[string][]string          // {"img-src": {"https://img.example.com"}}
  NoSpeculationRules bool
  ErrorPage ErrorPageFunc
background.Group                        // the zero value is ready
  Go(fn func()) bool
  After(d time.Duration, fn func()) *Timer
  Loop(ctx context.Context, every time.Duration, pass func())

migrate.Data                            // one for each table, with Schema.Declare
  Name string
  Key []string                          // []string{"id"}
  Kind Kind                             // migrate.Personal or migrate.Shared
  Owner Owner                           // migrate.UserID("user_id"), .Subject(...), .Address(...)
  Erase Treatment                       // Personal needs one: migrate.EraseRow

dbtest
  FromSet(s *migrate.Set) *Template     // once per package
dbtest.Template
  Path(t testing.TB) string             // a migrated copy for this test
pow.Guard                               // for a public form; skill/forms.md
  Form(now time.Time, scope string) Form
  Admit(r *http.Request, w Want) Admission         // before a transaction opens
  Check(r *http.Request, w Want) Admission         // never inside one: it writes
  Recovery(now time.Time, scope string) Form       // after a refusal
pow.Admission
  OK bool
  Commit(ctx context.Context, ex Execer) error     // Admit's, inside it
pow.Want
  Scope string                          // "myapp/contact", as in Form
pow/powtest
  Fill(t testing.TB, page []byte, form url.Values) url.Values
perf/perftest.ScreenConfig
  Paths map[string]string               // {"/notes/{id}": "/notes/1"}, seeded first
  Expect map[string]int                 // for an answer other than 200
  Signin func(c *http.Client, base string)
harness                                 // in a file with //go:build browser
  New(t *testing.T, build func(origin string) http.Handler, opts ...Option) *Rig
harness.Rig
  Run(steps ...chromedp.Action[chromedp.Void])
  Screen(selector, note string)         // waits, then fails on any page error
  Allow(method, path string, status int)           // an answer you expect to fail
```

## In a template

Each page defines `"content"`. Start it with `{{$L := localizer $}}`,
for the calls below that take `$L`. Its data is the keys you passed to
`Render` and `.L`. Read a flash with `{{opt $ "Notice"}}`.

| Write | For |
|---|---|
| `{{template "field-text" dict "L" $L "Name" "Title" "Label" "Title"}}` | a partial; its keys are in `skill/partials.md` |
| `{{path $ "/notes"}}`, `{{path $ (asset "static/app.js")}}` | this app's own links, form actions and files |
| `{{T $L "key"}}`, `{{Tf $L "key" "name" .Name}}` | a catalog string; a form error that is a `rastrillo.ui.*` key |
| `{{money $L .Amount .Currency}}` | an `int64` in the smallest unit |
| `{{date $L .At "date"}}` | a `time.Time`; the kinds are below |
| `{{number $L .Count}}` | a number |
| `{{icon "plus"}}` | an icon |
| `{{opt $ "Key"}}` | a key that may be missing: nil, not an error |

The kinds of date: `day` Monday, March 9; `dayYear` Monday, March 9,
2026; `short` Mon, Mar 9; `date` March 9; `dateYear` March 9, 2026;
`monthYear` March 2026; `month` March; `year` 2026; `time` 2:05 PM;
`stamp` March 9, 2026 at 2:05 PM.

`static/app.css` and `static/app.js` do not exist until you add them.
Link them just before `{{block "head" .}}` in `layout.html`, and in
`stage.html` if there is one.

## What the framework does by itself

- **Statuses:**

  | Error | `Refused` | `RefusedShowing` |
  |---|---|---|
  | `op.NotFound` | 404 | 404 |
  | `op.Forbidden` | 403 | 403 |
  | `op.Invalid` | 500 | 422, through `ShowAgain` |
  | `op.Conflict` | 500 | 409, through `ShowAgain` |
  | any other | 500 | 500 |

  A 500 is logged; the scaffold's page shows only a reference to it.
  `ReadForm`'s error has its own status, such as 400 for a broken body.
- **Posts from other sites.** `csrf.Protect` lets GET, HEAD and OPTIONS
  through. For the rest it reads the first of these headers that is
  there: `Sec-Fetch-Site` must be `same-origin` or `none`; `Origin` must
  equal the app's origin; `Referer` must be on it. With none of them it
  answers 403, so a script or a test sends `Origin: <the app's origin>`.
- **The session cookie:**
  `rastrillo_session=...; Path=/; Max-Age=2592000; HttpOnly; SameSite=Lax`.
  With an `https` origin its name is `__Host-rastrillo_session` and it
  is `Secure`. The database holds only a hash of it.
- **Caching.** An answer to a request with a session cookie, or one that
  sets a cookie, gets `Cache-Control: no-store` unless you set your own.
  So does every page that `visit.Render` draws in a scaffolded app.
  A file asked for by its current hashed name is kept for a year, any
  other is checked each time.
- **Default headers;** one you set yourself wins:

  ```http
  Content-Security-Policy: default-src 'self'; style-src 'self' 'unsafe-hashes' 'sha256-yJxAE4rjdcckohdlnvecSporPcqS9xOaA4hJxi87LMc=' 'sha256-81gZUb3tp60YCqhJ0dItBPh5hRQiGbfst4gpwCNPTfI='; img-src 'self' data:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'
  X-Content-Type-Options: nosniff
  X-Frame-Options: DENY
  Referrer-Policy: strict-origin-when-cross-origin
  Strict-Transport-Security: max-age=31536000
  Speculation-Rules: "/_speculation-rules"
  ```

- **Default routes:** `/healthz`, `/api/version` (set it with
  `-ldflags "-X amadan.net/rastrillo/rastrillo.BuildVersion=..."`),
  `/_speculation-rules`, and the theme and language switchers' posts,
  `/_theme` and, when `Options.Locales` is set, `/_locale`.
- **Flags:** `[serve] [-addr host:port] [-socket path] [-db path]`, one
  dash or two. Any other is an error, so take your own out of `os.Args`
  before `Resolve`. The default port is `$PORT`, or 8080. A
  relative `-db` goes in `$STATE_DIRECTORY` when that is set.
- **The origin** is the variable you name in `rastrillo.Origin`, else
  the CARLOS host, else `http://localhost:8080`. Set it when you
  run on another port: a post that relies on `Origin` is refused until
  then, and the links in emails are wrong.
- **Languages.** `Serve` refuses to start without its language's pack.
  Keep the scaffold's import of `gen/locales`, or import each pack,
  `_ "amadan.net/rastrillo/rastrillo/locales/en"`, in the package that
  builds the pages. In `main` the tests would miss it.
- **Migrations.** Boot applies them, and refuses one whose SQL changed
  after it ran. So change a model, then run `rastrillo migration
  generate`, which adds the next one. Only in an app that has never been
  run, replace the example instead: delete `migrations/0001_init.sql`
  and generate. Keep `schema.sql`: with no `.sql` file there the app
  does not compile.

## People without an account

For an app with **no sign-in at all**, on its own origin: each visitor
gets a session under a random name, and so rows of their own. Beside
accounts it would let a visitor past `sessions.Require`.

```go
func (app *App) visitor(visit *action.Visit) (string, error) {
	if session, ok := app.sessions.From(visit.Request()); ok {
		return session.Subject, nil
	}
	name := rand.Text()
	return name, app.sessions.SignIn(visit.Response(), visit.Request(),
		sessions.Session{Subject: name, Method: "visitor"})
}
```

- `rand` is `crypto/rand`. The `single` scaffold has no session store:
  put `sessions.Schema` in `BootSchema` and call `sessions.New` in
  `Router`.
- Call it only in a post, after the form is read and valid: a robot or a
  refused post should make no session. A public post that stores a row
  also takes a limit first (`skill/forms.md`).
- Elsewhere use `app.sessions.From`; with no session, show no rows.
- Give the model `Owner string` and set it on every insert: `OwnedBy`
  only filters. Read and change rows through
  `scope.OwnedBy(app.database.G, "owner", name)`. In a transaction, get
  `name` before it opens and use `scope.OwnedBy(tx, "owner", name)`.
- Without the cookie, or past its TTL, their rows are out of reach.
