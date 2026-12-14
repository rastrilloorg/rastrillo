# 🤖 perftest

`amadan.net/rastrillo/rastrillo/perf/perftest`

Fails the build when a screen or a cold start is slower than
[`perf`](/docs/reference/perf)'s budgets: 150ms to first byte for a
screen, 500ms for a cold start. `perf` reports these numbers in
production; `perftest` checks them in CI. The scaffold's
`internal/<app>/perf_test.go` calls both functions, and `make perf`
runs it.

## Screens

```go
func Screens(t testing.TB, cfg ScreenConfig)

type ScreenConfig struct {
	Routes   chi.Routes
	Patterns []string
	Handler  http.Handler
	Paths    map[string]string
	Expect   map[string]int
	Signin   func(c *http.Client, base string)
	Opaque   []Opaque
}
```

`Screens` walks `Routes`, your chi router, and requests every GET route
through `Handler`, which should be the handler production serves:
`rastrillo.Handler` over your app's options. Each route gets ten requests.
The first two are discarded, the median of the rest must be within
budget, and no single one may take more than three times the budget.

Time to first byte is measured by the client, so it is what a visitor
waits for. A handler that sends its headers early and then streams is
judged on when it started answering, the way `perf` judges it in
production.

Each route must answer 200, or the status `Expect` gives for its pattern.
A redirect to sign-in or a 404 fails rather than being timed, so set
`Signin` to sign the test's client in, and give each route with a
parameter a real path in `Paths` (`"/notes/{id}": "/notes/1"`), whose row
your test creates first. A route with a parameter and no path fails.

An app on a standard `http.ServeMux` sets `Patterns` instead, because a
mux cannot list its routes. Give it the GET routes without the method:
`[]string{"/{$}", "/notes/{id}"}`. A trailing `{$}` is dropped, so `"/{$}"`
is the screen `GET /` and is requested at `/`. Set `Routes` or
`Patterns`, not both and not neither.

A route given `skip` in `budgets.txt` is not requested. A `perf` record
that names no route fails, since `Screens` sees every route there is. Call
it once per test binary, from a test that is not parallel.

### Handlers the router cannot see into

```go
type Opaque struct {
	Patterns []string
	Screens  []OpaqueScreen
}

type OpaqueScreen struct {
	Key    string
	Path   string
	Expect int
}
```

Under `Routes`, chi cannot list the routes inside a handler that is not
a chi router, such as a generated `http.ServeMux` mounted at
`/bookmarks/*`. Such a mount fails until you either list its screens in
an `Opaque` group, or record `perf GET /bookmarks/* skip` with a reason.
In `Patterns`, subtree patterns fail like mounts: `"/"`, `"/admin/"`,
and patterns ending in a wildcard such as `"/files/{rest...}"`.
`"/{$}"` and `"/admin/{$}"` match single pages:

```go
var cfg = perftest.ScreenConfig{
	Opaque: []perftest.Opaque{{
		Patterns: []string{"/bookmarks", "/bookmarks/*"},
		Screens: []perftest.OpaqueScreen{
			{Key: "GET /bookmarks/{id}", Path: "/bookmarks/1"},
		},
	}},
}
```

`Key` is the screen's name, the one `perf` logs and a `budgets.txt` record
uses.

## FirstLoad

```go
func FirstLoad(t testing.TB, cfg ScreenConfig)
```

`FirstLoad` checks how much framework CSS and JS each page makes a
browser download. It requests the same routes as `Screens`, with the
same `ScreenConfig`. For each page that answers 200 with HTML, it
fetches every framework file the page links (its stylesheet URL,
`theme.css`, `data.css` and the scripts in `static/`) and adds up their
gzipped sizes. The stylesheet URL contains the page's slices of
`core.css`, `extras.css` and its shell file. Your own
stylesheets and scripts are not counted, and neither is the HTML.

A page that links its stylesheet slice may load 16,000 bytes. The
slice contains the page's `core.css`, `extras.css` and shell rules.
Each component script it loads (`copy.js`, `select.js`, `calendar.js`,
`datetime.js`) adds its own size to that. In the topbar, sidebar and
console shells, so does the part of `data.css` that a page with a table
or a chart links. A live or polling page links the slice for every page
and loads every script, so it has its shell's own limit, never under
16,000, with `live.js` and the component scripts on top, and a fixed
2,000 bytes if it links `data.css`, whichever shell it uses. A page that
links the whole set of stylesheets may load 40,000 bytes, and its report
names the two edits that would link its slice instead, or says why the
file can't be sliced.

`Screens` runs the same check after it times the screens, so the
scaffold's perf test already does this, but it only reports a page
over its limit unless `budgets.txt` has a weight record for that page
or a `weight *` record: see below. `FirstLoad` always fails when a
page is over its limit, which is how Rastrillo holds its own shells to
these limits. Call it yourself to check pages outside the
perf test. Unlike `Screens`, it also runs under `-short` and can be
called more than once.

When a page is over, the report names its largest files:

```
GET /orders: 25690 bytes of framework CSS and JS, gzipped, over its 23600-byte budget (16000 bytes for a column page, plus select.js); its largest files are core.css's slice (10840 bytes), select.js (7210 bytes), fiesta.js (1960 bytes)
```

When the page fails, the same line goes on to say what record would let
it through, as `weight GET /orders 28300 <reason>`: its weight plus 10%,
rounded up to the next 100. A page of under 100 bytes or so is given
its weight plus 10%, unrounded.

For a page that links the whole set of stylesheets, it names the files that
grew instead. A file grows when you edit your copy in `static/`. Run
`rastrillo doctor` to see what changed, and `rastrillo doctor --fix` to
put the shipped file back. If no file grew, the failure lists every
framework file the page loads, so you can see which it should not.

When `Screens` reported any page without failing it, it ends with one
line for the whole walk, counting the pages over budget, naming the
heaviest, and saying how many failed, if any did. To make `Screens` fail on weight,
record a limit in `budgets.txt`, in gzipped bytes, with a reason:
`weight *` for every page, or a weight record for one page, which takes
the place of `weight *` for that page:

```
weight *             24000  the design loads light.js on every page
weight GET /reports  28000  draws every chart on one page
```

A `weight *` limit is the same for every page, live or not, with no
allowance added for the scripts or `data.css` it loads.

A page over its record is told to raise it the same way, but no higher
than the limit it would have without one, if it is within that. A page that
gets lighter never fails `Screens`: once it weighs under 60% of its
record, a line starting `advice:` suggests a lower number, or deleting
the record. When there is a `weight *` record, a page record that allows
more is suggested for deletion once the page is back within the
`weight *` limit; one that allows less stays, holding its page to the
tighter limit. `FirstLoad` still fails on a record that should be
lowered or deleted. A record for a page that no longer exists fails
either way.

`FirstLoad` also checks each sliced page's hooks. When the slice lacks
a rule for a hook that the full stylesheets would apply to the page,
the hook can render unstyled. That happens when the hook is in HTML
built in Go or by a script, which the page's templates don't show.
The check reads the classes in an option's `data-rst-class` too, since
`select.js` puts them on the row it draws for that option:

```
GET /orders: shows rst-card, but its slice of core.css lacks a rule for it that the whole file has, so it can render unstyled. A page's slice holds the hooks its templates name, not markup built in Go or by a script: ask for this hook in the page's template with {{needs "rst-card"}}
```

## Boot

```go
func Boot(t *testing.T, cfg BootConfig)

type BootConfig struct {
	Prepare func(t testing.TB) string
	Build   func(dbPath string) (http.Handler, func(), error)
	Path    string
	Expect  int
}

const BootMarker = "rastrillo-budget/v1 boot-first-byte"
```

`Boot` measures a cold start: it starts the test binary again as a new
process, which builds your app with `Build` and requests `Path`, and
times everything from starting the process to the first byte of the
response. It does that three times and holds the median to 500ms, or to
the `boot` record in `budgets.txt`.

`Prepare` returns a migrated database, and runs once, before any process
starts, so the measurement never includes migrating. The scaffold passes
`schema.Path`. Each new process gets its own copy.

The child prints `BootMarker` when the first byte arrives, and the parent
stops its clock when it reads it. A child that has not finished within 10
seconds is stopped, along with anything it started. Call `Boot` from a
top-level test. Redirects are not followed: `Path` must answer `Expect`
(200 by default) itself.

## When it fails

`Screens` and `Boot` fail their timing checks only when `AMADAN_CI` or
`CI` is set. Locally, they print every measurement and pass the timing
checks, because a busy laptop says nothing reliable about speed.
`Screens` also checks first-load weight, which fails on every machine
once `budgets.txt` has a weight record for the page or a `weight *`
record, because a file's size is the same everywhere. Without one, it
reports the page and passes. `make perf` shows each measurement either
way.
