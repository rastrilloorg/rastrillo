# 🤖 harness

`amadan.net/rastrillo/rastrillo/harness`

A browser-drive rig: a real app on a real localhost origin, driven by a
real Chromium with a CDP virtual authenticator attached, for the tests
that a Go-only suite cannot reach — a passkey ceremony, a JS-enhanced
form, anything that needs an actual browser to be honest about.

Every file but this package's doc comment is built only under
`-tags browser`, so `chromedp` and its CDP dependencies stay out of the
plain build graph: `go build ./...` and `go test ./...` never pull them
in, and only `go test -tags browser ./...` does.

```
go test -tags browser ./...
```

## The origin chicken-and-egg

A passkey app needs its origin before it can even build its handler —
CSRF and WebAuthn config both read it — but the origin doesn't exist
until a port is bound. `New` resolves the order: bind a localhost
listener first, compute `http://localhost:PORT` from it, hand that
origin to your `build` function, serve on the listener, and only then
launch Chromium.

The origin is always `localhost`, never a bare IP: WebAuthn's relying
party ID has to be a registrable domain, and an IP address is not one.
Navigate `Rig.Origin`, not the listener's address.

```go
type Rig struct {
	Origin string
}

func New(t *testing.T, build func(origin string) http.Handler, opts ...Option) *Rig
```

`New` also attaches a CDP virtual authenticator to the browser before
handing back the rig, so any WebAuthn ceremony the app drives has
somewhere to land — resident keys, user verification and PRF are all
enabled on it. Cleanups are registered browser-after-server, so
`t.Cleanup`'s LIFO order tears the browser down first, before the
server it was talking to.

## Options

```go
type Option func(*config)

func WithoutPRFAtCreation() Option
func WithScrollbars() Option
func WithCoarsePointer() Option
func WithHover() Option
```

`New` takes a variadic list of `Option` values to adjust what it builds.

`WithoutPRFAtCreation` rehearses the browsers that refuse to return PRF
(hmac-secret) output during creation, forcing `webauthn.mjs`'s
two-prompt fallback: `register()` gets an empty extension result from
`create()` and runs an immediate assertion to fetch PRF instead. The
CDP virtual authenticator can't withhold PRF at creation on its own —
`HasPrf` is all-or-nothing — so the rig fakes the condition one level
up: a script registered on new documents, in the main world, before
`New` ever navigates, wraps `navigator.credentials.create` and defines
an *own* property `getClientExtensionResults: () => ({})` on the
credential it returns. `credentials.get` is left untouched, so the
fallback assertion still gets real PRF from the authenticator.

`WithScrollbars` leaves the browser's scrollbars where the platform
draws them. chromedp's headless defaults hide them
(`--hide-scrollbars`, copied from Puppeteer), which is invisible and
harmless right up until a drive's subject *is* the scrollbar: a browser
that draws none takes no width out of the layout, so a drive measuring
whether a scrollbar shifts the page would measure zero either way and
agree with whatever the stylesheet claimed. `ui`'s `scrollbar-gutter`
drive is that drive, and it fails rather than passes if this option
stops working — its control page asks for the shift and requires to see
it.

`WithCoarsePointer` launches Chromium with a touch screen as its main
pointer, so `(pointer: coarse)` matches. CDP's touch emulation does not
do this, and a phone drive that ran on a mouse pointer would pass at
desktop sizes.

`WithHover` launches Chromium with a mouse that can hover, so
`(hover: hover)` matches. Headless Chromium's default is `(hover: none)`
even on a desktop, so a drive that reads a rule inside
`@media (hover: hover)` on the default rig reads the element at rest
and passes for the wrong reason. The hover tints and lifts on buttons,
summaries, menu rows, options, linked rows, tiles and the desktop rail
items sit inside that query, so a drive that hovers one of them takes
this option.

The own-property shape matters. Patching
`PublicKeyCredential.prototype.getClientExtensionResults` would strip
PRF from the fallback's own assertion too, since assertions read the
same prototype method. Wrapping the credential in a `Proxy` trips its
brand-checked `response`/`rawId` getters with "Illegal invocation".

## Finding Chromium

```go
func ChromePath(t *testing.T) string
```

`ChromePath` locates the Chromium a browser-tagged test drives, in
order: the `RASTRILLO_CHROME` environment variable, then `chromium`,
`chromium-browser`, `google-chrome` and `google-chrome-stable` on
`PATH`, then the Playwright cache
(`~/.cache/ms-playwright/chromium-*/chrome-linux64/chrome`).

A skip is not a pass: with no browser found, `ChromePath` fails the
test outright, unless `RASTRILLO_BROWSER_OPTIONAL` is set — which turns
that failure into a deliberate, visible skip instead of a silent gap in
coverage. `New` calls `ChromePath` itself, so a rig-based test gets
this behavior for free.

## Driving the browser

```go
func (r *Rig) Context() context.Context
func (r *Rig) Run(steps ...chromedp.Action[chromedp.Void])
func Read[T any](rig *Rig, action chromedp.Action[T]) T
func Evaluate[T any](rig *Rig, expression string, options ...chromedp.EvaluateOption) T
func Into[T any](out *T, action chromedp.Action[T]) chromedp.Action[chromedp.Void]
```

`Run` executes a script of plain `chromedp` steps against the rig's browser. There is no extra DSL on top of chromedp's own.

`Read` runs one action that returns a value, such as `chromedp.Text` or `chromedp.Title`, and returns it. `Evaluate` runs JavaScript in the page and returns its result as `T`. `Into` keeps a value read in the middle of a `Run` script, for a drive that has to look at the page between its steps:

```go
rig.Run(chromedp.Navigate(rig.Origin + "/"))
title := harness.Read(rig, chromedp.Title())

rowCount := `document.querySelectorAll("tr").length`
var before int
rig.Run(
	harness.Into(&before, chromedp.Evaluate[int](rowCount)),
	chromedp.Click(chromedp.CSS("#more")),
)
after := harness.Evaluate[int](rig, rowCount)
```

`Evaluate` fails when the script returns `null` and `T` is a string, number, boolean or struct. Return a fallback from the script, such as `?? ""`, or ask for a pointer type to get `nil`.

On failure each of them fails the test immediately, and the message includes whatever was on screen at the time. A failing drive reports what a person looking at the browser would have seen, which is usually more useful than the error chromedp returned.

`Context` exposes the rig's underlying `chromedp` context directly, for
the rare drive that needs a tighter deadline than the test binary's
own timeout affords.

```go
func Listen[E any](rig *Rig, ctx context.Context, event cdp.Event[E], handle func(*E)) (stop func())
```

`Listen` calls a function with every event of one kind that the browser sends to a tab, in the order the browser sent them. It handles each event before the reply to the next command comes back, so once a step returns, every event sent before it has been handled, and a drive can check that something did not happen without waiting. The function runs on chromedp's reader, so keep it short and never send a command from it.

## The loud-failure watchers

```go
func (r *Rig) Allow(method, path string, status int)
func (r *Rig) Screen(selector, note string)
```

`New` wires up watchers before it hands back the rig, so a silent
failure is impossible. A console error or assertion, an uncaught
exception, a failed request, and any response with status `>= 400` are
all recorded as problems. A 4xx/5xx response also shows up
a second time as Chromium's own console-error mirror of it — that
mirror arrives over the CDP log domain rather than the console-API
event, and carries only a URL, not a method or status.

`Screen(selector, note)` is the gate a drive passes at every screen
boundary: it waits for `selector` to become visible, then flushes the
accumulated problems, failing the test — naming `note` and whatever
was on screen — if any turned up. `"body"` is the whole-page case for
rastrillo's server-rendered apps, which have no `#app` convention to
hard-fail on.

Some probes are expected. A signed-out boot asking `/api/me` and being
told 401 is how your app finds out to show the sign-in screen.
`Allow(method, path, status)` excuses exactly that response, matched by
path, and its console-error mirror along with it — matched by path
alone, since the mirror carries no method or status. On a page that
links no icon, the browser asks for `/favicon.ico` by itself. `New` calls
`Allow(http.MethodGet, "/favicon.ico", http.StatusNotFound)` so that a
404 there never fails your test, even on a page that links that address.
An icon linked at any other address, such as the hashed ones a new app
links, fails `Screen` when the browser requests it and gets a 404.

## The junk scan

```go
func (r *Rig) AllowText(s string)
```

`Screen` doesn't just wait for its selector and flush the problem
list — between the two it scans the screen for the values that render
perfectly and say nothing: `"undefined"`, `"null"`, `"[object
Object]"` and `"NaN"`, wherever a template silently dropped a field or
mishandled a shape. The scan reads the screen the way a person would
(the root's `textContent`, rooted at `selector`) plus the places a
person cannot see — every `input`/`textarea` value and every
`[aria-label]` a screen reader would announce. Any hit fails the test,
naming the note and quoting the surrounding text so a substring like
`"null"` is legible in context rather than reported bare.

That context matters because `"null"` is also honest English —
"this contract is null and void" — so `AllowText(s)` exempts one exact
string from the scan for the rest of that test. The allowance is the
surrounding text, not the junk value: everything else on the screen,
including other occurrences of `"null"`, is still scanned.
