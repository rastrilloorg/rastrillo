# 🤖 The CLI

One binary, fifteen commands. Install it with:

```sh
go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@latest
```

Every command except `session-key` and `brand` takes an optional directory as its last argument and defaults to `.`. `session-key` takes a key id instead, and `brand` takes `--dir`. Flags come before the directory. `rastrillo help`, `-h` and `--help` all print usage.

## rastrillo new

```sh
rastrillo new [--scaffold=<shape>] [--design-system=false] [--icons=<set>]
              [--icon-delivery=<mode>] [--ux=<profile>] [--theme=<name>]
              [--shell=<name>] [--locale=<code>] [--auth=<kind>] <name>
```

Scaffolds a complete app in `./<name>` — one that compiles, passes its
own tests, and serves, before you have written anything. It runs
`generate` once on the way out so `go build` works immediately. Then it
runs `go mod tidy` in the app and compiles its templates, so the app
starts with its `rastrillo_templates_gen.go`. If that cannot run, for
example offline, `new` still succeeds and prints a line telling you to
run `rastrillo generate` after `go mod tidy`.

| Flag | Values | Default |
|---|---|---|
| `--scaffold` | `bare`, `single`, `accounts` | `single` |
| `--design-system` | `true`, `false` | `true` |
| `--icons` | `lucide`, `font-awesome` | `lucide` |
| `--icon-delivery` | `inline`, `cdn`, `js` | `inline` |
| `--ux` | `considered`, `standard` | `considered` |
| `--theme` | `day`, `plain`, `signal` | `day` |
| `--shell` | `column`, `topbar`, `sidebar`, `console`, `stage` | `column` |
| `--auth` | `none`, `signin` | `none`; `accounts` starts with `signin` |
| `--locale` | `en`, `ga`, `zh-Hans`, `es`, `hi`, `pt-PT`, `bn`, `ru`, `ja`, `yue`, `vi`, `ar` | `en` |

`--scaffold` picks what to scaffold. `bare` is a page with no database,
`single` is one app and its SQLite data, and `accounts` is `single` with
sign-in by emailed link: it writes what `single --auth=signin` writes, so
`--auth` means `signin` there and `--auth=none` is refused.
`home` and `hub` are planned and not built yet.
`bare` writes no `manifest/`, `gen/`, `Makefile` or `AGENTS.md` and runs
no `generate`: its gate is `go test ./...`. It refuses `--ux`, which
only chooses what goes in `AGENTS.md`, and `--auth=signin`, whose sign-in
keeps its sessions and links in a database `bare` does not have.

`--design-system=false` leaves out the templates, static files, icons
and `render.go`, for a `bare` app that writes its own HTML or JSON. Its
page is a short HTML string in `app.go`. Only `bare` accepts it, and it
refuses `--icons`, `--icon-delivery`, `--theme` and `--shell`, which
choose files it does not write. `rastrillo doctor` on such an app says
there is nothing to compare and runs its other checks.

All six set × delivery combinations scaffold, compile and pass
`generate --check`. The icon set becomes an ordinary app-owned package
under `internal/<app>/icons`, and `--ux` seeds a UX convention profile
into `AGENTS.md`, which is the source of truth from then on — nothing
re-reads the profile name afterwards. [Icons](/docs/icons) explains what
each delivery mode costs, including the one worth repeating: with `js`,
icons do not render at all without JavaScript.

`--theme` picks the colour, type and shape stylesheet written as
`static/theme.css`, and `--shell` picks the page frame written as
`templates/layout.html`. Both are copied in verbatim and are yours from
that moment — the theme like `core.css`, the layout like every other
template. Every value is checked before a single file is created, so a
typo fails with your working directory still clean.
[Templates](/docs/templates) describes each theme and shell.

The shells with navigation start with two pages, because on a phone
their sections are an index page. `sidebar` and `console` write an
index and an Overview section. `topbar` writes a home page and its Menu
page at `/menu`, with the route and action that serve it.

Every shape starts with its own icon, drawn from the app's name. Apps
with a design system also get a home-screen icon, a link-preview card
and a web manifest in `static/`, and a name and placeholder description
in `render.go`. Replace the pictures with your logo with
[`rastrillo brand`](#rastrillo-brand).

`--icons=font-awesome` also writes the CC BY 4.0 attribution the licence
requires, because that obligation is the app's and has to travel with
the code.

`--scaffold accounts`, which is `single --auth=signin`, starts the app with sign-in by emailed link: the [magic links](/docs/magic-links) plugin with its sign-in screen, the passkey and passphrase people can add after their first link ([the default sign-in](/docs/signin)), a Sign in and Sign out control in the header, and an example page only a signed-in person can open. Rows belong to the signed-in address, read and written through the `owned` seam in `auth.go`. Until you set `<APP>_SMTP_HOST` and `<APP>_SMTP_FROM`, links are written to the log instead of sent, and only under `rastrillo dev`, which listens on loopback. The app's own tests sign in through the emailed link, so `make ci` passes from the first commit.
`--auth=magic` is the old name for `--auth=signin` and still works.

`--locale` picks the one language the app starts with, written to
`manifest/app.toml`. It must be one the framework's own strings ship in,
and `pt` means `pt-PT`. Anything else fails before a file is written:

```text
rastrillo new --locale "fr": the framework's own strings ship in en, ga, zh-Hans, es, hi, pt-PT, bn, ru, ja, yue, vi, ar. Start with one of those, then add your language to manifest/app.toml
```

The app offers that one language, with no `/xx/` prefixes and no
switcher. Add more later; see [Localization](/docs/localization#declaring).

## rastrillo generate

```sh
rastrillo generate [--check] [--accept-breaking] [--templates=false] [dir]
```

Walks `actions/` and `manifest/` and emits `gen/`: the router on a Go
1.22 `http.ServeMux`, every declared resource's store, screens and
locale keys, `gen/boot.go`, and `gen/locales/packs.go`, which links the
formatting packs for the languages in `manifest/app.toml`. Fails loudly
on route collisions.

It removes any file in `gen/` that an earlier run wrote and nothing
writes now, such as the screens of a resource you deleted, and prints a
line for each:
`removed gen/templates/ticket_types/confirm.html: generated by an earlier run, and nothing generates it now`.

`--check` verifies without writing, and is the pre-ship gate. It checks
route collisions, action build tags, icon slugs that nothing answers,
and i18n catalog completeness — and, when the app has a
`cmd/genvectors`, it runs the parity-vectors gate too, so
`vectors --check` never needs a separate CI step. Only `--check` fails on an incomplete
catalog — plain `generate`, and so `dev` and `new`, never does. That
split is deliberate: silent fallback while you iterate, loud failure
before you ship.

`--check` compares every catalog with the one for `default_locale` in
`manifest/app.toml`. The `--default-locale` flag was removed, and
passing it fails with
`--default-locale was removed: the default comes from default_locale in manifest/app.toml`.

`generate` also writes `api/v1.json` at the app root: every route
`/api/v1` serves, with its arguments and result fields. Commit it.
Before writing, `generate` compares the file it would write with the
committed one. A change that only adds (a new route, a new optional
argument, a new result field) is written. A change that breaks a client
(a route or field removed, an argument newly required, a kind changed)
fails, names each break, and leaves the file as it was. To rewrite it
over a break on purpose, run `rastrillo generate --accept-breaking`; the
diff shows the break in review. `--check` fails if the file is missing
or stale, and never writes it.

Last, `generate` compiles your templates to Go, manifests or not. It
starts each program under `cmd/` whose `func main` calls `rastrillo.Run`
or `rastrillo.Serve`, records the template sets it builds, and writes
`rastrillo_templates_gen.go` into each package that builds one. Commit
those files. Anything your program does before that call still runs during `generate`. Nothing after it does: capture mode exits the process after `rastrillo.Serve` writes the capture. `generate` never starts any
other program, so a migration or a mail-out under `cmd/` does not run.
A template it cannot compile, a
program that cannot start this way, and a program it does not start get
one line each, and those templates render through `html/template` as
before. See [tmpl](/docs/reference/tmpl). Pass `--templates=false` to
skip this step.

`--check` fails when a `rastrillo_templates_gen.go` is missing or out of
date with your templates. It also fails when a program cannot start
this way and imports a package with a `rastrillo_templates_gen.go`,
because it cannot check that file. Fix what stops the program, or run
`--check` where it can start.

## rastrillo dev

```sh
rastrillo dev [dir] [-- app args]
```

The watch loop: polls `app/`, `actions/`, `manifest/`, `cmd/`,
`locales/` and `templates/`, and on any change reruns `generate`,
rebuilds `./cmd/<name>` to a temporary binary, and restarts the process
with a graceful SIGTERM. Anything after `--` is passed to your app.
If you do not pass `-addr` or `-socket`, and `$PORT` is unset, the app
serves on `127.0.0.1:8080`, which only this machine can reach. That is
also where an app with no mail relay writes its sign-in links to the
log; pass `-- -addr :8080` to serve your network instead, and the links
are left out. An app with no `manifest/`, `actions/` or `gen/`, such as
a `bare` one, has nothing to generate, so `dev` skips `generate` and
only rebuilds.

`dev` leaves compiled templates out. It runs
`generate --templates=false` and builds with `-tags rastrillo_dev`, so
every page renders through `html/template` from the files on disk, and
a compiled file that no longer fits your code cannot break the build.
Run `rastrillo generate` before you commit: `generate --check` fails
until you do.

A failed generate or rebuild keeps the previous build serving, and a
failed restart keeps the loop watching — either way the next save
retries. It expects the `rastrillo new` layout: exactly one directory
under `cmd/`.

## rastrillo migration

Schema changes. The group is a noun on purpose: this CLI never applies
migrations, because migrations run at boot — a hibernating route has no
operator moment between a new binary landing and the activator exec'ing
it. `baseline` is the one exception, and it is manual by design.

[Migrations](/docs/migrations) is the guide; these are the commands.

Each command works on the package under `internal/` that declares
`Schema`, `BootSchema` and `Models`, which is where `rastrillo new` puts
them. It reads the non-test files selected for each package under the
build settings `go list` reports. Build tags in `GOFLAGS` affect
detection. `_test.go` files are excluded, and errors in them are
ignored. A package with a non-test file that imports `C` is treated as
unreadable, so detection cannot choose the app's package. Use
`-package` to name it instead. Other packages there, such as end-to-end test
packages, don't get in the way. If detection finds more than one
candidate, or cannot read a package's non-test files, the command lists
the candidates or package errors and stops. Use `-package <name>` to choose
the app's package directory under `internal/`:

```sh
rastrillo migration check -package notes
```

Every migration command takes `-package`, and flags can go before or
after `[dir]`.

### migration generate

```sh
rastrillo migration generate [--allow-destructive] [-package <name>] [dir]
```

Diffs your models against your migrations and writes the delta as a new
numbered migration. Prints `nothing to do` when they already agree.

A change that drops data is refused unless you pass
`--allow-destructive`, and the refusal prints the SQL it would have
written so you can see exactly what it thinks is destructive.

Read the generated SQL before committing it. `generate` may emit a full
table rebuild rather than an `ALTER`, and a rename is indistinguishable
from a drop plus an add to any tool — write those by hand with
`migration new`.

### migration check

```sh
rastrillo migration check [-package <name>] [dir]
```

Exits non-zero when models and migrations disagree, listing the SQL
that would close the gap. It replays the migrations into an in-memory
database, never one of yours, so it runs anywhere. A scaffolded app
runs the same check as a test, `TestModelsMatchMigrations`, so
`go test ./...` and `make ci` run it without this command.

### migration new

```sh
rastrillo migration new <name> [-package <name>] [dir]
```

Writes a numbered stub migration for a change you will write by hand —
a rename, a data backfill, anything the differ cannot infer. The name
must be lowercase letters, digits and underscores.

### migration status

```sh
rastrillo migration status --db <path> [-package <name>] [dir]
```

What a real database's ledger has applied, plus any pending drift.
Requires `--db` because it reports on a database rather than on source.
A database that has never booted this version gets a plain "no ledger
yet" line rather than an error.

### migration baseline

```sh
rastrillo migration baseline --db <path> [--through <id>] [-package <name>] [dir]
```

Stamps a ledger by hand, for the case where boot refuses to adopt an
existing database. It runs no DDL — it only records migrations as
applied.

**Order matters, and getting it wrong loses a migration.** Run
`baseline --through <id>` *first*, stamping only up to the migration the
database already matches, and then apply the missing one by hand; the
next boot runs the rest. Bare `baseline`, with no `--through`, stamps
everything: while the ledger is still empty any boot finds a matching
schema and adopts it, recording every later migration as applied without
running it — which silently skips a pending data migration. That is
what it is for, and it is why it is manual.

[Migrations](/docs/migrations#recovering-an-old-database) walks the
whole recovery.

## rastrillo audit

### audit exemptions

```sh
rastrillo audit exemptions [-package <name>] [dir]
```

Prints every table that is not audited or is kept on erasure, one per
line, with the reason it gave: namespace, table, which of the two, then
the reason. Prints `No exemptions declared.` when no table declares
one. That does not mean every table is audited and erased: a shared
table has nothing to erase, and a table with no declaration has no
exemption either. It builds your app to read its boot schema, so the
app must compile.

## rastrillo security

```sh
rastrillo security [--strict] [--init] [dir]
```

Says whether the app is due a security review, from the log in
`.rastrillo/security-reviews.txt`. It prints one line: `none recorded,
due`, or the last full review's date, the Rastrillo version it
reviewed, how many days ago it was and how many findings it left open.
When a review is due, the line ends with the reasons. A review is due if
none is recorded, the last full review was at least 90 days ago, or the
app requires a Rastrillo release with a security advisory the reviewed
version does not cover. A log line it cannot read is printed below the status and
makes a review due. It reads only dates and versions, so a change to
sign-in, tokens or uploads that needs a review is for you to notice.
`skill/security.md`, in the Rastrillo module, says how to run a review
and record it.

`make ci` in a new app runs it, and `rastrillo doctor` ends its report
with the same line.

| Flag | Purpose |
|---|---|
| `--strict` | Exit 1 when a review is due. Without it, the command exits 0 whatever the status |
| `--init` | Write the log, with its comment header and no reviews, for an app made before the command existed. An existing log is left alone |

## rastrillo doctor

```sh
rastrillo doctor [--fix] [--force] [--theme <name>] [--probe] [dir]
```

Compares the files `rastrillo new` copied into the app's `static/`
directory (`core.css`, `extras.css`, `theme.css`, the three
`shell-*.css` files, `data.css`, `rastrillo.js`, `live.js` and the
scripts from Fiesta, such as `fiesta.js`, `select.js`
and `datetime.js`) against the copies this binary carries, and says
which ones differ and how.

It is a convenience and an upgrade tool, not the thing standing between
your app and silent drift. That is the `vendored_test.go` the scaffold
writes, which runs in CI on every commit without anyone remembering to.
What `doctor` adds is re-copying rather than telling you to, working on
an app that never had that test, saying *how* a file differs rather than
that it does, and running from outside the app — which is what asking
"is this one safe to upgrade?" about somebody else's repository needs.

| Flag | Purpose |
|---|---|
| `--fix` | Re-copy each drifted file from this binary's library copy |
| `--force` | With `--fix`: re-copy across a version mismatch, and over files recorded as deliberate edits or removals |
| `--theme` | Which theme `static/theme.css` should be, for an app with no pin to read it from |
| `--probe` | Also build the app and run it to check its language setup. This runs your app's own code |

### The version it compares against

The CLI carries its own compiled-in copy of the library; your app has
its own required version in `go.mod`. These are frequently different,
**and that difference is not drift** — an app deliberately on `v0.19.0`
checked by a `v0.20.0` binary has files that correctly match `v0.19.0`.

So `doctor` reads both, says which one it compared against, and makes a
mismatch the first line of the report rather than a footnote:

```
rastrillo doctor is v0.20.0; this app requires v0.19.0.
Comparing against v0.20.0 — upgrade the module first, or these differences are expected.
```

`--fix` refuses in that state. Copying `v0.20.0` assets into an app that
compiles against `v0.19.0` produces exactly the fault this checks for —
new CSS against old markup — with the difference that `doctor` would
then call it clean. Upgrade the module first, or pass `--force`.

An app with a `replace` directive is not a mismatch: it builds against a
checkout, so there is no second version to disagree with. `doctor` says
which checkout and compares against its own copy, which is right only if
this binary was built from that tree.

### What it will not call drift

A hand-edited theme is a supported thing, not damage. If
`static/theme.css` matches no shipped theme, `doctor` says **custom or
drifted** and compares nothing — it will not pick the closest theme and
report a diff against a guess. Pass `--theme <name>` when you do want it
compared against a shipped one.

A file you edited on purpose is the same: name it in `vendoredIsMine` in
the scaffold's `vendored_test.go` and both that test and `doctor` leave
it alone. Apps scaffolded before that map existed recorded the same
thing by deleting the file's line from the pin, and `doctor` reads that
too — but it reads such a file rather than assuming. The first version
of that pin listed three files, and `theme.css` and `datetime.js` joined
the vendored set afterwards, so a name an old pin never mentions may
simply mean "this app predates it". You delete a pin line to protect an
edit, so the edit is the evidence: a file that is missing is **absent**
and `--fix` delivers it, a file identical to the library is checked
normally, and only a file that is there *and* differs is left alone as
yours. That last rule is also what stops `--fix` from installing a file
and thereby exempting it from every check afterwards.

A file you deleted is the same again. Dropping `select.js` from an app
with no big selects is a supported choice, so an absent file is reported
as **absent**, not as drift, and does not fail the exit code — you get a
line saying what the library ships and how big it is. `--fix` will still
add it, because asking for `--fix` is asking.

### Files that move in pairs

Two pairs of files are refreshed together or not at all: `rastrillo.js`
with `fiesta.js`, and `datetime.js` with `calendar.js`. An older
`rastrillo.js` closes menus itself, and running it beside `fiesta.js`
isn't supported. An older `datetime.js` looks for `rastrilloCalendar`,
which the current `calendar.js` calls `fiestaCalendar`, so either file
alone breaks the date field's calendar. If you own one file of a pair,
`--fix` leaves both and says why. Add the other to `vendoredIsMine`
too, or pass `--force` to refresh both.

### Upgrading to Fiesta 2

From v0.53.0 Rastrillo uses Fiesta 2, which replaces `tokens.css` and
`shell.css`. On an app made before it, `--fix` makes the whole upgrade
as one change:

- It writes `core.css`, `extras.css` and the three shell files, and
  re-copies the other files that differ.
- It removes `static/tokens.css` and `static/shell.css` only if each
  is an unchanged copy written by a Rastrillo release and no template
  links it. It keeps a changed copy, a copy recorded in
  `vendoredIsMine`, or a copy it could not read. It prints a line
  explaining why.
- It updates every app template (`.html`, `.htm`, `.gohtml`, `.tmpl`)
  with the scaffold's `shell.css` link line. It deletes that line and
  the scaffold comment above it, and adds the scaffold's
  `pageComponentStylesheets` line after the theme's link if missing.
- In the scaffold's tests it changes the lines that name `tokens.css`
  to name `core.css`.

It edits a line only when it matches the scaffold's line, allowing for
whitespace. An unrecognised line stays as it is. `doctor` prints the
file, the line and what to change. If any part of the upgrade fails,
`--fix` restores every file. If restoring a file fails or the run is
killed, the original remains beside it in a hidden file such as
`.tokens.css.old-1234`. The next `doctor` lists those files. Check
them, then delete them. An app with compiled templates must run
`rastrillo generate` afterwards. The changelog's v0.53.0 entry lists
the steps in order.

### Icons and link previews

A new app has icons, a description and link-preview tags in every page's
head. An app made by v0.58.0 or earlier has none of them, and `--fix`
adds them. Do it in this order:

1. Upgrade the app to a release that has the `site-head` partial. Any
   release after v0.58.0 has it. Until then, `doctor` prints one line
   saying so and changes nothing in the head. If a `go.work` is active,
   the module it selects is the one that counts.
2. Commit your work, then run `rastrillo doctor --fix`.
3. Read the diff.
4. Run `rastrillo generate`. It compiles the templates again, and
   `generate --check` fails until you do. In a `bare` app, run
   `go mod tidy` after it.

`--fix` makes these changes:

- It calls `site-head` in each `layout.html` and `stage.html` that your
  code passes to `ui.NewPages`, after the viewport tag. A title that
  still defaults to `Hello` becomes the app's name.
- It adds a `ui.Site` with the app's name and a placeholder description
  to `render.go`, and the app's origin to `routes.go` and the page data.
  In a `bare` app the origin goes in `main.go`.
- In an app with sign-in, it gives the sign-in page the same name and
  the app's icon, so a link to a page behind sign-in previews as your
  app.
- It draws any of the seven files that `static/` lacks, in the colours
  of the `theme.css` the app has once `--fix` is done. It never
  replaces one that is there. If you deleted one on purpose, it comes
  back.

It changes a file only where it recognises the code `rastrillo new`
wrote. For anything else, `doctor` prints the file and what to add by
hand.

It never changes these, but tells you about them:

- **A name that is already taken.** If your app has a template called
  `site-head`, `description`, `image`, `image-alt`, `share-title` or
  `share-path`, or a template function called `siteHead`, rename it and
  run `--fix` again.
- **Link-preview tags of your own.** If a layout or a page writes an
  `og:` or `twitter:` tag or a description, `--fix` does not add
  `site-head`, because a chat app would read its tags before yours.
  `doctor` names the block each tag becomes. Move them, then add
  `{{template "site-head" .}}` after the viewport tag yourself.
- **An icon your layout or a page already links.** The page would have
  two.
- **A sign-in page you have changed.** `doctor` names the two blocks that
  make a link to a page behind sign-in preview as your app.
- **A drawn icon.** If the app is for a real organisation or product, ask
  for its logo and run [`rastrillo brand --logo`](#rastrillo-brand).
- **A placeholder description.** Write your own in `Site.Description`.
- **An app made with `--design-system=false`.** Its favicon is in
  `app.go`, for you to change by hand.

This advice never changes the exit code.

### A test session with no sign-in time

A session with no `AuthTime` no longer counts as recently signed in,
so `RequireFresh` refuses it. The `api_test.go` that `rastrillo new`
wrote before this change mints a session without `AuthTime` in
`signedInTokenPage`, and its test fails after the upgrade. `--fix` adds
`AuthTime: time.Now()` to that session and imports `time`. It leaves a
file that already sets `AuthTime` as it is, and edits only the
scaffold's line; for any other session there with no `AuthTime`,
`doctor` prints the line to change.

### Layouts

`doctor` also checks your layouts. A layout that links `rastrillo.js`
by hand and has no `{{range pageScripts}}` gets no `fiesta.js`, so its
menus stop closing on Escape and its switches can't be dragged once
`rastrillo.js` is the current one. `doctor` names each such layout and
the line to add, right after its `rastrillo.js` tag:

```html
<script defer src="{{path $ (asset "static/fiesta.js")}}"></script>
```

### An app on the old module path

Until v0.25.0 rastrillo's module path was
`github.com/carlosframework/rastrillo`. An app that still imports from
there is stuck at v0.23.0. It gets no fix released since, and its own
`vendored_test.go` still passes, because it checks against the same old
module. `go get
github.com/carlosframework/rastrillo/cmd/rastrillo@upgrade` fails with
"module declares its path as: amadan.net/rastrillo/rastrillo".

`doctor` checks for this first. If the app's `go.mod` requires the old
path directly, it compares no files, prints the steps below and exits 5.
`--fix` refuses, even with `--force`.

The app's own CLI is on the old path too, so run a current one:

```sh
go run amadan.net/rastrillo/rastrillo/cmd/rastrillo@latest doctor
```

To move the app, run these from its root on a clean tree:

```sh
git grep -lz github.com/carlosframework/rastrillo -- ':(glob,exclude)**/go.mod' ':(glob,exclude)**/go.sum' |
  xargs -0 perl -pi -e 's#github\.com/carlosframework/rastrillo#amadan.net/rastrillo/rastrillo#g'
go mod edit -droprequire=github.com/carlosframework/rastrillo \
  -droptool=github.com/carlosframework/rastrillo/cmd/rastrillo \
  -tool=amadan.net/rastrillo/rastrillo/cmd/rastrillo
go get amadan.net/rastrillo/rastrillo@latest
go mod tidy
go tool rastrillo doctor --fix
```

The text rewrite leaves `go.mod` alone on purpose. Many apps already
require the new path, and rewriting would add a second requirement on it
at v0.23.0, a version that does not build under the new path. Then read
the changelog for each release since the one you were on: some change
markup your app keeps a copy of.

If other modules sit inside the app, `doctor` names the ones on the old
path. The text rewrite changes their imports too, so run the `go mod`
steps in each of them.

### Templates and locales

After the static files, `doctor` checks every app for two things this
release needs, under the headings `Templates:` and `Locales:`. `--fix`
skips both.

`Templates:` runs `rastrillo migrate-templates` on the app without
writing: every template still in the old syntax, and every Go file that
registers its own `T`. Exit code 6 means there is work left. See
[Upgrading templates](/docs/migrate-templates).

`Locales:` checks that `gen/locales/packs.go` matches
`manifest/app.toml`, and that each language you offer has the catalog
it needs. It does not run your app. Exit code 7 means the app would
refuse to start.

To also check the language setup by running the app, add `--probe`.
`doctor` then builds the app's command, `cmd/<app>`, and runs it with
`RASTRILLO_CHECK_CONFIG=1`. The app checks its language setup, prints
what it found and exits. This runs your app's own code first: anything
its `main` or an `init` function does before it reaches rastrillo still
happens. Use `--probe` where that does no harm, such as a checkout with
no live database. An app on a rastrillo from before the probe is not
run, and `doctor` says so.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Every compared file matches |
| `1` | An error — not an app, unreadable files |
| `2` | Usage |
| `3` | Drift: files differ from the library copy |
| `4` | The app and the CLI are on different rastrillo versions, so the comparison is not authoritative |
| `5` | The app imports rastrillo from its old module path; nothing was compared |
| `6` | templates still use the old syntax: run rastrillo migrate-templates |
| `7` | the app's locale configuration would stop it starting |

Drift and version mismatch are separate codes because they call for
opposite actions: one means "re-copy these", the other means "do not
re-copy anything yet".

When more than one applies, `doctor` exits with the first of 5, 4, 3, 6
and 7. It prints every section either way.

<!-- markup-spelling: old-spelling begin — this section documents the
     migration, so it shows the spelling being migrated away from. -->

## rastrillo markup

```sh
rastrillo markup [--fix] [dir]
```

Rewrites an app's markup from the class spelling of the UI vocabulary to
the attribute spelling: `<div class="rst-box">` becomes `<div rst-box>`,
`class="rst-callout__body"` becomes `rst-callout-body`, `class="rst-btn
rst-btn--primary"` becomes `rst-btn="primary"`, and `data-tone` becomes
`rst-tone`. Seven utility classes stay in `class`, because that is what
`class` is for: `rst-sr-only`, `rst-mono`, `rst-m-hide`, `rst-grow`,
`rst-nm`, `rst-danger` and `rst-cell-mut`.

It reads templates (`.html`, `.htm`, `.gohtml`, `.tmpl`), Go source
(`.go` — markup in a string literal or a doc comment), JavaScript
(`.js`) and CSS (`.css`), and it is the same tool the framework flipped
itself with. It skips `.git`, `node_modules`, `vendor`,
`.design-system` and `.superpowers`.

### It does not read Markdown

`.md` files are not scanned, deliberately. A Markdown file has no
markup to migrate; it has *discussion* of markup — an example in a code
span, a migration table, a sentence naming both spellings so a reader
can tell them apart. Rewriting that destroys it, and the damage does
not look like damage: "`class="rst-box"` and `<div rst-box>` are
identical" becomes a sentence claiming two identical-looking things are
identical, and the diff reads fine.

The costs point one way. An example left in the old spelling is stale,
visible and harmless — you fix it when you next read the page. A
rewritten explanation is gone, and the pages most likely to contain the
string are the ones teaching the difference between the two spellings,
so the tool would erase its own rationale first.

So the documentation is yours to update. Grep for `class="rst-` in your
`.md` files after a migration and decide, page by page, which examples
should now teach the attribute spelling and which are describing the
history on purpose.

**v0.22.0 did scan `.md`, and this is a change from it.** On that
release, `rastrillo markup` over a repository of pure documentation
could report files to rewrite and exit 3 with no template anywhere in
it. The count is a count of files with markup in them again — which is
what makes it the number to size the migration by.

| Flag | Purpose |
|---|---|
| `--fix` | Write the rewrite. Without it, the command reports what would change and writes nothing |

| Exit | Meaning |
|---|---|
| `0` | Nothing to do, or `--fix` finished with nothing left over |
| `2` | Usage |
| `3` | There is work here: a rewrite waiting for `--fix`, or a class attribute only you can take apart |

From v0.53.0 Rastrillo uses Fiesta 2, which styles the attribute
spelling only, so class markup left in your templates renders
unstyled. Rastrillo's partials and layouts already write attributes
only; this is for markup you wrote yourself. Rewrite it in the same
sitting as the upgrade:

```sh
rastrillo markup           # 1. read what would change
rastrillo markup --fix     # 2. write it
rastrillo doctor --fix     # 3. copy Fiesta 2's stylesheets
go test ./...
```

Rewriting is idempotent, so running it twice, or over a tree half of
which is already done, changes nothing the second time.

### One name changed meaning

`rst-form-foot` used to be the sticky save bar you wrote by hand, and
`rst-form__foot` the plain closing row the `form-foot` partial emits.
BEM's `__` flattens to a hyphen, so both wanted the same attribute, and
one attribute cannot carry two rules. The partial's row took the name
the partial is called:

| Was | Is |
|---|---|
| `class="rst-form__foot"` — the partial's closing row | `rst-form-foot` |
| `class="rst-form-foot"` — your sticky save bar | `rst-form-bar` |
| `class="rst-form-foot__note"` | `rst-form-bar-note` |

**This is the breaking change in the release.** If you hand-wrote a save
bar and do not run the codemod, your `class="rst-form-foot"` now means
the plain row: no border, no background, and it no longer sticks.
`rastrillo markup --fix` applies the rename, and prints a reminder on
every run that changes anything.

### The vendored files

It never touches the files `rastrillo new` copied into `static/`, such
as `static/core.css`, `static/theme.css`, `static/rastrillo.js` and
`static/fiesta.js`. Those are copies of the library's, and `doctor`
is what refreshes them; rewriting one here would make your copy differ
from the library's for good.

### The one opt-out

A line carrying `markup-spelling: old-spelling begin` starts a region
the tool will not rewrite; `markup-spelling: old-spelling end` closes
it, and an unclosed one runs to the end of the file. Use it in a file
that *is* scanned but whose subject is the spelling you are migrating
away from: the Go doc comment holding a before/after table, the HTML
page of your own docs that shows both spellings side by side. Markdown
needs no fence, because Markdown is not read at all.

### What it reports instead of guessing

It leaves alone — and prints — any class attribute whose shape it cannot
read: markup built by concatenating string literals, a class list a
template assembles in a way it cannot take apart, or markup written as
escaped text in a page of your own documentation. A wrong guess renders
unstyled and looks like markup somebody wrote on purpose. Those keep the
exit code at 3 until you have dealt with them, so a CI gate cannot mark
a half-migrated app done.

### Your own stylesheet

The report ends with the `.rst-` selectors in CSS you own — every
stylesheet except a byte-identical copy of the library's, and every
`<style>` block in a template. Utility classes are left out; they are
still classes and your rules still match them.

A rule you wrote against `.rst-lrow` stops matching the moment your
markup says `rst-lrow`, and no test in your app will notice. Change them
to attribute selectors — `.rst-lrow` becomes `[rst-lrow]` — which weigh
exactly the same, so nothing in your cascade moves.

<!-- markup-spelling: old-spelling end -->

## rastrillo brand

```sh
rastrillo brand --logo <file> [--dir <app root>]
rastrillo brand --redraw [--dir <app root>]
```

Replaces the favicon, icons, preview card and web manifest in the app's
`static/` directory. `--logo` makes them from your own logo, and
`--redraw` draws them again from the app's name and theme. Give one of
the two. `--dir` is the app's root, `.` by default. See
[brand](/docs/reference/brand).

## rastrillo migrate-templates

```sh
rastrillo migrate-templates [-write] PATH...    move templates to the localizer-first syntax; exits 1 while anything is left to do
```

Adds the page's localizer, `$L`, to every template under the paths you
give it. Without `-write` it changes nothing and reports what it would
do. [Upgrading templates](/docs/migrate-templates) has the whole
procedure.

## rastrillo vectors

Go↔JS parity vectors: the app's `cmd/genvectors` enumerates golden cases
from the Go engine, this verb writes them to `test/vectors.json`, and
the app's JS suite must reproduce every one. The derivation engine an
app runs client-side exists twice by necessity, and two engines drifting
is the E2EE bug class where a wrong answer looks fine.

```sh
rastrillo vectors [--init] [--check] [dir]
```

Plain `vectors` runs the app's own generator and writes its stdout to
`test/vectors.json` — a new root-level directory, chosen because the JS
suite is neither a Go package nor a static asset.

| Flag | Purpose |
|---|---|
| `--init` | Scaffold `cmd/genvectors`, the test/ parity suite, and the go-test belt into an existing app (once) |
| `--check` | Pre-ship gate: regenerate, byte-compare, then run the JS parity suite with `node --test test/parity.test.mjs` |

`generate --check` runs this same gate automatically when
`cmd/genvectors` exists — one gate before ship, not two to remember; CI
that already runs `generate --check` needs no extra step.

## rastrillo budget

```sh
rastrillo budget size [dir]
rastrillo budget code [--init | --lower] [dir]
rastrillo budget test [-no-time] [-require TestA,TestB] [go test arguments]
```

`budget size` counts the lines in each directory of the module at `dir`
(default `.`) and holds them to 5,000 lines of code and 8,000 of tests,
minus the exceptions in `.rastrillo/budgets.txt`. It leaves out generated
files, the ones whose first lines say `// Code generated ... DO NOT EDIT.`.
It stops at a nested module, which has its own budget. It exits 1 when something is over and 2
when `budgets.txt` cannot be read.

`budget code` holds the Go code of the module at `dir` (default `.`) to
four limits. A line is at most 80 columns, counting a tab as up to 4. A
file is at most 400 lines, and a function at most 40, or 15 for an action.
No name is a single letter, except `t`, `b` and `f` with their testing
types, and a one-capital-letter type parameter. Tests are held to the
columns and names limits only. Generated files are skipped, and a file
marked `//rastrillo:data <reason>` above its package clause is a table, so
it is not held to columns or length.
A file marked `//rastrillo:vendored <source>`, a copy of code from
elsewhere, is skipped like a generated one.

`.rastrillo/code.txt` records the offences the code already had. A new
offence fails, and so does a record that is looser than the code: lower
it, or delete it when the offence is gone. `--init` writes the file with a
record for every offence, and refuses if the file exists. `--lower` lowers
and deletes records to match the code, and never adds or raises one. To
add or raise a record by hand, write a reason after its count. The check
compares the file with the copy where your branch left `origin/main`, and
fails a new or higher record with no reason. It exits 1 when something is
over a limit and 2 when `code.txt` cannot be read or `--init` finds one
already there.

`budget test` runs `go test -json` with your arguments (`./...` if you give
none). It holds each package to its
time budget using the line `budget.Main` prints, fails a package that ran
tests without printing it, and ends with a receipt. `-no-time` turns the
time budget off, for the perf lane. `-require` names tests that must pass
in the run, so a lane cannot go green having run nothing. Name a
subtest in full (`TestA/b`). A test that failed or skipped in any of
its runs does not count. A failed Go run fails the command. An unmet
budget or requirement also fails it. Go rewrites subtest names (a
space becomes `_`, and a repeat gets `#01`), so require the name as
`go test -v` prints it; a name with a comma in it can't be required.

The scaffold's `make budget`, `make test` and `make perf` call `budget size`
and `budget test`.
[Testing](/docs/testing) explains the budgets.

## rastrillo routes

```sh
rastrillo routes [--package path] [--check] [dir]
```

Prints the routes of the app at `dir` (default `.`), one a line, in the
order they are registered: the method, the full path, the action and the
guards. The last line is a reminder of what guards do not decide.

```
GET   /           app.(*App).index
GET   /tags       app.(*App).tagList
POST  /tags/{id}  app.(*App).tagRename  signedIn
GET   /admin      app.(*App).adminHome  admin
*     /api/*      api

Guards are page middleware. An operation's Authorize can still refuse a request that passes them.
```

It does not start the app. It calls the app's `Routes` function with an
empty `App` and a table that only records. Write the function in a
package under `internal/`:

```go
func Routes(routes *action.Routes, app *App)
```

`App` can be any exported type in that package, or a pointer to one.
`Routes` must only register routes: no queries, no network calls,
nothing built. See [action](/docs/reference/action#registering-every-route).

To call it, `routes` builds a small program inside your module with the
go command's `-overlay`, and runs it. Nothing is written into the app,
and `go.mod` and `go.sum` stay as they are. What the app prints while it
starts goes to standard error, so the table on standard output stays
clean.

If your module has `vendor/modules.txt`, `routes` builds with your
vendored code, as `go build` does, and needs no network. Otherwise it
uses the module cache and changes neither `go.mod` nor `go.sum`.

| Flag | Purpose |
|---|---|
| `--package` | The import path of the package whose `Routes` to call, when more than one package has one |
| `--check` | Also fail for each action no route mounts and, once the module calls `op.Define`, each route with no mark |

`--check` finds every action in the module: each function or method that
takes one `*action.Visit` and returns nothing. It names each one that no
route mounts. Mount it in `Routes`, or delete it. An action mounted
through an interface value counts as not mounted: mount the method on
its type instead.

If the module calls `op.Define` anywhere, `--check` also needs every
route to say what it is for. Give `Get`, `Post` or `Handle` one mark:
`route.Operation` names the operations the page serves, and
`route.PageOnly` says why an agent has no use for the route, such as a
stylesheet. `--check` names each route with neither, by method and path.
A `Mount` needs no mark. An app that calls `op.Define` nowhere is not
held to this rule.

```go
routes.Post("/notes", app.noteCreate,
	route.Operation(notes.Create.Descriptor))
routes.Get("/style.css", app.stylesheet,
	route.PageOnly("the stylesheet"))
```

`routes` refuses to run, and exits 1, in three cases:

- In a Go workspace, because Go may write `go.work.sum` there. Run it
  with `GOWORK=off`, or outside the workspace.
- On a system other than Linux and macOS, where it cannot promise to
  stop and clean up what it starts.
- When `Routes` is in a package below a second `internal` directory,
  such as `internal/feature/internal/web`. The program it builds cannot
  import that package. Move `Routes` to a package under the top-level
  `internal/`.

Exits 1 when the routes cannot be listed, or when `--check` finds an
action no route mounts or a route with no mark, and 2 when the arguments
are wrong. Ctrl-C stops it and removes what it built.

## rastrillo csp

```sh
rastrillo csp [dir]
```

Finds markup that the default Content-Security-Policy blocks, in the
module at `dir` (default `.`). The browser drops each of these and
throws no error, so the page just looks or behaves wrong:

- a `style` attribute, or `setAttribute("style")` in a script
- a `<style>` block
- an inline `<script>`, one with no `src`
- an `on*` handler attribute, such as `onclick`
- a `javascript:` URL

It reads templates (`.html`, `.htm`, `.gohtml`, `.tmpl`), the string
literals in Go files, and `.js` and `.mjs` files. It skips test files, generated
files, and the copies of the framework's files in `static/`. It also
skips nested modules and directories named `testdata`, `vendor` or
`node_modules`, or starting with `.` or `_`.

Each line names a file and line, what is there, and what to write
instead: a class in your own stylesheet, or a listener added with
`addEventListener` in a script in `static/`. A script can still set
`element.style.setProperty`, which the CSP allows.

A `<script type="importmap">` passes, though the default CSP blocks it
too: an app that needs one adds its hash to `script-src` with
`Options.CSPAllow`, and `csp` cannot see whether yours does. A data block such as
`<script type="application/json">` passes because the browser never
runs it.

It reads source, not rendered pages, so it cannot see markup an
attribute value or a template function builds at run time. The browser
reports blocked markup only in the console and as a
`securitypolicyviolation` event. The scaffold browser test fails on
console errors, on the pages it visits.

The scaffold's `make csp` runs it. Exits 1 when it finds something, and
2 when the arguments are wrong.

## rastrillo session-key

```sh
rastrillo session-key <kid>
```

Makes a new signing key for signed sessions and prints it as two lines:

```
secret <kid>.<private key>
public <kid>.<public key>
```

Store the value after `secret` on the hub, with `carlos secrets set`. The hub signs session cookies with it. Set the value after `public` on every tenant, with `carlos env set`. Tenants check cookies with it.

The `kid` is 1 to 32 characters from `a-z`, `0-9`, `_` and `-`.

To rotate, make a key with a new `kid` and follow [the rotation order](/docs/reference/sessions#rotating-the-signing-key).

Exits 2 when the `kid` is missing or not valid, and prints nothing on standard output.
