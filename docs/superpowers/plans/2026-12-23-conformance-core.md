# Conformance kit and `core` profile Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Anyone can run `rastrillo-conform run` against a small app built
in any language and learn which `core` rules it meets, with Go passing
all of them in CI.

**Architecture:** A new repo, `rastrillo/spec`, holds the rules as
Markdown, the kit in Go, the vectors and the files every port shares. The
kit starts a probe app as a child process, talks to it over loopback or a
unix socket, and reads its SQLite file directly. A deliberately broken
probe proves that every check can fail. Go's own probe lives in
`rastrillo/rastrillo` under `conformance/probe`.

**Tech Stack:** Go 1.27, `github.com/BurntSushi/toml`,
`modernc.org/sqlite`, `golang.org/x/sys`. Nothing else in the kit.

**Spec:** `docs/superpowers/specs/2026-12-23-conformance-design.md`
(approved 2026-12-23). Read it first. This plan argues from it. Section
numbers below are the spec's.

## Scope

This plan covers the kit, all of `core`, Go's conformance and the Blood
gates. **The Blood port gets its own plan** after Task 13, because its
shape depends on what the gates find.

The TodoMVC bakeoff finished a Blood app on 2026-12-23. Its `STATUS.md`
(`app` worktree under
`~/amadan.net/carlos/todomvc-bakeoff-add-blood/.worktrees/blood/apps/blood/`)
settles part of section 11: a static arm64 binary runs on Carloku (gate
1), and a unix socket, a clean SIGTERM exit and WAL mode work. Still open:
file descriptor 3, draining open requests, SIGKILL, outside readers and
crashes.

## Global Constraints

- The kit never imports `amadan.net/rastrillo/rastrillo`. Task 1 tests it.
- Module path `amadan.net/rastrillo/spec`; the program is
  `cmd/rastrillo-conform`.
- The kit listens and connects only on loopback or unix sockets. A check
  that starts a probe without `-socket` or a loopback `-addr`, or that
  passes file descriptor 3, sets `Isolated: true` and runs in a private
  network namespace.
- No check sleeps to wait for something it can poll. The kit's per-check
  deadline is 60 seconds. `core` against the Go probe takes under 60
  seconds in total on docs-t1.
- Every MUST has at least one check and one fault. A rule merges with
  both or not at all.
- Rule IDs are never reused or renumbered.
- Go style is `skill/code.md`: 80 columns, 400-line files, 40-line
  functions, no one-letter names, comments that say why.
- Commit subjects are at most 79 characters, with the attribution line
  this session was given. Stage files by name, never `git add -A`.
- Git and worktree commands run outside the Bash sandbox. Work in a
  worktree on a branch in both repos, and land with
  `amadan branch merge -squash -message`.
- Reviews are by Astra through `codex`, since the work is built with
  Claude, and are posted in full as `CONTRIBUTING.md` asks.
- Let the fleet run full suites. Locally run only the tests you touched.
- READMEs and any site page go through copy review. Rules do not.

### Bugs in Go

Paul asked for these to be fixed as we go. When a check fails against the
Go probe, or reading the code shows a bug:

1. Decide which is wrong. If the rule only wrote down a Go accident, fix
   the rule. If Go is wrong, go on.
2. If it could expose data, skip a check or bypass sign-in, stop. It
   follows the private route in `CONTRIBUTING.md`, and nothing about it
   goes on a branch, a discussion or this plan.
3. Otherwise open a branch `fix-<slug>` in `rastrillo/rastrillo`, write
   the failing Go test, fix it, add a CHANGELOG line, and get it reviewed
   and landed on its own.
4. Add a line to the discussion "Go bugs found by the conformance work"
   on this branch: the rule, the symptom, the fix.
5. A fix that would change what existing apps do on upgrade goes to Paul
   first, in that discussion, with a recommendation.

## Review Focus

1. A probe that writes megabytes to stderr must not block. The kit keeps
   the last 64 KiB and drains the rest. (Task 2)
2. A probe that starts and never answers, or exits at once, fails within
   10 seconds with its exit code and log tail. (Task 2)
3. Ctrl-C during a run leaves no probe running and no temporary
   directory behind. (Task 2)
4. A port that orders cookie attributes or header names differently, or
   writes `samesite=lax`, still passes. (Task 9)
5. A port's pages may order attributes differently, use single quotes or
   leave out optional end tags. The kit parses HTML and never matches
   strings. (Task 3)

## File Structure

`rastrillo/spec`:

```
go.mod, README.md, CHANGELOG.md, Makefile, .amadan/ci.d/
rules/core.md                      the rules
rules/files.go                     embeds them: var Files embed.FS
probe/core.md                      what a core probe must serve
shared/shared.go                   embeds the shared files: var Files embed.FS
shared/migrations/...              SQL per release (Task 7)
shared/fixtures/static/...         files the probe serves (Task 10)
vectors/files.go, vectors/core/*.json   vectors, embedded the same way
interop/files.go, interop/core-go.db    a database the Go probe wrote (Task 11)
cmd/rastrillo-conform/main.go      flags and exit codes only
internal/rules/                    parse rules
internal/conform/                  config, report, running checks
internal/probe/                    start, stop and talk to a probe
internal/isolate/                  the network namespace
internal/page/                     read a probe's HTML
internal/core/                     the core checks, one file per group
internal/faulty/                   the broken probe, one file per group
```

`rastrillo/rastrillo`:

```
conformance/coverage.txt           every package's profile
conformance/coverage_test.go
conformance/probe/                 its own module: go.mod, main.go,
                                   app.go, routes.go, notes.go, pages.go,
                                   vectors.go, conform.toml, Makefile
Makefile, .amadan/ci.d/50-suite@N  the conform role
```

---

### Task 1: The repo and the rule format

**Files:**
- Create: `go.mod`, `Makefile`, `.amadan/ci.d/10-ci`, `rules/core.md`,
  `rules/files.go` (Go embeds only at or below a file's own directory),
  `internal/rules/rules.go`, `internal/rules/rules_test.go`,
  `internal/rules/graph_test.go`

**Interfaces:**
- Produces:

```go
package rules

type Level string // "MUST" or "SHOULD"

type Rule struct {
	ID, Title, Body, Why string
	Level                Level
	Carlos               []string // "8.1"
	Withdrawn            string   // the version, or ""
}

func Parse(profile string, source []byte) ([]Rule, error)
func Core() []Rule // the embedded rules/core.md; panics if it is broken
```

- [ ] **Step 1: Create the repo**

Run `amadan repo create rastrillo/spec -tier private`, clone it beside
the others, and start a branch with `amadan start core-kit`. It stays
private until Task 12.

- [ ] **Step 2: Write the failing tests**

A rule is a `### ID  Title` heading, a body, then `Level:`, `Why:` and
`CARLOS:` lines. `Level:` is explicit, because a body can hold more than
one keyword.

```go
const sample = `# core

### RUN-1  Starting

The probe MUST start.

Level: MUST
Why: nothing else can be checked.
CARLOS: 6.4, 12.4

### RUN-2  Gone

Withdrawn in 0.2.
`

func TestParseReadsEveryField(t *testing.T) {
	got, err := Parse("core", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []Rule{
		{ID: "RUN-1", Title: "Starting", Body: "The probe MUST start.",
			Level: "MUST", Why: "nothing else can be checked.",
			Carlos: []string{"6.4", "12.4"}},
		{ID: "RUN-2", Title: "Gone", Withdrawn: "0.2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
```

`TestParseRefuses` is a table: a missing `Why:`, a missing `Level:`, a
`Level:` that is neither word, a body without the level's word, and a
repeated ID. Each error names the rule's ID.
`TestTheKitDoesNotImportRastrillo` runs `go list -deps ./...` and fails
on any path with the prefix `amadan.net/rastrillo/rastrillo`.

- [ ] **Step 3: Run them.** `go test ./internal/rules/` Expected: FAIL,
  `Parse` undefined.
- [ ] **Step 4: Implement `Parse` and `Core`.**
- [ ] **Step 5: Write RUN-1 to RUN-10 and HTTP-1 to HTTP-5 in
  `rules/core.md`** from section 8, each with a Why. HTTP-3 lists the
  exact values:

| Header | Value |
|---|---|
| `Content-Security-Policy` | `rastrillo.DefaultCSP` as at v0.65.0, copied in full |
| `X-Content-Type-Options` | `nosniff` |
| `X-Frame-Options` | `DENY` |
| `Referrer-Policy` | `strict-origin-when-cross-origin` |
| `Strict-Transport-Security` | `max-age=31536000` |

  Add the CARLOS 12.4 departure (section 3) under RUN-3.
- [ ] **Step 6: `make ci`** runs gofmt, vet, staticcheck, and
  `go test ./...`. Expected: PASS.
- [ ] **Step 7: Commit** "Add the rule format and the first core rules".

### Task 2: Starting a probe

**Files:**
- Create: `internal/conform/config.go` + test, `internal/probe/probe.go`,
  `internal/probe/tail.go`, `internal/probe/probe_test.go`,
  `internal/probe/testdata/stub/main.go`, `internal/isolate/isolate_linux.go`,
  `internal/isolate/isolate_other.go`, `internal/isolate/isolate_test.go`

**Interfaces:**
- Produces:

```go
package conform

type KnownFailure struct{ Rule, Reason string }

type Config struct {
	Implementation, Version string
	Profiles                []string
	Build, Command, Vectors []string
	KnownFailures           []KnownFailure // [[known-failure]]
	Dir                     string         // where conform.toml is
}

func LoadConfig(path string) (Config, error)

package probe

type Start struct {
	Args     []string          // after the kit's own arguments
	Env      map[string]string // added to a clean environment
	Dir      string            // holds probe.db; made when empty
	Release  string            // PROBE_RELEASE; "" means "1"
	Origin   string            // PROBE_ORIGIN; "" means http://probe.test
	TCP      bool              // -addr on loopback, not a unix socket
	Bare     bool              // neither -addr nor -socket: isolated only
	Listener *os.File          // passed as file descriptor 3
}

type Process struct{ /* private */ }

func Launch(ctx context.Context, command []string, start Start) (*Process, error)
func (process *Process) Client() *http.Client // never follows redirects
func (process *Process) URL(path string) string
func (process *Process) Database() string // path to probe.db
func (process *Process) Dir() string
func (process *Process) Signal(signal os.Signal) error
func (process *Process) Kill() error
func (process *Process) Wait(ctx context.Context) (exitCode int, err error)
func (process *Process) Log() string // the last 64 KiB of stderr
func (process *Process) Close()      // kills it; removes a dir it made

type StartError struct { // Launch's error when the probe never answers
	ExitCode int // -1 while still running
	Log      string
}

package isolate

func Available() bool
// Command returns a command that re-runs this binary with args in a new
// user and network namespace. Its first act must be Up.
func Command(ctx context.Context, args ...string) (*exec.Cmd, error)
func Up() error // brings the namespace's loopback up
```

The clean environment holds only `PATH`, `HOME`, `TMPDIR` and what a
`Start` adds, so a `PORT` in the caller's shell cannot change a result.
`Launch` polls `GET /healthz` every 20 ms for up to 10 seconds. The
probe runs in its own process group, and `Close` kills the group.

- [ ] **Step 1: Write the failing tests.** `testdata/stub` is a tiny
  server with modes chosen by an environment variable: `ok`, `loud`
  (8 MiB to stderr before listening), `silent` (never listens),
  `exit3`.
  - `TestLaunchAnswersOnAUnixSocketAndOnTCP`
  - `TestALoudProbeDoesNotBlock`: `Log()` is at most 65536 bytes and ends
    with the stub's last line.
  - `TestASilentProbeFailsWithinTenSeconds`: a `StartError`, `ExitCode`
    -1, in under 11 seconds.
  - `TestAProbeThatExitsIsReportedAtOnce`: `ExitCode` 3, in under 2
    seconds.
  - `TestCancellingLeavesNothingBehind`: cancel the context, then assert
    the process group is gone (`syscall.Kill(-pid, 0)` is `ESRCH`) and
    the directory does not exist.
  - `TestLoadConfig...`: section 7's example round-trips; an unknown key,
    an empty `command` and an unknown profile are refused by name.
  - `TestAnIsolatedProbeCannotBeReached`: inside the namespace the stub
    answers on `:8080`; outside, connecting to that port fails. Skips
    when `Available()` is false.
- [ ] **Step 2: Run them.** Expected: FAIL, undefined names.
- [ ] **Step 3: Implement.** `isolate` uses `SysProcAttr.Cloneflags` with
  `CLONE_NEWUSER|CLONE_NEWNET` and one uid mapping, and brings `lo` up
  with a `SIOCSIFFLAGS` ioctl. `isolate_other.go` reports false.
- [ ] **Step 4: Run the tests.** Expected: PASS.
- [ ] **Step 5: Check the fleet.** Push the branch, and read the CI log
  for whether `TestAnIsolatedProbeCannotBeReached` ran or was skipped.
  The runners use bwrap, which may refuse a nested namespace. If it was
  skipped, open a discussion with the runner's error and ask Paul. The
  RUN rules cannot be claimed in CI without it.
- [ ] **Step 6: Commit** "Start, watch and stop a probe".

### Task 3: Checks, faults and the report

**Files:**
- Create: `internal/conform/check.go`, `run.go`, `report.go` and tests,
  `internal/page/page.go` + test, `internal/faulty/cmd/faulty/main.go`,
  `internal/faulty/faulty.go`, `internal/core/core.go`,
  `internal/core/faults_test.go`, `cmd/rastrillo-conform/main.go`

**Interfaces:**
- Consumes: `rules.Core`, `probe.Launch`, `isolate.Command`.
- Produces:

```go
package conform

type Check struct {
	Rule, Name string // "RUN-3", "PORT beats 8080"
	Isolated   bool
	Run        func(test *T)
}

type T struct{ /* private */ }

func (test *T) Launch(start probe.Start) *probe.Process // fatal on error
func (test *T) TryLaunch(start probe.Start) (*probe.Process, error)
func (test *T) Vector(kind string, input any) Answer
func (test *T) Context() context.Context
func (test *T) Dir() string
func (test *T) Errorf(format string, args ...any)
func (test *T) Fatalf(format string, args ...any)

type Answer struct {
	Out                  json.RawMessage
	Refused, Unsupported bool
}

type Status string // "pass", "fail", "warn", "known", "not checked"

type Outcome struct {
	Rule, Check, Detail string
	Status              Status
	Millis              int64
}

type Options struct {
	Profile, Rule             string
	AllowKnown, AllowSkipped  bool
	Env                       map[string]string // for every probe
}

func Run(ctx context.Context, config Config, checks []Check,
	known []rules.Rule, options Options) ([]Outcome, error)
func ExitCode(outcomes []Outcome, options Options) int

package page

type Page struct{ /* private */ }

func Read(response *http.Response) (*Page, error)
func (page *Page) Has(selector string) bool
func (page *Page) Text(selector string) string
func (page *Page) Attribute(selector, name string) string
func (page *Page) Value(field string) string // an input or a textarea
func (page *Page) All(selector string) []string

package core

func Checks() []conform.Check

package faulty

// On reports whether the environment asks for this fault: FAULT is
// "<rule>/<check name>".
func On(rule, check string) bool
```

`page` parses with `golang.org/x/net/html` and supports only the
selectors used here: `tag`, `[name]`, `[name=value]` and one tag with one
attribute.

- [ ] **Step 1: Write the failing tests.**
  - `TestExitCode` is a table over section 9's rules: all pass 0; a fail
    1; a known failure 1, and 0 with `AllowKnown`; a skipped MUST 1, and
    0 with `AllowSkipped`; a failing SHOULD 0.
  - `TestAReportNeverCallsAKnownFailureAPass`.
  - `TestAFailureSaysHowToRunItAgain`: holds the rule's text, what was
    sent, what came back and
    `rastrillo-conform run --rule RUN-2`.
  - `TestPageReadsHTMLHoweverItIsWritten`: attribute order swapped,
    single quotes, no `</li>`, a textarea with a leading newline.
  - `TestEveryRuleHasACheckAndEveryCheckARule`.
  - `TestEveryMustCheckCatchesItsFault`, in `faults_test.go`: for every
    check, a run with no fault passes and a run with its own fault fails
    on that check. A check whose fault the faulty probe does not know
    fails the test: on a `FAULT` it does not know the probe exits 64.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** `Run` starts at most `GOMAXPROCS` checks at
  once. An isolated check runs in one child per check, started with the
  hidden subcommand `isolated <conform.toml> <rule>/<check>`, which
  prints one `Outcome` as JSON. The faulty probe uses only the standard
  library and `modernc.org/sqlite`, and answers `/healthz` for now.
- [ ] **Step 4: Run the tests.** Expected: PASS, with
  `TestEveryRuleHasACheck...` listing the missing rules. Give it a
  `pending` list naming RUN and HTTP; Task 4 empties it.
- [ ] **Step 5: Commit** "Run checks, prove they can fail, report".

### Task 4: RUN and HTTP

**Files:**
- Create: `internal/core/run.go`, `internal/core/listen.go`,
  `internal/core/http.go`, `internal/faulty/run.go`,
  `internal/faulty/http.go`, `probe/core.md`

**Interfaces:**
- Consumes: `conform.Check`, `conform.T`.
- Produces: `probe/core.md`, holding section 7's start-up contract,
  routes, notes table, environment and vector protocol. Every port reads
  this instead of the design.

Each row is one check, and its last column is that check's fault.

| Rule | Check | Passes when | Fault |
|---|---|---|---|
| RUN-1 | `serve` is optional | `serve -socket S -db D` and `-socket S -db D` both answer `/healthz` | `serve` refused |
| RUN-1 | flag spellings | `--socket S`, `-socket=S` and `--db=D` work | `=` form refused |
| RUN-2 | unknown flag | `-colour red` exits non-zero in 5 s; the log holds `colour` | starts anyway |
| RUN-2 | extra argument | `serve extra` exits non-zero; the log holds `extra` | starts anyway |
| RUN-3 | descriptor 3 first | with `LISTEN_FDS=1`, no `LISTEN_PID`, and `-addr 127.0.0.1:8099`, answers on the passed listener; 8099 is closed | uses `-addr` |
| RUN-3 | another process's descriptor | `LISTEN_PID=1`: answers on `-addr` | uses fd 3 |
| RUN-3 | `-addr` beats `PORT` | `PORT=8098`: 8099 answers, 8098 is closed | uses `PORT` |
| RUN-3 | `PORT` beats 8080 | `PORT=8098`: 8098 answers | uses 8080 |
| RUN-3 | 8080 last | 8080 answers | uses 8081 |
| RUN-4 | bad `PORT` | for each of `0`, `65536`, `http`, `-1`, ` 80`: non-zero exit, and the log holds the value | falls back to 8080 |
| RUN-4 | unused bad `PORT` | `PORT=http` with `-addr`: starts | refuses |
| RUN-5 | stale socket | a socket file left by a killed probe: starts | refuses |
| RUN-6 | state directory | `STATE_DIRECTORY=X`, `-db app.db`: `X/app.db` exists, the working directory's does not | ignores it |
| RUN-6 | absolute path | an absolute `-db` is used as given | joins it |
| RUN-7 | file exists | the file exists when `/healthz` first answers | made on first write |
| RUN-8 | drain | `/probe/slow?ms=1500` in flight at SIGTERM still answers `done`; new connections are refused; the process ends | exits at once |
| RUN-8 | SIGINT too | the same with SIGINT | ignores SIGINT |
| RUN-8 | ten-second limit | `/probe/slow?ms=30000` at SIGTERM: the process ends between 9 and 14 s | waits for ever |
| RUN-9 | slow headers | half a request line, then nothing: closed between 15 and 30 s | never closed |
| RUN-10 | long response | `/probe/slow?ms=25000` answers `done` | cut at 20 s |
| HTTP-1 | healthz | 200, body `ok`, and no `Set-Cookie`, with a garbled session cookie sent | needs a session |
| HTTP-2 | version | 200, body equals `version` in `conform.toml` | `dev` |
| HTTP-3 | baseline headers | on `/`, `/nope`, `/probe/panic`, a CSRF 403 and `/static/probe.css`, every header has its exact value | missing on 404 |
| HTTP-4 | the app wins | `/probe/header` has one `X-Frame-Options`, `SAMEORIGIN` | both sent |
| HTTP-5 | no inline code | parsed CSP: `script-src`, else `default-src`, has no `'unsafe-inline'`, and `style-src` has only `'self'`, `'unsafe-hashes'` and the two listed hashes | `'unsafe-inline'` added |

All RUN-3 checks, and both RUN-4 checks, are isolated. HTTP-3's 403 is a
POST to `/notes` with `Sec-Fetch-Site: cross-site`.

- [ ] **Step 1: Write `probe/core.md`.**
- [ ] **Step 2: Write the checks, and add the faults' names to the faulty
  probe without behaviour.** Run
  `go test ./internal/core -run TestEveryMust`. Expected: FAIL for every
  row, because the good probe lacks the routes.
- [ ] **Step 3: Give the faulty probe the good behaviour**, then each
  fault. Run again. Expected: PASS. Empty the `pending` list.
- [ ] **Step 4: Commit** "Check how a probe starts, stops and answers".

### Task 5: The Go probe and coverage

**Files (in `rastrillo/rastrillo`, branch `conformance-probe`):**
- Create: `conformance/coverage.txt`, `conformance/coverage_test.go`,
  `conformance/probe/{go.mod,main.go,app.go,routes.go,pages.go,conform.toml,Makefile}`
- Modify: `Makefile`, `CONTRIBUTING.md`

**Interfaces:**
- Consumes: `probe/core.md`, `shared.Files`.
- Produces: `make conform`, which builds the kit from
  `$(KIT)` (default `../rastrillo-spec`, a sibling checkout) and runs it.
  It is not in `SUITE` until Task 12.

`coverage.txt`, its test and the `CONTRIBUTING.md` line land on their own.
The probe stays on its branch until Task 12, with a `replace` for
`amadan.net/rastrillo/spec` pointing at `$(KIT)`, because the spec repo is
private until then and `main` is public.

`main.go` uses `rastrillo.Resolve`, `db.Open` and `rastrillo.Serve` as
`docs/site/app-shape.md` shows, with `chi` through `action.Routes`. The
version is stamped with `-X
amadan.net/rastrillo/rastrillo.BuildVersion=0.0.0-probe`, and
`conform.toml` says the same.

- [ ] **Step 1: Write the failing coverage test.**
  `TestEveryPackageHasAProfile`: every package from `go list ./...` in the
  root module and in `money` has a line, except those under `examples`,
  `bench`, `hack` and `tour`. Every line names a real package or file, and
  a known profile or `go-only` with a reason. A package listed by file
  lists all its non-test Go files. Run it. Expected: FAIL, no
  `coverage.txt`.
- [ ] **Step 2: Write `coverage.txt`.** Section 5's table decides. When
  a package fits two, list it by file. Run the test. Expected: PASS.
- [ ] **Step 3: Add to `CONTRIBUTING.md`:** "If your change adds a feature
  or changes what a browser, a client or the database sees, say in the
  branch description whether a rule in `rastrillo/spec` needs to change."
- [ ] **Step 4: Build the probe** with the routes RUN and HTTP need.
- [ ] **Step 5: Run `make conform`.** Expected: every RUN and HTTP check
  passes, or a finding for the bug process above.
- [ ] **Step 6: Commit** "Add the Go conformance probe and coverage list".

### Task 6: Two known Go findings

**Files (in `rastrillo/rastrillo`):**
- Modify: `serve.go:518-537` (`recoverPanics`), `view/view.go`,
  `CHANGELOG.md`
- Test: `serve_test.go`

**Finding 1: a crash ignores `Accept`** (ERR-3, ERR-4). Branch
`fix-panic-json`.

- [ ] **Step 1: Write the failing test.**

```go
func TestAPanicAnswersAJSONClientInJSON(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	handler := recoverPanics(nil, logger, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("secret") }))
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Accept", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	var body struct {
		Status int
		Ref    string
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %q", recorder.Body)
	}
	if recorder.Code != 500 || body.Status != 500 || len(body.Ref) != 6 {
		t.Errorf("got %d %+v, want 500 with a six-character ref",
			recorder.Code, body)
	}
	if !strings.Contains(logged.String(), "ref="+body.Ref) {
		t.Errorf("log lacks ref %q: %s", body.Ref, &logged)
	}
	if strings.Contains(recorder.Body.String(), "secret") {
		t.Error("the response holds the panic's text")
	}
}
```

  Add `TestAPanicStillDrawsTheAppsErrorPage` for an HTML client, which
  passes before and after.
- [ ] **Step 2: Run it.**
  `go test . -run TestAPanicAnswersAJSONClientInJSON`. Expected: FAIL,
  `not JSON: "Something went wrong.\n"`.
- [ ] **Step 3: Implement.** `view` imports the root package, so the root
  cannot call `view.writeJSON`. Move it and `wantsJSON` to a new
  `internal/jsonerror` package as
  `func Write(w http.ResponseWriter, r *http.Request, status int, ref string) bool`,
  and call it from both.
- [ ] **Step 4: Run `go test . ./view ./action`.** Expected: PASS.
- [ ] **Step 5: Review, CHANGELOG, land.**

**Finding 2: `rastrillo.OpenDB` leaves foreign keys off**, and
`db.Open` turns them on (`opendb.go:30`, `db/db.go:78`).

- [ ] **Step 6: Ask Paul in the bugs discussion. Do not change it.** With
  foreign keys on, SQLite's `DROP TABLE` deletes the table's rows first,
  which fires `ON DELETE CASCADE`. `Options.Migrations` runs plain SQL and
  does not turn them off around a rebuild, as `migrate.Apply` does. So
  switching them on could delete an existing app's rows on upgrade.
  Recommend: leave the behaviour, say so in `OpenDB`'s comment and
  `docs/site/data.md`, and point new apps to `db.Open`.

### Task 7: DATA, MIG and the vector protocol

**Files:**
- Create (spec): `shared/shared.go`, `shared/migrations/**`,
  `internal/core/data.go`, `internal/core/migrate.go`,
  `internal/conform/vector.go`, `vectors/core/migration-checksum.json`,
  faults for each; rules DATA-1 to DATA-6 and MIG-1 to MIG-7
- Modify (Go probe): `app.go`, `notes.go`, `vectors.go`

**Interfaces:**
- Produces: `shared.Files embed.FS`, laid out as:

```
migrations/sessions/0001_init.sql, 0002_parent.sql   copied from Go
migrations/notes/1/0001_init.sql                     the notes table
migrations/notes/2/0002_pinned.sql                   ADD COLUMN pinned
migrations/notes/2-edited/0001_init.sql              0001 with body renamed
migrations/notes/2-broken/0003_broken.sql            CREATE TABLE extra, then INSERT INTO missing
migrations/notes/2-slow/0003_slow.sql                500,000 rows from a recursive CTE
```

  A release applies `sessions`, then the notes files of every release up
  to it. `T.Vector` keeps one vectors process per run and gives an answer
  5 seconds.

- [ ] **Step 1: Write the rules**, with the checksum algorithm and three
  time layouts from section 8 in full.
- [ ] **Step 2: Write the vectors.** Each is
  `{"name","why","kind","in","out"}`. `migration-checksum` covers: plain
  SQL; a line break moved; spaces added round `(`, `)`, `,` and `;`;
  `a=1` against `a = 1`, which must differ; tabs and CRLF; a non-ASCII
  comment; an empty string. Produce the outputs with a 10-line script
  kept in `vectors/core/README.md`, not with Rastrillo.
- [ ] **Step 3: Write the checks.** The kit opens the file with
  `modernc.org/sqlite`, which is SQLite's own C code translated to Go, so
  it stands in for stock SQLite.

| Rule | Check | Passes when | Fault |
|---|---|---|---|
| DATA-1 | WAL and intact | `journal_mode` is `wal`, and `integrity_check` is `ok` with the probe running and again after it stops | `DELETE` mode |
| DATA-2 | kill after write | 50 notes, each 303 read before the next; SIGKILL; restart: all 50 are listed | writes batched in memory |
| DATA-2 | kill during writes | 8 clients write until SIGKILL at a random time up to 500 ms, 20 rounds: every note that got a 303 is there | as above |
| DATA-3 | outside reader | a read transaction held open while 20 notes are posted: all 303, and the reader keeps its snapshot | exclusive locking |
| DATA-4 | short lock | the kit holds `BEGIN IMMEDIATE` for 2 s: a POST answers 303, 1.5 to 5 s later | no busy timeout |
| DATA-5 | foreign keys | `POST /probe/orphan` answers 500, and no row is added | pragma off |
| DATA-6 | note times | `created_at` matches `^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\.\d{1,9})?\+00:00$`, `julianday()` is not null, and it is within 5 s of now | local zone |
| DATA-6 | session times | `created_at` and `expires_at` match `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$` | adds a fraction |
| MIG-1 | upgrade | make 3 notes on release 1, start release 2: the column exists, and the notes are there | runs after first request |
| MIG-2 | ledger | the ledger's rows are exactly the release's IDs in order, and a restart changes none | rewrites `applied_at` |
| MIG-3 | IDs and checksums | IDs are `sessions/0001_init`, `sessions/0002_parent`, `notes/0001_init`, and each checksum equals the vector algorithm's | no namespace |
| MIG-3 | vectors | every `migration-checksum` vector matches | no trimming at `(` |
| MIG-4 | edited | release 1, then `2-edited`: non-zero exit, and the log holds `notes/0001_init` | ignores checksums |
| MIG-5 | broken | release 2, then `2-broken`: non-zero exit, no `extra` table, no ledger row for 0003, and release 2 still starts | no transaction |
| MIG-6 | killed | `2-slow` killed at 10 points spread over its measured run time: the ledger has 0003 and all rows, or neither; then it starts and finishes | commits in batches |
| MIG-7 | two at once | two probes start on one release 1 file with release 2: both answer, and the ledger has each ID once | the loser exits |

  DATA-5 needs one more probe route, `POST /probe/orphan`. It inserts into
  `probe_children`, whose `note_id` references `notes(id)`, with an id
  that does not exist. Section 7 of the design has both.

- [ ] **Step 4: Faults first, then the good behaviour**, as in Task 4.
  Expected at the end: PASS.
- [ ] **Step 5: Extend the Go probe** with notes, orphan and vectors. A Go
  test checks that `shared`'s sessions SQL has the same bytes as the
  `sessions` package's. Run `make conform`. Handle findings.
- [ ] **Step 6: Commit in both repos** "Check the database file and
  migrations".

### Task 8: FORM and CSRF

**Files:**
- Create (spec): `internal/core/form.go`, `internal/core/csrf.go`,
  `vectors/core/form.json`, faults, rules FORM-1 to 7 and CSRF-1 to 5
- Modify (Go probe): `notes.go`, `routes.go`

**Interfaces:**
- Produces, in `internal/core/session.go`, for Tasks 9 to 11:

```go
// signIn posts to /probe/sign-in and returns a client holding the cookie.
func signIn(test *conform.T, process *probe.Process, subject string, age time.Duration) *http.Client
// post sends a form with Origin set to the probe's origin.
func post(test *conform.T, client *http.Client, process *probe.Process, path string, fields url.Values) *http.Response
```

| Rule | Check | Passes when | Fault |
|---|---|---|---|
| FORM-1 | both encodings | the same note posted each way is stored the same, including `é`, `&`, `+` and a newline | no multipart |
| FORM-2 | too big | a 1 MiB + 1 body, urlencoded and multipart: 400, no new row | no cap |
| FORM-2 | under the cap | a body of 1,000,000 bytes: 303, stored in full | caps at 64 KiB |
| FORM-2 | broken | `title=%zz`, and multipart with no closing boundary: 400, no row | ignored |
| FORM-3 | trimming | title `"  a  "` is stored as `a`; body `"  a \r\n b  "` is stored unchanged. The `form-text` and `form-textarea` vectors match | trims the body |
| FORM-4 | shown again | a blank title with body `<b>x</b>`: 422, `[data-error=title]` holds a message, no other field has one, and the textarea holds `<b>x</b>` as text | body lost |
| FORM-4 | on edit too | the same on `POST /notes/{id}`, and the row is unchanged | 200 |
| FORM-5 | extra fields | posting `owner=bob&id=999&created_at=2000-01-01` changes none of them, on create and on edit | binds all fields |
| FORM-6 | see other | create, edit and delete answer 303 with a same-site `Location` | 302 |
| FORM-7 | bad bytes | a title of the bytes `ff fe`, posted each way, gets a whole response (any status), and the next `GET /` is 200 | exits on it |
| CSRF-1 | methods | cross-site POST to `/notes`: 403, no row; cross-site GET of `/`: 200 | GET only |
| CSRF-2 | fetch metadata | `same-origin` and `none` pass; `cross-site`, `same-site` and `nonsense` fail even with a right `Origin` | `same-site` passes |
| CSRF-3 | origin | exact passes; another port, another scheme, a trailing slash and `null` fail; a wrong `Origin` fails with a right `Referer` | compares hosts only |
| CSRF-3 | referer | with no `Origin`, a `Referer` on the origin passes, and `http://probe.test.evil.example/` fails | prefix match |
| CSRF-4 | nothing | no evidence: 403 | allowed |
| CSRF-5 | exempt | `POST /hook` with none: 204; `/hook/`, `/HOOK` and `/hook/x`: 403 | prefix match |

- [ ] **Step 1: Rules and vectors. Step 2: Checks and fault names; run:
  FAIL. Step 3: Good behaviour and faults; run: PASS. Step 4: Go probe;
  `make conform`; handle findings. Step 5: Commit in both repos** "Check
  forms and cross-origin posts".

### Task 9: SESS and OWN

**Files:**
- Create (spec): the checks in `internal/core/session.go`,
  `internal/core/own.go`, `vectors/core/return-to.json`,
  `vectors/core/token-hash.json`, faults, rules SESS-1 to 10 and OWN-1
  to 3
- Modify (Go probe): `routes.go`, `app.go`

Cookies are read with `http.ParseSetCookie`, so order and case do not
matter.

| Rule | Check | Passes when | Fault |
|---|---|---|---|
| SESS-1 | http and https | with `PROBE_ORIGIN` http, then https: names, `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`, no `Domain` | https without `Secure` |
| SESS-2 | token | the value is 43 characters of base64url; the row's hash is its SHA-256 in hex; the token is in no byte of the database or WAL; two sign-ins differ | stores the token |
| SESS-3 | row | the row has the subject, method `probe` and an `auth_time` `auth_age` seconds ago | empty method |
| SESS-4 | thirty days | `expires_at` is 30 days after `created_at`, and using the session does not move it | sliding |
| SESS-4 | ended | set `expires_at` a minute ago: signed out | ignores it |
| SESS-5 | rotation | sign in twice with one browser: the first token is dead, its row gone | keeps it |
| SESS-6 | page | GET and HEAD `/notes?x=1`: 303 to `/signin`, with `return_to` `/notes?x=1` | 401 |
| SESS-6 | write | a same-origin POST to `/notes`: 403, no `Location` | 303 |
| SESS-7 | sign out | the row is gone, the cookie is cleared, and the old cookie is signed out | clears the cookie only |
| SESS-7 | copies | a row with `parent_hash` set, and a copy of that copy: all gone | leaves copies |
| SESS-8 | return to | every `return-to` vector matches, and `/probe/sign-in` with `return_to=//evil.example` goes to `/` | allows `//` |
| SESS-9 | step up | with `auth_age=3600`, `/account`: 303 to `/signin` with `reauth=1` and the `return_to`; with 60: 200; with an empty `auth_time`: 303 | ignores age |
| SESS-10 | garbled | no cookie, `x`, 5,000 characters, and a well-formed unknown token: `/` is 200, and `[data-viewer]` is empty | 500 |
| OWN-1 | another's row | Bob's GET, POST and delete of Ann's note: 404, the same body as a missing note, and the row is unchanged | 403 |
| OWN-2 | bad ids | `abc`, `0`, `-1`, `1.5`, `99999999999999999999`, `%2e%2e`: 404 | 400 |
| OWN-3 | lists | Ann and Bob each see only their own; so does a subject holding `%`, a quote and an emoji | all rows |

`return-to` vectors: `/`, `/a?b=c#d`, `""`, `a`, `//evil.example`,
`https://evil.example`, `/\evil.example`, `/a/../\evil.example/`,
`/\t/evil.example` with a real tab, a CR, an LF, a NUL, a DEL, and
`/é`.

- [ ] **Steps 1 to 5:** as Task 8. Commit "Check sessions and ownership".

### Task 10: FLASH, ASSET and ERR

**Files:**
- Create (spec): `internal/core/flash.go`, `asset.go`, `errors.go`,
  `shared/fixtures/static/{probe.css,plain.txt,nested/dot.min.js}`,
  `vectors/core/flash.json`, `vectors/core/asset.json`, faults, and the
  rules
- Modify (Go probe): `pages.go`, `routes.go`, `vectors.go`

| Rule | Check | Passes when | Fault |
|---|---|---|---|
| FLASH-1 | cookie | after creating a note: `rastrillo_flash`, `HttpOnly`, `SameSite=Lax`, `Path=/`, `Max-Age=60`; the value decodes to `notice`, a zero byte, `Note created.`; the vectors match | padded base64 |
| FLASH-2 | once | the next `/` shows it with `data-kind=notice` and clears the cookie; the one after shows none | not cleared |
| FLASH-3 | malformed | `!!!`, and base64 with no zero byte: 200, no flash, cookie cleared | 500 |
| ASSET-1 | link | `link[data-asset]` is `/static/probe.<hex>.css`, the hex being the first 16 of the served bytes' SHA-256; `asset-hash` and `asset-path` vectors match | hash of the name |
| ASSET-2 | current | `Cache-Control` is `public, max-age=31536000, immutable` | `no-cache` |
| ASSET-3 | stale | another 16-hex hash: 200, current bytes, `no-cache` | 404 |
| ASSET-4 | plain | `/static/plain.txt`: 200, `no-cache`, `text/plain` | immutable |
| ASSET-5 | revalidate | a strong ETag; sent back, 304 with no body; another ETag, 200 | none |
| ASSET-6 | traversal | `/static/../probe.db` sent raw, `..%2f`, `%2e%2e/`, `..%5c`, and double-encoded: never 200, and never the database's bytes | cleans the path |
| ERR-1 | keeps serving | 20 requests to `/probe/panic` with 20 to `/` at once: every `/` is 200, and the same process answers after | exits |
| ERR-2 | no text | neither 500 holds `probe-secret` | shows it |
| ERR-3 | reference | for panic and fail, HTML and JSON: `[data-ref]` or `ref` is 6 characters of `a-z2-7`, and a log line holds it with the secret text | crash has none |
| ERR-4 | JSON | with `Accept: application/json`: panic and fail give status 500 with `ref`; a missing note gives exactly `{"status":404}` | HTML |

- [ ] **Steps 1 to 5:** as Task 8. ERR-3 and ERR-4 fail on the Go probe
  until Task 6 lands. Commit "Check flashes, static files and failures".

### Task 11: Databases that move between ports

**Files:**
- Create (spec): `internal/core/interop.go`, `interop/core-go.db`,
  `interop/README.md`, rule DATA-7, its fault
- Modify: `cmd/rastrillo-conform/main.go`

**Interfaces:**
- Produces: `rastrillo-conform interop <a/conform.toml> <b/conform.toml>`.

- [ ] **Step 1: Write the check.** DATA-7 copies `core-go.db` to a new
  directory, moves its session's `expires_at` ahead, and starts the probe.
  With the fixture's session cookie (its token is in `interop/README.md`),
  Ann's 3 notes are listed, one can be edited, the ledger has not changed,
  and starting release 2 works. Fault: a different session time layout.
- [ ] **Step 2: Write the subcommand's test** with two copies of the
  faulty probe. It writes with A and reads with B, then the other way, and
  names the direction that failed.
- [ ] **Step 3: Run: FAIL. Implement. Run: PASS.**
- [ ] **Step 4: Make `core-go.db`** with the Go probe, checkpointed so
  there is no `-wal` file. Record the commit that made it.
- [ ] **Step 5: `make conform`, then commit** "Check that databases move
  between ports".

### Task 12: Release `core` 0.1

- [ ] **Step 1: Time it.** Run `rastrillo-conform run` on the Go probe
  three times. Expected: under 60 seconds, every rule passing, the same
  result each time. Then run it 20 times with `--json` and fix any check
  that ever differs.
- [ ] **Step 2: Write the README and CHANGELOG** in the spec repo: what it
  is, how to build a probe, how to run the kit, and how to claim a
  profile. Put them through copy review.
- [ ] **Step 3: Have Astra review the spec repo**, with one extra
  question: "Which rules could only be met by reading Rastrillo's Go
  source?" Fix each one found.
- [ ] **Step 4: Ask Paul to make `rastrillo/spec` public.** Rastrillo is
  public, and its CI cannot depend on a private module. Stop here until he
  says yes.
- [ ] **Step 5: Tag the kit v0.1.0**, with `core` 0.1 in `rules/core.md`.
- [ ] **Step 6: In `rastrillo/rastrillo`,** pin the kit with a `tool` line
  in `conformance/probe/go.mod`, make `make conform` use it, add `conform`
  to `SUITE`, and raise the `@N` of `.amadan/ci.d/50-suite@N` by one.
  `amadan_ci_test.go` checks the two agree. Run `make mirror-check` first.
- [ ] **Step 7: Land both**, run `make mirror`, and update the
  discussion of Go bugs with everything found.

### Task 13: The Blood gates

This needs only the toolchain, so it can run beside any task above. It is
a throwaway spike in `~/.cache/blood-gates`, removed at the end, and needs
no tests or review.

Set `BLOOD_CC`, `BLOOD_MUSL_SYSROOT` and `PATH` as the bakeoff's
`scripts/env.sh` does. Read that worktree, and change nothing in it.

- [ ] **Step 1: Gate 2, the database.** A Blood program using `bsqlite`
  writes rows in WAL mode and prints each id after its commit. A Go
  program using `modernc.org/sqlite` reads throughout.
  - 200 rounds of SIGKILL at a random time: no printed id is ever missing,
    and `integrity_check` is always `ok`.
  - A read transaction held open for 5 seconds sees one snapshot, and the
    writer keeps going.
  - The Go program holds `BEGIN IMMEDIATE` for 2 seconds: the Blood write
    waits and succeeds.
  - Go writes a row while Blood is running, and Blood reads it.
- [ ] **Step 2: Gate 3, activation.** A server takes its listener from
  file descriptor 3, and one from a unix socket. At SIGTERM, a request
  that takes 1.5 seconds finishes and new connections are refused.
- [ ] **Step 3: Gate 4, crashes.** A request handler that traps (an index
  out of range) while another request is in flight. Record whether the
  process survives. If not, record what isolates it: a task, a thread or a
  child process.
- [ ] **Step 4: Look for what `core` needs and the bakeoff did not:**
  multipart parsing, a request with several cookies, and `bsqlite`'s
  foreign keys, recursive CTEs and `ALTER TABLE ADD COLUMN`.
- [ ] **Step 5: Post the results** to a discussion on this branch, each
  gate as pass or fail with the program and its output. Remove the scratch
  directory.
- [ ] **Step 6: If all pass, write the Blood port's plan. If one fails,
  stop and ask Paul**, with the choices and a recommendation.

---

## Order

Tasks 1 to 4 run in order. Then 5 and 6. Tasks 7 to 10 each need the one
before, because they share the probe and the helpers. Then 11 and 12. Task
13 can start at once.
