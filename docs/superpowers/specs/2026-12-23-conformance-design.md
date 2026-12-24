# Rastrillo in any language: the conformance spec, the kit and a Blood port

**Date:** 2026-12-23 · **Status:** approved by Paul, 2026-12-23

## What came of it, 2026-12-24

`core` is built. Its rules, the kit and the probe's contract are in
[rastrillo/spec](https://amadan.net/rastrillo/spec), v0.1.0. On all
three, that repo is right where this document differs: section 8 is the
starting set, and the written rules are 67, some with other numbers and
meanings.

| Implementation | Kit v0.1.0, 159 checks |
|---|---|
| Go | 156 pass, 3 known: FORM-1 (two) and ASSET-4. In CI since 739b04a6 |
| Rust, Ruby, JavaScript, Zig | 159 pass |
| Blood | 151 pass, 8 known, because a crash ends the process |

- The ports are in `rastrillo/rust`, `ruby`, `js`, `zig` and `blood`, on
  branch `core`, and private for now. None has had a security review, so
  none should run an app that matters.
- The coverage list of section 5 lives only in this repo, at
  `conformance/coverage.txt`.
- `core` stays at 0.1. The next step is the design of `ui`.

Facts about the Go code were read at `ecc76c14` (v0.65.0). Facts about
Blood were read from the v0.0.19 toolchain on docs-t1. Items marked
**(my call)** were decided by the author, not by Paul.

## 1. Intent

Paul asked for a version of Rastrillo in Blood (https://blood-lang.org)
and, alongside it, "a meta layer based on spec.carlosframework.com and
all the features Rastrillo already has", so that "folks could maintain
or create Rastrillo in any language".

Today Rastrillo is defined by its Go code. Some data formats have
vector files that already say "fix implementations, not vectors"
(`keyring`, `eventlog`), but pages, forms, sessions, sign-in and live
updates are defined only by Go source and Go tests. Nobody can build a
second implementation and know that it is one.

This design adds:

1. **The spec**: numbered, language-neutral rules, on top of the CARLOS
   app specification.
2. **The kit**: `rastrillo-conform`, a program that runs an
   implementation and reports which rules it meets.
3. **Go as the first implementation**, held to the kit in CI.
4. **Blood as the second**, to prove that the spec is enough to build
   from.

### Goals

- A person or agent who has never read the Go code can build an
  implementation from the spec, the kit and the shared files.
- A port says exactly what it supports, and anyone can check the claim
  with one command.
- Every feature Rastrillo has today is placed: in a profile, or named as
  a Go tool that ports do not need.

### Non-goals

- Moving an app between languages without rewriting it. Each language
  keeps its own natural API. Paul chose "same behaviour" over "same app
  shape" and "one app definition".
- A shared CLI, scaffold, code generator or manifest format.
- Production use of the Blood port. Blood is pre-alpha and its authors
  say not to use its cryptography or TLS in production.
- A certification scheme. The CARLOS spec has none either (its 0.4).

### Anti-goals

This has failed, even if it runs, when:

- the rules describe how Go does something instead of what a client, a
  browser, the platform or the database file can observe;
- a port has to read Go source to pass;
- the kit passes an implementation that is broken;
- Go developers route around the kit because it is slow or flaky.

## 2. Approaches considered

| | Approach | Gains | Costs |
|---|---|---|---|
| **A** | **A kit that tests a running probe app, plus vectors** | Every rule is numbered and tested; ports write no test code; pages and crashes are covered | Most work up front; the probe app needs care |
| B | Written rules plus vector files; each port writes its own runner | Cheapest | Pages, sign-in and live updates go largely unchecked; ports mark their own homework |
| C | Send the same requests to Go and the port, and compare | Quick to start | Go's bugs become the rules; harmless HTML differences fail |

**Paul picked A.** The CARLOS TodoMVC bakeoff already works this way:
one contract and one suite over nine languages.

## 3. The layers

```
CARLOS app specification v0.1     what any CARLOS app must do
        |  cited by number
Rastrillo spec                    what a Rastrillo app does, by profile
        |  checked by
rastrillo-conform                 runs a probe app and its vectors
        |  run against
probe app: Go | Blood | yours     a small app built with each port
```

- Each Rastrillo rule names the CARLOS rules it helps meet, such as
  "CARLOS 8.1". The spec pins the CARLOS version it cites (0.1, dated
  2026-10-26). A new CARLOS version is adopted by a deliberate change.
- Rastrillo never restates a CARLOS rule. Rules that bind an app's owner
  and not its framework (the declaration, licence, security contact)
  stay in CARLOS alone.
- Where Rastrillo departs from a CARLOS SHOULD, the spec says so and
  why. One is known: CARLOS 12.4 says the default listening address
  should be loopback, and Rastrillo listens on every interface by
  default (`listen.go`), because hosts that set `PORT` reach the
  container from outside it. The spec records this. Changing it is a
  separate decision.

## 4. Where it lives **(my call)**

| What | Where |
|---|---|
| Spec, kit, vectors, shared files | a new amadan repo, `rastrillo/spec` |
| Go probe app | `conformance/probe` in `rastrillo/rastrillo`, its own module with a `replace`, like `examples/` |
| Blood port and its probe | a new amadan repo, `rastrillo/blood` |

The spec gets its own repo so that no implementation owns it. Creating
the two repos needs Paul's go-ahead at the start of the plan. Until
then, work can sit on a branch here.

`rastrillo/spec`:

```
README.md            what this is, how to claim conformance
rules/core.md        one file per profile
probe/core.md        the probe app's contract for that profile
vectors/core/*.json
shared/              files every port ships unchanged
coverage.txt         every Go package: its profile, or why it has none
cmd/rastrillo-conform
internal/...
```

The kit is written in Go **(my call)**: it builds to one static binary,
and the browser tooling later profiles need is already used here
(chromedp). It must not import `amadan.net/rastrillo/rastrillo`. A kit
that shares code with one implementation would share its bugs. A test
checks its module graph.

## 5. Profiles

A port claims profiles, not "Rastrillo". `core` comes first and every
other profile requires it.

| Profile | Covers |
|---|---|
| `core` | process, framework endpoints, headers, database, migrations, forms, CSRF, sessions, ownership, flash, static files, errors |
| `sign-in` | emailed links, passwords, passkeys, TOTP, second factors, OpenID, proof of work, rate limits, mail |
| `ui` | partials, layouts, locales, money, numbers and dates on a page, rich text, charts |
| `live` | the live stream, live regions, forms that swap in place |
| `agents` | operations, JSON API, MCP, API tokens, OAuth, parity between them |
| `sealed` | crypto v1 and v2, keyring, vault, sealed objects, event log, assertions |
| `platform` | ticks, one-shot timers, next-due, outbox, jobs, instance keys, base paths, hub and tenant hand-off, roster, grants |

`platform` is new since the conversation **(my call)**: these features
are contracts with the CARLOS platform or a hub, and fit none of the
other six.

**This design fully specifies `core` only.** Each later profile gets its
own short design, in this order: `ui`, `sign-in`, `live`, `agents`,
`platform`, `sealed`. The order can change with demand.

### Coverage

`coverage.txt` places every package at the Go version the spec tracks.
A package that serves one profile gets one line. A package that spans
several, such as the root package and `sessions`, is listed file by file
**(my call)**:

```
sign-in   passkey
core      sessions/sessions.go
platform  sessions/signedmode.go
go-only   perf        measures Go handlers; a port brings its own tools
```

A test in `rastrillo/rastrillo` fails when a package, or a file of a
split package, has no line. `hack/securityreview/areas.txt` works much
the same way. The list covers the root module and `money`, which is a
module of its own; `examples/`, `bench/`, `hack/` and `tour/` are outside
it. A feature added inside an existing file still gets past the test, so
`CONTRIBUTING.md` also asks whether the change needs a rule.

Parts of the root package that are not in `core`: `/_theme`, `/_locale`
and the speculation rules are `ui`; `/api/next-due`, base paths and
`sidecar run` are `platform`. Signed hub sessions are `platform` too.
 The Go
repo keeps its copy at `conformance/coverage.txt`; the spec repo's copy
is taken from it at each spec release.

Known `go-only`: `perf`, `budget`, `harness`, `nodetest`, `dbtest`,
`gormlite`, `cmd/rastrillo` and `internal/generate`. The plan places the
rest.

## 6. Rules

### Form

```
### SESS-7  Signing out ends the session itself

After sign-out the session's row MUST be gone, and a request with the
old cookie MUST be treated as signed out.

Level: MUST
Why: clearing only the cookie leaves a copied one working.
CARLOS: 5
```

- MUST and SHOULD are used as in RFC 2119. There is no MAY level, because
  a rule nobody has to follow cannot be tested.
- `CARLOS:` cites the CARLOS rules this one follows from. It is empty when
  none does.
- A rule states something observable from outside: a response, a file, a
  signal, an exit code, a row.
- Every rule has a "Why". A rule with no reason is a habit of the Go
  code and does not go in.
- An ID is never reused or renumbered. A withdrawn rule keeps its
  heading and says "Withdrawn in 1.3".
- Every MUST has at least one kit test. A SHOULD has a test that warns.
  The kit's own tests fail when a rule has no test or a test names no
  rule.

### Who wins

Once a spec version is released, the rule wins over Go's behaviour. If
Go fails a released rule, either Go is fixed or the rule changes in a
new spec version, with the reason in the changelog. Go never gets a
silent exception.

While drafting, Go's documented behaviour is the starting point. Where
Go's behaviour looks like a mistake, the author asks in a discussion and
does not write the mistake down as a rule.

### Versions

Each profile has its own semantic version **(my call)**, so `core` can
reach 1.0 while `ui` is a draft, and a new `ui` rule never affects a port
that claims only `core`. Adding a MUST to a profile is a major version of
that profile, because a conforming port can stop conforming. Before 1.0,
minors may add MUSTs. The kit has its own version, and its report names
both: `core 0.1, kit 0.3.0`.
`core` becomes 1.0 when both Go and Blood pass it, or when Go passes and
Paul decides that Blood cannot (section 11).

## 7. The probe app

A probe is a small app built with the port's public API, the way that
port's users would build one. It is a notes app with owners. It is test
equipment and is never deployed with real data.

### Starting it

The kit reads `conform.toml` from the port's repo:

```toml
implementation = "rastrillo-blood"
version = "0.1.0"                  # what GET /api/version must answer
profiles = ["core"]
build = ["make", "probe"]          # optional, run once
command = ["./bin/probe"]
vectors = ["./bin/probe", "vectors"]

[[known-failure]]                  # listed in the report; never a pass
rule = "ASSET-5"
reason = "no ETag support yet"
```

The kit adds arguments and environment. Each test gets its own temporary
directory and database unless it is testing a restart.

### Routes for `core`

Pages are plain HTML with data attributes the kit reads. Their look does
not matter; `ui` covers that.

| Request | Behaviour |
|---|---|
| `GET /` | Public. Links `/static/probe.css` by its hashed URL, in `link[data-asset]`. `[data-viewer]` holds the subject, or is empty. Shows and consumes a flash in `[data-flash]`, with its kind in `data-kind` |
| `GET /signin` | Public. A page with `[data-signin]` |
| `POST /probe/sign-in` | Fields `subject`, `auth_age` (seconds, default 0) and `return_to`. Signs in through the port's sessions API with method `probe`, then answers 303 to the checked `return_to`, or `/` |
| `POST /signout` | Signs out, 303 to `/` |
| `GET /notes` | Session required. Each of the viewer's notes is `[data-note="<id>"]` holding `[data-title]` and `[data-body]` |
| `POST /notes` | Creates. `title` is a required text field, `body` is a textarea. Flash `Note created.`, 303 to `/notes/<id>` |
| `GET /notes/{id}` | One note, with an edit form holding `input[name=title]` and `textarea[name=body]` |
| `POST /notes/{id}` | Updates, 303 to the note |
| `POST /notes/{id}/delete` | Deletes, 303 to `/notes` |
| `GET /account` | Needs a session proved in the last 15 minutes |
| `POST /hook` | Exempt from the CSRF check. Answers 204 |
| `GET /probe/panic` | Crashes the way a bug would in that language, with the text `probe-secret-panic` |
| `GET /probe/fail` | Reports a handled error through the port's own failure helper, with the text `probe-secret-fail` |
| `GET /probe/slow?ms=N` | Waits N ms, then answers `done` |
| `POST /probe/orphan` | Inserts a `probe_children` row whose `note_id` names no note |
| `GET /probe/header` | Sets its own `X-Frame-Options: SAMEORIGIN` |
| `GET /static/...` | The kit's fixture files, from `shared/fixtures/static` |

A refused form is shown again with status 422, each message in
`[data-error="<field>"]`, and the typed values in the inputs. The error
page shows its reference in `[data-ref]`. Logs go to stderr.

The app's tables, the same in every port:

```sql
CREATE TABLE notes (
  id         INTEGER PRIMARY KEY,
  owner      TEXT NOT NULL,
  title      TEXT NOT NULL,
  body       TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL
);
CREATE TABLE probe_children (
  id      INTEGER PRIMARY KEY,
  note_id INTEGER NOT NULL REFERENCES notes(id)
);
```

`owner` is the session's subject, which is text.

### Environment

| Variable | Meaning |
|---|---|
| `PROBE_ORIGIN` | The app's external origin |
| `PROBE_RELEASE` | Which release to act as: `1` (default), `2`, `2-edited`, `2-broken`, `2-slow` |

`PROBE_RELEASE` drives the migration tests. Release 1 has the notes
table. Release 2 adds a `pinned` column in a new migration. `2-edited`
is release 2 with release 1's SQL changed. `2-broken` adds a migration
whose second statement fails. `2-slow` adds one that writes 500,000
rows, for the kill test only. All the SQL ships in `shared/migrations`, so every port runs the
same statements.

### Vectors

`<command> vectors` reads one JSON object per line and answers one per
line, in order:

```
{"id":"return-to/3","kind":"return-to","in":{"to":"//evil.example","fallback":"/"}}
{"id":"return-to/3","out":"/"}
```

A refused input answers `{"id":"...","refused":true}`. A kind the port
does not support answers `{"id":"...","unsupported":true}`, which is a
failure in a claimed profile. Bytes travel as lower-case hex.

Kinds for `core`: `return-to`, `token-hash`, `flash-encode`,
`flash-decode`, `migration-checksum`, `asset-hash`, `asset-path`,
`form-text`, `form-textarea`.

## 8. The `core` rules

This is the starting set. The plan writes each in full in
`rules/core.md`, adds edge cases found in the Go tests, and may split
one rule into several. The Go source is named for the author, not for
ports.

### RUN: the process (`run.go`, `listen.go`, `serve_stop.go`)

| ID | Rule |
|---|---|
| RUN-1 | Accepts an optional leading `serve`, then `-socket`, `-addr` and `-db`, each with one or two dashes and as `-db path` or `-db=path` |
| RUN-2 | An unknown flag or extra argument stops the start with a non-zero exit and a message naming it |
| RUN-3 | Listens on the first that applies: file descriptor 3 when `LISTEN_FDS` is at least 1 and `LISTEN_PID` is empty or its own; `-socket`; `-addr`; `PORT`; 8080 |
| RUN-4 | When `PORT` is the one that applies, a value that is not 1 to 65535 stops the start, and the message shows it. Otherwise `PORT` is ignored |
| RUN-5 | Replaces a stale socket file at the `-socket` path |
| RUN-6 | A relative database path resolves inside `STATE_DIRECTORY` when that is set |
| RUN-7 | The database file exists before the first request is answered |
| RUN-8 | On SIGTERM or SIGINT, stops accepting, lets open requests finish for up to 10 seconds, closes the database and exits |
| RUN-9 | A client that never finishes its headers is cut off; the default is 20 seconds |
| RUN-10 | Has no default time limit on a whole request or response |

### HTTP: endpoints and headers (`serve.go`, `securityheaders.go`)

| ID | Rule |
|---|---|
| HTTP-1 | `GET /healthz` answers 200 `ok` with no session, before any app code |
| HTTP-2 | `GET /api/version` answers 200 with the build version, stamped at build time, as the whole body |
| HTTP-3 | Every response to a request the server could read, error pages included, carries the baseline headers: the default CSP, `nosniff`, `X-Frame-Options: DENY`, the referrer policy, one-year HSTS |
| HTTP-4 | A header the app sets replaces the baseline one |
| HTTP-5 | The default CSP allows no inline script, and no inline style except the hashes the spec lists |

### DATA: the database file (`db`)

| ID | Rule |
|---|---|
| DATA-1 | The file is a SQLite 3 database in WAL mode that stock SQLite opens and finds intact |
| DATA-2 | A write that was answered survives SIGKILL |
| DATA-3 | Another process can read the file while the app writes |
| DATA-4 | A lock held by another process for under 5 seconds delays a write and does not fail it |
| DATA-5 | Foreign keys are enforced on the app's connections |
| DATA-6 | Times are stored as UTC text in the layouts below, which SQLite's own date functions can read |
| DATA-7 | Opens a database written by any other conforming port: notes, sessions and ledger all work |

Go uses three layouts today, and the spec keeps them, because existing
databases hold them:

| Where | Layout |
|---|---|
| App columns | `2006-01-02 15:04:05.999999999+00:00` |
| `sessions` | RFC 3339, whole seconds, `Z`. Expiry is compared as text, so the layout is part of the rule |
| `rastrillo_migrations.applied_at` | RFC 3339 with a fraction of a second, `Z` |

DATA-7 is what "same data formats" means in practice. The kit carries a
database written by the Go probe, and `rastrillo-conform interop` swaps
files between two probes.

DATA-5 holds in Go for `db.Open`, which the probe uses. The older opener
behind `Options.DBPath` does not turn foreign keys on (`opendb.go`).
Whether it should is a Go question for a discussion of its own, since
turning them on could break an existing app's writes.

### MIG: migrations (`migrate`)

| ID | Rule |
|---|---|
| MIG-1 | Pending migrations run at boot, in order, once each, before the first request |
| MIG-2 | Each is recorded in `rastrillo_migrations` (`id`, `applied_at`, `checksum`) in the same transaction |
| MIG-3 | IDs are `<namespace>/<file name without .sql>`, such as `sessions/0001_init`, and checksums follow the algorithm below, so ledgers mean the same in every port |
| MIG-4 | An applied migration whose SQL changed stops the start, and the message names it |
| MIG-5 | A failed migration leaves neither its changes nor a ledger row, and stops the start |
| MIG-6 | SIGKILL during a migration leaves the database at the previous one, and the next start finishes the job |
| MIG-7 | Two processes starting at once on one file both start, and each migration runs once, as long as no single migration takes over 5 seconds |

The checksum: split the SQL on whitespace and join the pieces with one
space; remove any whitespace next to `(`, `)`, `,` or `;`; take the
SHA-256 of the UTF-8 bytes, in lower-case hex. So moving a line break
does not count as a change, and `a=1` to `a = 1` does.

### FORM: reading forms (`form`, `action`)

| ID | Rule |
|---|---|
| FORM-1 | Reads `application/x-www-form-urlencoded` and `multipart/form-data` |
| FORM-2 | A body over 1 MiB, or one that does not parse, answers 400 and changes nothing |
| FORM-3 | A text field is trimmed; a textarea is kept exactly as typed |
| FORM-4 | A refused form answers 422 and shows every typed value and one message per bad field |
| FORM-5 | Fields the app did not declare are ignored: posting `user_id` or `id` changes no owner and no key |
| FORM-6 | A successful write answers 303 |
| FORM-7 | A form holding bytes that are not UTF-8 gets a whole response, and the app keeps serving. Two servers in the TodoMVC bakeoff crashed on one such byte |

### CSRF (`csrf`)

| ID | Rule |
|---|---|
| CSRF-1 | POST, PUT, PATCH and DELETE need proof of the same origin; otherwise 403 and no change |
| CSRF-2 | `Sec-Fetch-Site` decides when present: `same-origin` and `none` pass, anything else fails |
| CSRF-3 | Without it, `Origin` must equal the app's origin exactly; without that, the origin of `Referer` must |
| CSRF-4 | With none of the three, the request is refused |
| CSRF-5 | An exempt path matches exactly: exempting `/hook` does not exempt `/hook/` |

### SESS: sessions (`sessions`, `internal/returnto`)

| ID | Rule |
|---|---|
| SESS-1 | The cookie is `__Host-rastrillo_session` with `Secure` on an https origin and `rastrillo_session` on http; always `HttpOnly`, `SameSite=Lax`, `Path=/` |
| SESS-2 | The token is 32 random bytes in unpadded base64url, and only its SHA-256 in hex is stored |
| SESS-3 | The `sessions` table is the one in `shared/migrations`, with times in the DATA-6 layout |
| SESS-4 | A session ends 30 days after it was made by default, however much it is used |
| SESS-5 | Signing in with a live session cookie ends the old session |
| SESS-6 | Signed out, a page that needs a session sends GET and HEAD to sign-in with a `return_to`, and answers other methods 403 |
| SESS-7 | Signing out deletes the row, and every session copied from it |
| SESS-8 | `return_to` is followed only when it is a path on this site; the vectors list the refused forms |
| SESS-9 | A page that needs a fresh sign-in sends a stale session to sign-in with `reauth=1` |
| SESS-10 | An unknown, expired or garbled cookie is treated as signed out, never as an error |

The kit tests expiry by editing `expires_at` in the database, so ports
need no fake clock. A SESS-7 test makes a copied session by inserting a
row with `parent_hash` set.

### OWN: ownership (`scope`)

| ID | Rule |
|---|---|
| OWN-1 | Reading, changing or deleting another person's row answers 404, the same as a row that does not exist |
| OWN-2 | An id that is not a positive whole number, or is too big for 64 bits, answers 404. `+1` and `01` are left open |
| OWN-3 | A list holds only the viewer's rows |

### FLASH (`flash`)

| ID | Rule |
|---|---|
| FLASH-1 | The cookie's name, attributes, 60-second life and encoding match the vectors |
| FLASH-2 | Shown once, then cleared |
| FLASH-3 | A malformed flash is cleared and shows nothing |

### ASSET: static files (`assets.go`)

| ID | Rule |
|---|---|
| ASSET-1 | The framework's asset link is `name.<16 hex>.ext`, where the hex starts the SHA-256 of the bytes served |
| ASSET-2 | A current hashed URL is cached for a year as immutable |
| ASSET-3 | A stale hash serves the current file with `no-cache` |
| ASSET-4 | A plain name serves the file with `no-cache` |
| ASSET-5 | Every answer has a strong ETag, and `If-None-Match` answers 304 |
| ASSET-6 | `..` in any encoding never leaves the static directory |

Minifying and slicing stylesheets are not in `core`. `ui` decides
whether ports need them.

### ERR: failures (`view`, `serve.go`, `ref.go`)

| ID | Rule |
|---|---|
| ERR-1 | A crash in a handler answers 500, and the app keeps serving |
| ERR-2 | A 500 never holds the error's own text |
| ERR-3 | A crash and a handled error answer alike: the log line carries a six-character reference, and the app's error page or the JSON answer shows the same one |
| ERR-4 | To a client that accepts `application/json`, a 500 and a missing row's 404 answer `{"status":N}`, with `ref` on the 500 |

**Go fails ERR-3 and ERR-4 for a crash today (my call to fix Go).**
`recoverPanics` never looks at `Accept`, so an API client gets an HTML
page or plain text. `serve.go` says the two kinds of 500 should "look
identical", so the rule follows that intent and Go gets a small fix.
The 403s from CSRF and sessions and the 400 for a bad body stay plain
text.

**ERR-1 and Blood.** The rule binds the port, not the language. A port
in a language whose crashes end the process has to isolate requests or
fail the rule. Gate 4 in section 11 checks this early.

## 9. The kit

```
rastrillo-conform run [--profile core] [--rule SESS-7] [--json out.json]
rastrillo-conform interop <conform.toml> <conform.toml>
rastrillo-conform rules [--profile core]
```

- Runs on Linux and macOS. `core` needs no browser and no network beyond
  loopback.
- Listens and connects only on loopback or unix sockets. Any test that
  starts a probe without `-socket` or a loopback `-addr` runs in a
  private network namespace: the `PORT` and 8080 defaults, a bad `PORT`,
  and the faulty probe's versions of each. A shared machine must not
  expose a port to its LAN, even when a probe is wrong.
- Where a namespace is not available, as on macOS, those tests are
  skipped and reported as "not checked".
- Exit code 0 when every claimed MUST was checked and passed, 1 when one
  failed or was not checked, 2 when the kit could not run the probe.
  `--allow-known` and `--allow-skipped` relax this for local work. The
  report never counts either as a pass, and a conformance claim needs a
  run without them **(my call)**.
- A failure prints the rule's text, what was sent, what came back and
  how to run that test alone.
- Tests start probes in parallel. Target: `core` under 60 seconds for
  the Go probe on docs-t1. A test may not sleep to wait for something it
  can poll.
- Reads the database with its own SQLite library. It never asks the
  probe what the database holds.

### Testing the kit

A test that cannot fail proves nothing. The kit's own suite runs a
deliberately broken probe: a small standalone Go app with a switch per
rule (`FAULT=SESS-7` keeps the row at sign-out). For every MUST, the
suite checks that the test passes with no fault and fails with that
rule's fault. A rule cannot merge without its fault.

This probe is separate from the Go implementation, because the kit may
not import Rastrillo.

## 10. Go

- `conformance/probe` is built with Rastrillo's public API only.
- `make conform` runs the kit against it. It joins `SUITE` in the
  `Makefile`, and the `@N` in `.amadan/ci.d/50-suite@N` goes up by one.
- The kit's version is pinned in the probe module's `go.mod`, so a new
  spec release never turns Go's CI red on its own.
- `make conform` needs network namespaces on the CI runners. Check that
  first; without them the RUN rules cannot be claimed.
- Bugs found in Go along the way are fixed as we go, at Paul's request,
  whether the kit or a person reading the code finds them. Each gets its
  own branch with a failing test first, under `CONTRIBUTING.md`. A
  security bug follows the private route described there.
- Existing vector files stay where they are. When a later profile covers
  them, the spec repo takes a copy and a Go test checks that the two
  match.

## 11. Blood

The port is an experiment and its README says so in its first
paragraph: pre-alpha language, unaudited cryptography, no production
use. It targets `core` and nothing else for now.

**What is there** (v0.0.19): HTTP/1.1 and HTTP/2, SSE and WebSockets,
SIGTERM-aware serving, unix sockets, `bsqlite` (a SQLite written in
Blood, not the C library), SHA-256, HMAC, HKDF, AES-GCM, Ed25519,
X25519, Argon2 and secure random numbers.

**What is not:** no HTML templating; and no P-256, P-384, ML-KEM or HPKE
in the standard library's signature list. So signed hub sessions,
passkeys and `sealed` cannot be ported yet. `core` needs none of these.

### Gates before the port

Four throwaway spikes, in order. Each answers one question, and the
answer is posted to a discussion.

1. **The binary.** Does a static Linux arm64 build run on Carloku?
   **Yes.** The TodoMVC bakeoff's Blood app went live there on
   2026-12-23, with a unix socket, a clean SIGTERM exit and WAL mode
   working. Leave that work's files alone.
2. **The database.** Does `bsqlite` write a WAL that stock SQLite reads
   while the app is writing, and does an answered write survive SIGKILL?
   CARLOS replicates the file from outside, so DATA-1 to DATA-4 rest on
   this. Searching the package signatures for WAL found nothing either
   way.
3. **Activation.** Can the server take a listener on file descriptor 3
   and on a unix socket, and drain on SIGTERM?
4. **Crashes.** Can a failed request answer 500 without ending the
   process?

Gates 2 to 4 were run on 2026-12-23 and none passed in full (discussion
789). Paul chose to port anyway, as an experiment beside Rust. See
`2026-12-23-rust-and-blood-ports-design.md`.

If a gate fails, stop, report what was found and ask Paul. Do not work
around it: Blood takes no outside pull requests, so a workaround would
be ours to carry. In particular, linking the C SQLite through Blood's
FFI is Paul's decision. The spec, the kit and Go's conformance go ahead
whatever Blood does.

### The port

- Repo `rastrillo/blood`: the library in `rastrillo/`, the probe in
  `probe/`.
- The API should read like Blood: services declared with `needs`,
  refusals with `fails`, `provide` in tests. It does not copy Go's names
  or `Options` struct.
- HTML in `core` comes from a small builder that escapes by default, and
  raw HTML needs an explicit call. Real templating waits for `ui`.
- The toolchain is pinned to v0.0.19. Moving to a newer one is its own
  commit, with the kit run before and after.
- The port's author works from the spec, the kit and `shared/` only. Any
  time they have to read Go source, that is a gap in the spec: file it
  and fix the spec. This is the real test of the whole idea.

## 12. Order of work

1. Create `rastrillo/spec`. Build the kit's runner, `conform.toml`,
   reporting and the faulty probe, with RUN and HTTP rules only.
2. Build the Go probe and `make conform`.
3. Add the other `core` groups one at a time: DATA and MIG, then FORM
   and CSRF, then SESS and OWN, then FLASH, ASSET and ERR. Each lands
   with rules, vectors, tests, faults and a passing Go probe.
4. Run the Blood gates alongside step 1. They need only the toolchain.
5. Release spec 0.1. Start the Blood port on RUN and HTTP, following the
   same order.
6. When Blood passes `core`, or a gate has stopped it, settle `core` 1.0
   and design `ui`.

Each step is useful if the work stops there.

## 13. Risks

| Risk | Answer |
|---|---|
| Blood breaks its syntax between 0.x releases | Pinned toolchain; experimental label |
| `bsqlite` is not safe under kill or outside readers | Gate 2, before any port code |
| The rules freeze Go accidents | Every rule needs a "Why" and an observable effect |
| The kit is flaky and gets ignored | No sleeps, one directory per test, a time target, a pinned version |
| Later profiles are far bigger than `core` (`ui` has over 50 partials) | Each gets its own design; `core` stands alone |
| Security fixes reach Go first and ports late | A fix that changes a rule is released in the spec once it is public; ports watch spec releases |

## 14. Left to the builder

- The kit's internal structure and its test framework.
- How the faulty probe implements each fault.
- The exact wording of each rule and of error messages, except where a
  rule quotes a value.
- Which Go edge-case tests become extra vectors.
- The Blood library's names and module layout.

Any user-facing copy (READMEs, a page on rastrillo.org) goes through the
usual copy review. The rules themselves are a specification and do not.
