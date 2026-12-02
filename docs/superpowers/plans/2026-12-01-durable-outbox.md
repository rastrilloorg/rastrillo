# Durable outbox: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a framework `outbox` package: work enqueued in the app's own
transaction, sent after commit, retried with backoff, recoverable after
a crash, and woken on a hibernating instance through `Options.NextDue`
and the platform's next-due push.

**Architecture:** one framework-owned table, `rastrillo_outbox`, shipped
as `outbox.Schema` like `apitoken.Schema`. Typed kinds registered at
boot; `Enqueue` writes through the caller's `*gorm.DB` transaction; a
drainer on the app's `background.Group` claims due rows with a lease,
sends outside any transaction and records the result. `Serve` gains a
pusher that reports `Options.NextDue` to the platform. Three `op`
operations give list, retry and cancel through the API and MCP.

**Tech Stack:** Go 1.26, `database/sql` + GORM over `gormlite`
(modernc SQLite), rastrillo `migrate`, `background`, `op`, `mail`,
`carlos`.

**Spec:** `docs/superpowers/specs/2026-12-01-durable-outbox-design.md`
(approved by Paul 2026-12-01, D1 to D14). Platform side:
carlos/platform branch `instance-next-due-push`,
`docs/superpowers/specs/2026-12-01-instance-next-due-push-design.md`,
section "Rastrillo client side". Read both before starting.

## Global Constraints

- Branch `durable-outbox`, worktree
  `/home/paulca/amadan.net/rastrillo/rastrillo-durable-outbox`. Follow
  AGENTS.md and the amadan skill: atomic commits, never merge, tag or
  release. Run git with the Bash sandbox off.
- Commit subjects under 80 characters, a blank line, then the body;
  end with the Co-Authored-By line the session gives you.
- `skill/code.md` conventions (Go naming, 80 columns, why-only
  comments); `rastrillo budget code` clean for touched files; every
  exported symbol documented (the docsite check); the package's
  reference page in `docs/site/reference/` updated in the same task
  that changes its API; one CHANGELOG entry under the unreleased
  heading, grown by each task.
- Local tests are targeted (`go test ./outbox/ -run TestX`). If `go`
  complains about go.sum in a scratch-module package, prefix
  `GOFLAGS=-mod=mod`. Full suites run on the CI fleet, not locally.
- Scratch files go in one `mktemp -d` directory you create; remove only
  that directory, by its exact path.
- Values fixed by the spec, verbatim:
  - table `rastrillo_outbox`; `UNIQUE (kind, key)`; partial index on
    `(due_at) WHERE state = 'queued'`;
  - states `queued`, `sending`, `sent`, `failed`, `held`, `cancelled`;
  - default waits 1m, 5m, 30m, 2h, 8h; default `MaxAttempts` = number
    of waits + 1; default `Timeout` 1 minute; default `Uncertain` is
    `Hold`;
  - the awake safety pass runs every minute;
  - `sent` and `cancelled` rows deleted 30 days after `finished_at`;
    `failed` and `held` kept;
  - declaration: `migrate.Personal`, owner `migrate.Subject("owner")`,
    `EraseRow`, `NotAudited: "delivery bookkeeping; the change that
    enqueued it is audited"`, `Export: false`.
- Times are stored as INTEGER Unix seconds (`due_at`, `lease_until`,
  `created_at`, `finished_at`).
- Two refinements of the spec, decided here:
  - SMTP: an error from `QUIT` after the message's final `250` is not an
    error (the relay has accepted it); only a failure of the DATA close
    is `ErrMaybeSent`. Retrying or holding a message the relay already
    accepted would be wrong either way.
  - The mail preset's payload is `outbox.Message{To, Subject, Body}`
    (the `mail` package has no message type; `Sender.Send` takes three
    strings).

## Review Focus

1. **`Send` panics.** Expect the drainer and the process to survive; the
   item is treated as `Uncertain` (it may have gone), so `Hold` kinds
   hold it. Pinned in Task 3 (`TestSendPanicIsUncertain`).
2. **`Send` ignores its context and outlives the lease.** Expect the same
   process never to recover (and so resend) an item it is still sending.
   Pinned in Task 3 (`TestOwnInFlightLeaseNotRecovered`).
3. **A stored payload no longer decodes** (the kind's type changed
   shape). Expect `failed` with a message naming the kind and the decode
   error, no retry loop, no panic. Pinned in Task 3
   (`TestUndecodablePayloadFails`).
4. **Bad enqueue input:** empty key, key over 200 bytes, a payload that
   cannot be JSON-encoded, `At` more than `carlos.MaxAhead` ahead.
   Expect an error from `Enqueue` and no row. Pinned in Task 2
   (`TestEnqueueRefusesBadInput`).
5. **A backlog after a long sleep** (hundreds of due rows). Expect every
   row sent across consecutive batches in one pass, oldest `due_at`
   first, with no transaction held open across a send. Pinned in Task 3
   (`TestBacklogDrainsInBatches`).

---

### Task 1: the table and its declaration

**Files:**
- Create: `outbox/migrations/0001_init.sql`, `outbox/schema.go`,
  `outbox/declare.go`, `outbox/schema_test.go`,
  `docs/site/reference/outbox.md` (stub: package line and `Schema`)

**Interfaces:**
- Produces: `var Schema *migrate.Set` (namespace `outbox`), built as
  `declare(migrate.MustFromFS(migrationFS, "outbox"))`, exactly as
  `apitoken/schema.go`.

- [ ] **Step 1: Write the failing tests** in `outbox/schema_test.go`:
  - `TestSchemaPassesAuditCheck`: `audit.CheckSchema(t, Schema)`.
  - `TestSchemaShape`: replay `Schema` with `migrate.Replay`, read it
    with `migrate.Read`; assert table `rastrillo_outbox` has columns
    `id, kind, key, owner, payload, state, attempts, due_at,
    lease_until, last_error, created_at, finished_at`; a unique index
    over `(kind, key)`; and a partial index whose SQL contains
    `WHERE state = 'queued'`.
  - `TestDeclaration`: `Schema.Declarations()` has one entry, `Name ==
    "rastrillo_outbox"`, `Kind == migrate.Personal`, `Erase ==
    migrate.EraseRow`, `Export == false`, `NotAudited` equal to the
    Global Constraints string.
- [ ] **Step 2: Run** `go test ./outbox/ -run 'TestSchema|TestDeclaration'`.
  Expected: FAIL (package does not exist).
- [ ] **Step 3: Write the migration and declaration.** `id INTEGER
  PRIMARY KEY`, `kind TEXT NOT NULL`, `key TEXT NOT NULL`, `owner TEXT`
  (nullable), `payload TEXT NOT NULL`, `state TEXT NOT NULL CHECK
  (state IN (…six states…))`, `attempts INTEGER NOT NULL DEFAULT 0`,
  `due_at INTEGER NOT NULL`, `lease_until INTEGER`, `last_error TEXT`,
  `created_at INTEGER NOT NULL`, `finished_at INTEGER`. Field
  declarations as `apitoken/declare.go` does for its personal columns.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: the rastrillo_outbox table and its
  declaration`).

### Task 2: kinds and enqueueing

**Files:**
- Create: `outbox/outbox.go` (package doc, `Box`, `Config`, `New`),
  `outbox/kind.go` (`Kind`, `Queue`, `Register`, `Policy`, `Waits`,
  `Forever`), `outbox/enqueue.go` (`Enqueue`, `Option`, `Owner`, `At`,
  `Transaction`), `outbox/enqueue_test.go`,
  `outbox/outbox_test.go` (shared helpers: a `dbtest.FromSet(Schema)`
  template opened through `db.Open`, a fake clock)
- Modify: `docs/site/reference/outbox.md`

**Interfaces:**
- Consumes: `Schema` (Task 1).
- Produces:
  - `type Config struct { Now func() time.Time; Logger *slog.Logger;
    Background *background.Group }` (nil `Now` is `time.Now`, nil
    `Logger` is `slog.Default()`; `Background` is required by `Start`,
    Task 4).
  - `func New(database *db.DB, cfg Config) (*Box, error)`: errors if
    `rastrillo_outbox` is missing (the app forgot to merge `Schema`).
  - `type Policy int` with `const ( Hold Policy = iota + 1; Resend )`.
  - `const Forever = -1` (for `MaxAttempts`).
  - `func Waits(d ...time.Duration) []time.Duration`.
  - `type Kind[T any] struct { Name string; Send func(context.Context,
    Item[T]) error; Uncertain Policy; Backoff []time.Duration;
    MaxAttempts int; Timeout time.Duration }`.
  - `type Item[T any] struct { ID int64; Key, Owner string; Attempt
    int; Payload T }` (`Attempt` is 1 on the first send).
  - `type Queue[T any] struct{…}`;
    `func Register[T any](box *Box, kind Kind[T]) *Queue[T]`: panics,
    as `op.Define` does, on an empty or duplicate `Name`, a name not
    matching `^[a-z][a-z0-9_-]{0,63}$`, or a nil `Send`. Fills the
    defaults from Global Constraints.
  - `func (q *Queue[T]) Enqueue(tx *gorm.DB, key string, payload T,
    options ...Option) (created bool, err error)`.
  - `type Option func(*enqueueOptions)`; `func Owner(subject string)
    Option`; `func At(t time.Time) Option`.
  - `func (b *Box) Transaction(ctx context.Context, fn func(tx
    *gorm.DB) error) error`: `database.G.WithContext(ctx).Transaction`,
    then `b.Kick()` after a successful commit when `fn` enqueued
    anything (track it on the tx with `InstanceSet`/`InstanceGet`, or
    kick unconditionally if that proves unreliable; a spare kick costs
    one indexed query). `Kick` is a no-op until Task 4 gives it a body.

- [ ] **Step 1: Write the failing tests** in `outbox/enqueue_test.go`:
  - `TestEnqueueWritesQueuedRow`: register kind `"receipt"` with
    payload `struct{ OrderID int }`; `Enqueue` in `box.Transaction` with
    `Owner("u1")`; assert one row with `state = 'queued'`, `attempts =
    0`, `owner = 'u1'`, `due_at` = fake now, `payload =
    '{"OrderID":7}'`, `created == true`.
  - `TestEnqueueSameKeyIsNoOp`: a second `Enqueue` of the same key
    returns `created == false`, `err == nil`, still one row with the
    first payload.
  - `TestEnqueueRolledBackLeavesNoRow`: `fn` enqueues then returns an
    error; zero rows.
  - `TestEnqueueAtSetsDue`: `At(now + 2h)` stores `due_at = now + 7200`.
  - `TestEnqueueRefusesBadInput` (Review Focus 4): empty key; a
    201-byte key; payload `struct{ C chan int }`; `At(now +
    carlos.MaxAhead + time.Hour)`; each returns a non-nil error and
    leaves zero rows.
  - `TestRegisterPanics`: duplicate name, `"Bad Name"`, nil `Send`; each
    panics.
  - `TestRegisterDefaults`: a zero `Kind` gets waits 1m, 5m, 30m, 2h,
    8h, `MaxAttempts` 6, `Timeout` 1m, `Uncertain` `Hold`.
  - `TestNewRefusesMissingTable`: `New` on a database without `Schema`
    returns an error naming `rastrillo_outbox`.
- [ ] **Step 2: Run** `go test ./outbox/ -run 'TestEnqueue|TestRegister|TestNew'`.
  Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the files above. `Enqueue` is one `INSERT
  … ON CONFLICT (kind, key) DO NOTHING` through `tx.Exec`; `created`
  is `RowsAffected == 1`. Key limit 200 bytes.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: register kinds and enqueue in the
  caller's transaction`).

### Task 3: one drain pass

**Files:**
- Create: `outbox/drain.go` (the pass), `outbox/outcome.go`
  (`Permanent`, `Uncertain`, `RetryAfter`, `Pause`, `Skip`),
  `outbox/drain_test.go`
- Modify: `docs/site/reference/outbox.md`

**Interfaces:**
- Consumes: Task 2's `Box`, `Kind`, `Queue`, `Item`.
- Produces:
  - `func (b *Box) Drain(ctx context.Context) error`: one synchronous
    pass, for app tests and for Task 4's wakes.
  - `func Permanent(err error) error`, `func Uncertain(err error)
    error`, `func RetryAfter(d time.Duration, err error) error`, `func
    Pause(d time.Duration, err error) error`, `func Skip(reason string)
    error`: each wraps so `errors.Is(result, err)` still holds.

A pass, in order (spec "Draining"):
1. Recover expired leases (`state = 'sending' AND lease_until <= now`)
   for registered kinds, skipping IDs this process is still sending
   (an in-memory set). `Resend` kinds: back to `queued`, `due_at` =
   now + the backoff step for `attempts`, or `failed` if `attempts`
   has reached `MaxAttempts`. `Hold` kinds: `held`, `finished_at` set,
   `last_error` "outcome unknown: lease expired".
2. Loop: claim up to 50 due rows of registered kinds, oldest `due_at`
   first, with one `UPDATE … SET state = 'sending', lease_until = now +
   Timeout + 30s, attempts = attempts + 1 WHERE id IN (SELECT …)
   RETURNING …`; send each outside any transaction under
   `context.WithTimeout(ctx, Timeout)`; record each result in its own
   write; stop when a claim returns no rows. Skip kinds under an active
   pause.
3. Decode failure of a claimed payload is `failed`, `last_error`
   `"<kind>: payload does not decode: <err>"`.
4. A panic in `Send` is recovered and treated as `Uncertain`.
5. Log, once per process per kind name, rows of unregistered kinds.

Outcomes (spec table, verbatim): `nil` → `sent`; plain error →
`queued` at the next backoff step, or `failed` once attempts reach
`MaxAttempts` (never for `Forever`; past the last wait, repeat the
last wait); `Permanent` → `failed`; `Uncertain` → the kind's policy;
`RetryAfter(d)` → `queued`, `due_at = now + d`; `Pause(d)` → `queued`
at the next backoff step, and no row of this kind is claimed until
`now + d`; `Skip(reason)` → `cancelled`, `last_error = reason`.
`last_error` is truncated to 1000 bytes. Terminal states set
`finished_at` and clear `lease_until`.

- [ ] **Step 1: Write the failing tests** in `outbox/drain_test.go`
  (fake clock, fake `Send` that records calls and returns a scripted
  result):
  - `TestDrainSends`: queued row → `Send` called once with `Attempt ==
    1` and the decoded payload; row `sent`, `finished_at` = now.
  - `TestDrainSkipsNotDue`: `At(now + 1h)` row is not sent.
  - `TestTemporaryErrorBacksOff`: plain error → `queued`, `attempts ==
    1`, `due_at == now + 60`; advance and fail through the waits; on
    attempt 6 the row is `failed`.
  - `TestForeverNeverFails`: `MaxAttempts: Forever`, 10 failures, still
    `queued`, `due_at` step is the last wait (8h).
  - `TestPermanentFails`, `TestSkipCancels` (reason in `last_error`),
    `TestRetryAfter` (`due_at == now + 90` for `RetryAfter(90s, …)`).
  - `TestUncertainHoldAndResend`: `Uncertain(err)` → `held` for a
    `Hold` kind; `queued` with backoff for a `Resend` kind.
  - `TestPausePausesKind`: first item returns `Pause(10m, …)`; a second
    due item of the same kind is not sent this pass nor before now +
    10m; an item of another kind is sent.
  - `TestExpiredLeaseRecovery`: a row left `sending` with `lease_until`
    in the past (written directly) → `held` for `Hold`, `queued` for
    `Resend`.
  - `TestOwnInFlightLeaseNotRecovered` (Review Focus 2): a `Send` that
    blocks past its lease; a concurrent `Drain` does not recover or
    resend it; `Send` was called once.
  - `TestUnregisteredKindUntouched`: a `queued` row of kind `"gone"`
    stays `queued` with `attempts == 0`.
  - `TestSendPanicIsUncertain` (Review Focus 1): `Send` panics; `Drain`
    returns; row `held`.
  - `TestUndecodablePayloadFails` (Review Focus 3): row with payload
    `'{"OrderID":"x"}'` for an `int` field → `failed`, `last_error`
    contains `receipt` and `payload does not decode`; `Send` not called.
  - `TestBacklogDrainsInBatches` (Review Focus 5): 120 due rows with
    distinct `due_at`; one `Drain` sends all 120 in `due_at` order.
  - `TestConcurrentDrainsSendOnce`: two `Drain` calls in parallel goroutines
    over 50 rows; every row's `Send` count is 1. Then the same with two
    `Box` values from two `db.Open` handles on one file (two processes'
    worth of claims).
- [ ] **Step 2: Run** `go test ./outbox/ -run 'TestDrain|TestTemporary|TestForever|TestPermanent|TestSkip|TestRetryAfter|TestUncertain|TestPause|TestExpired|TestOwn|TestUnregistered|TestSendPanic|TestUndecodable|TestBacklog|TestConcurrent'`.
  Expected: FAIL.
- [ ] **Step 3: Implement** `drain.go` and `outcome.go` as described.
- [ ] **Step 4: Run** the same command, then once with `-race`.
  Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: a drain pass with leases, backoff and
  outcomes`).

### Task 4: waking, next due, retention

**Files:**
- Create: `outbox/wake.go`, `outbox/wake_test.go`,
  `outbox/retention.go`, `outbox/retention_test.go`
- Modify: `outbox/enqueue.go` (`Kick` body), `docs/site/reference/outbox.md`

**Interfaces:**
- Consumes: `Drain` (Task 3).
- Produces:
  - `func (b *Box) Start(ctx context.Context) error`: errors if
    `Config.Background` is nil; runs one pass now (the boot and
    hibernation-wake pass), then on `Config.Background`: a
    `Loop(ctx, time.Minute, pass)` and a single-flight runner that
    executes kicked passes (a kick during a pass runs one more pass, as
    Tito Go's `running`/`kicked` pair).
  - `func (b *Box) Kick()`: never blocks.
  - After each pass, arm one `Background.After` timer for the earliest
    future `due_at` or pause end, replacing the previous one.
  - `func (b *Box) NextDue() time.Time`: the earliest of `min(due_at)`
    over `queued` rows of registered kinds, `min(lease_until)` over
    `sending` rows, and any active pause end; zero when there is none.
  - `func (b *Box) Changed() <-chan struct{}`: capacity 1; a pass sends
    without blocking when `NextDue` differs from the value after the
    previous pass.
  - Retention: each minute pass deletes at most 500 `sent` or
    `cancelled` rows with `finished_at <= now - 30 days`.
  - On `Background.Stop`, a pass finishes the item it is sending and
    claims nothing more (check `ctx` and the group's `Done` between
    items).

- [ ] **Step 1: Write the failing tests:**
  - `TestStartRunsBootPass`: a row queued before `Start` is sent by the
    time `Start` returns.
  - `TestKickAfterCommitSends`: after `Start`, `box.Transaction` that
    enqueues → sent without advancing the fake clock (wait on the fake
    `Send` with a 2s test timeout).
  - `TestTimerFiresForFutureDue`: `At(now + 3s)` with a real clock and a
    short test; sent within 5s with no kick.
  - `TestNextDue`: zero on an empty table; then a queued row at +2h, a
    `sending` row with `lease_until` +5m, and an active 1m pause; result
    is now + 1m; rows of unregistered kinds ignored.
  - `TestChangedSignals`: a pass that changes `NextDue` makes `Changed()`
    readable; a pass that does not leaves it empty.
  - `TestRestartDelivers`: enqueue and commit, `Background.Stop`, close
    the database; reopen the same file, new `Box`, `Start` → sent once.
  - `TestStopFinishesCurrentItem`: `Send` blocks until released; call
    `Background.Stop` in a goroutine, release; that row is `sent`, the
    next queued row is still `queued`, and `Stop` has returned.
  - `TestRetentionDeletesOldFinished` (in `retention_test.go`): `sent`
    and `cancelled` rows at 31 days deleted; at 29 days kept; `failed`
    and `held` at 400 days kept; at most 500 deleted per pass.
- [ ] **Step 2: Run** `go test ./outbox/ -run 'TestStart|TestKick|TestTimer|TestNextDue|TestChanged|TestRestart|TestStop|TestRetention'`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command, then with `-race`. Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: wake on commit, timer, minute pass
  and boot; NextDue`).

### Task 5: list, retry and cancel operations

**Files:**
- Create: `outbox/operations.go`, `outbox/operations_test.go`
- Modify: `docs/site/reference/outbox.md`

**Interfaces:**
- Consumes: the table and `Drain` internals (a one-item send).
- Produces: `func (b *Box) Operations(authorize func(context.Context,
  rastrillo.Actor) error) []op.Descriptor`, panicking on a nil
  `authorize` (the outbox holds personal data from every user; there
  is no safe default). Built with `op.Define`; each `run` calls
  `authorize(ctx, rc.Actor)` first and returns its error as is:
  - `outbox.list`: `Access: rastrillo.Read`, `InQuery: true`, not
    scoped. Input: optional `State`, optional `Kind`, a cursor
    (`op.EncodeCursor`/`DecodeCursor` over `created_at, id`), page size
    50. Output: items with `ID, Kind, Key, Owner, State, Attempts,
    DueAt, LastError, CreatedAt, FinishedAt, Handled bool` (`Handled`
    false for kinds this process did not register). Default order: held
    and failed first, then by `created_at` descending. Payloads are
    not returned.
  - `outbox.retry`: `Access: rastrillo.Write`. Input `ID`. Only `held`
    or `failed` rows; an unknown ID is `op.NotFound{}`, any other state
    `op.Conflict{Message: "only held or failed items can be retried"}`.
    Sends the item once now, synchronously, under the kind's `Timeout`;
    any non-nil outcome other than `Skip` puts it back in `failed`
    (temporary or permanent) or `held` (uncertain) with no backoff.
    Output: the row's new state.
  - `outbox.cancel`: `Access: rastrillo.Write`, `Destructive: true`,
    `Idempotent: true`. Input `ID`. `queued`, `held` or `failed` →
    `cancelled`; `sending` or `sent` is `op.Conflict`; already
    `cancelled` returns it as is; unknown ID is `op.NotFound{}`.

- [ ] **Step 1: Write the failing tests:**
  - `TestOperationsNeedAuthorize`: `Operations(nil)` panics.
  - `TestOperationsRefusedByAuthorize`: an `authorize` returning
    `op.Forbidden{…}` makes each operation return that refusal and
    change nothing.
  - `TestListOrdersHeldAndFailedFirst`, `TestListMarksUnhandled`,
    `TestListOmitsPayload` (the encoded result has no `payload` field).
  - `TestRetrySendsOnce`: a `failed` row with `attempts == 6`; `Send`
    succeeds → `sent`, `attempts == 7`.
  - `TestRetryFailureNoBackoff`: `Send` returns a plain error → `failed`
    immediately, `due_at` unchanged; returns `Uncertain` → `held`.
  - `TestRetryRefusesQueued`, `TestCancelRefusesSending`,
    `TestCancelHeld`.
  - `TestOperationsThroughDoors`: the three descriptors pass
    `op.CheckFlags`; `api.Operations(descs...)` yields three routes; an
    `mcp.New(cfg, descs...)` lists tools `outbox_list`, `outbox_retry`,
    `outbox_cancel` (follow `mcp`'s own tests for the config a test
    needs).
- [ ] **Step 2: Run** `go test ./outbox/ -run 'TestOperations|TestList|TestRetry|TestCancel'`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: list, retry and cancel through the
  API and MCP`).

### Task 6: `mail.ErrMaybeSent`

**Files:**
- Modify: `mail/submit.go` (`post`), `mail/mail.go` (`deliver`, the
  sentinel), `mail/submit_test.go`, `mail/mail_test.go`,
  `docs/site/reference/mail.md`

**Interfaces:**
- Produces: `var ErrMaybeSent = errors.New(…)` in `mail`, wrapped
  (`fmt.Errorf("…: %w: %w", ErrMaybeSent, err)`) so both the sentinel
  and the cause match `errors.Is`.

Rules:
- Submit transport: wrap in `ErrMaybeSent` any `client.Do` error that
  happens after the request was fully written (use
  `httptrace.ClientTrace.WroteRequest` with a nil `Err`), and any error
  reading the answer of a `200`. Dial errors and errors before the
  request is written stay as today. `ErrUnconfirmed` stays as it is.
- SMTP transport: an error from `w.Close()` (the end of DATA) is
  `ErrMaybeSent`; an error from `c.Quit()` after `w.Close()` succeeded
  is ignored (the relay answered `250`; see Global Constraints).
  Everything earlier stays as today.

- [ ] **Step 1: Write the failing tests:**
  - `TestSubmitDropAfterWriteMaybeSent`: a unix-socket server that reads
    the whole request and closes the connection without answering;
    `Send` returns an error with `errors.Is(err, ErrMaybeSent)`.
  - `TestSubmitDialFailureNotMaybeSent`: socket path that does not
    exist; error is not `ErrMaybeSent`.
  - `TestSMTPDataCloseFailureMaybeSent`: a fake SMTP server that drops
    the connection after receiving the terminating `.`; error is
    `ErrMaybeSent`.
  - `TestSMTPQuitFailureIsSent`: server answers `250` to the `.` then
    drops on `QUIT`; `Send` returns nil.
  - `TestSMTPRcptRefusalNotMaybeSent`: `550` to `RCPT`; not
    `ErrMaybeSent`.
- [ ] **Step 2: Run** `go test ./mail/ -run 'MaybeSent|QuitFailure|RcptRefusal'`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command, then `go test ./mail/`.
  Expected: PASS.
- [ ] **Step 5: Commit** (`mail: say when a failed send may have gone`).

### Task 7: the mail preset

**Files:**
- Create: `outbox/mail.go`, `outbox/mail_test.go`
- Modify: `docs/site/reference/outbox.md`

**Interfaces:**
- Consumes: `Register`, the outcome wrappers (Tasks 2, 3),
  `mail.ErrMaybeSent` (Task 6).
- Produces: `type Message struct { To, Subject, Body string }`;
  `func Mail(box *Box, sender mail.Sender) *Queue[Message]`, registering
  kind `"mail"` with the default policy (`Hold`, default waits).

Mapping (spec "Mail"): `SubmitError.Code` `RATE` → `RetryAfter(1m)`;
`CAP_REACHED`, `PAUSED`, `MAILER_UNAVAILABLE` → `Pause(15m)`;
`REJECTED`, `FROM_NOT_ALLOWED`, `BAD_REQUEST` → `Permanent`;
`ErrUnconfirmed` or `ErrMaybeSent` → `Uncertain`; any other
`SubmitError` or error → returned as is (temporary). A `Sender` whose
`Delivers()` is false (the `Logged` fallback) still "sends", so dev
works.

- [ ] **Step 1: Write the failing test** `TestMailMapsEveryOutcome`: a
  table over a fake `mail.Sender` returning each code and sentinel
  above, plus nil and a plain error; after one `Drain`, assert the row
  state and `due_at` for each (`RATE` → `queued`, now + 60;
  `CAP_REACHED` → `queued` and kind paused 15m; `REJECTED` → `failed`;
  `ErrMaybeSent` → `held`; nil → `sent`). Every `Code*` constant in
  `mail/submit.go` appears in the table, so a new code fails the test
  until it is mapped.
- [ ] **Step 2: Run** `go test ./outbox/ -run TestMail`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`outbox: a ready mail kind`).

### Task 8: `carlos.PushNextDue`

**Files:**
- Create: `carlos/nextdue.go`, `carlos/nextdue_test.go`
- Modify: `docs/site/reference/carlos.md`

**Interfaces:**
- Produces: `func PushNextDue(ctx context.Context, t time.Time) error`
  and `var ErrNoNextDuePush = errors.New(…)` (the platform answered
  404: it predates the verb).

Contract (platform spec, "Rastrillo client side"): `PUT
http://carlos/next-due`, body `{"due": <unix seconds>}`, `0` for the
zero time, bearer `$CARLOS_ADMIN_TOKEN`, over `$CARLOS_CONTROL_SOCKET`.
Its own request function: `do()` is schedule-specific (path and status
mapping). `ErrNotOnCarlos` with no socket; `ErrUnauthorized` on 401;
`ErrNoNextDuePush` on 404; `StatusError` otherwise. A time more than
`MaxAhead` ahead is refused before dialling. Same default timeout as
`do`.

- [ ] **Step 1: Write the failing tests** (follow `carlos/schedule_test.go`'s
  fake socket):
  - `TestPushNextDueSends`: method `PUT`, path `/next-due`, bearer,
    body `{"due":1767225600}` for that instant.
  - `TestPushNextDueZero`: zero time sends `{"due":0}`.
  - `TestPushNextDueTooFar`: `now + MaxAhead + 1h` errors with no
    connection made.
  - `TestPushNextDueStatuses`: 401 → `ErrUnauthorized`, 404 →
    `ErrNoNextDuePush`, 500 → `*StatusError` with `Status == 500`.
  - `TestPushNextDueOffCarlos`: no socket env → `ErrNotOnCarlos`.
- [ ] **Step 2: Run** `go test ./carlos/ -run TestPushNextDue`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`carlos: push the instance's next due time`).

### Task 9: `EarliestDue` and the pusher in `Serve`

**Files:**
- Create: `nextdue.go` (root package: `EarliestDue`, the pusher),
  `nextdue_test.go`
- Modify: `serve.go` (`Options.NextDueChanged`, start and stop the
  pusher), `docs/site/reference/rastrillo.md`

**Interfaces:**
- Consumes: `carlos.PushNextDue`, `carlos.ErrNoNextDuePush` (Task 8);
  any `<-chan struct{}` (the outbox's `Changed()`, Task 4).
- Produces:
  - `func EarliestDue(dues ...func() time.Time) func() time.Time`: the
    earliest non-zero answer, zero if all are zero.
  - `Options.NextDueChanged <-chan struct{}`: documented beside
    `NextDue`; "signal that NextDue's answer may have changed; Serve
    then pushes it to the platform".

Pusher rules (platform spec): starts in `Serve` only when `carlos.Running()`
and `Options.NextDueChanged` is set; `Handler` refuses
`NextDueChanged` without `NextDue`. One goroutine: push `NextDue()` once
at start, then on each signal; skip a value equal to the last pushed
one; at most one push in flight, the latest pending value wins; stop for
good on `ErrNoNextDuePush`; log other errors and try again on the next
signal. At shutdown, one final push with a 2-second timeout before the
database closes. Run it on `Options.Background` when set, else on a
`background.Group` `Serve` owns and stops.

- [ ] **Step 1: Write the failing tests:**
  - `TestEarliestDue`: zero, one and three functions; zeros ignored.
  - `TestHandlerRefusesChangedWithoutNextDue`.
  - `TestPusherPushesOnSignal`: inject the push function (an unexported
    seam, as `defaultTimeout` is a var in `carlos`); signal three times
    with values A, A, B; pushes are `[A, B]` after the start push of A
    (i.e. A once, B once).
  - `TestPusherStopsOn404`: the push returns `ErrNoNextDuePush`; later
    signals push nothing.
  - `TestPusherNotStartedOffCarlos`: `CARLOS_CONTROL_SOCKET` unset; no
    pushes.
- [ ] **Step 2: Run** `go test . -run 'TestEarliestDue|TestHandlerRefusesChanged|TestPusher'`.
  Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** (`rastrillo: push NextDue to the platform when
  it changes`).

### Task 10: guide, skill and changelog

**Files:**
- Create: `docs/site/outbox.md`
- Modify: `docs/site/nav.json`, `docs/site/jobs.md` and
  `docs/site/reference/background.md` (one line each pointing to the
  outbox for work that must survive a restart), `skill/background.md`
  (a short recipe), `SKILL.md` (only if its routing table needs the
  word "outbox" to route there; stay within `skillCoreBudget`),
  `CHANGELOG.md`

Content the guide must carry (copy follows `humane-docs`; it is
user-facing, so it goes through the copy-review gate before commit):
- When to use the outbox and when `jobs`/`background` are enough.
- The wiring: merge `outbox.Schema`; `outbox.New`; `Register` or
  `outbox.Mail`; `Enqueue` inside `box.Transaction`; `box.Start`;
  `options.NextDue = box.NextDue` (or `rastrillo.EarliestDue(…)`) and
  `options.NextDueChanged = box.Changed()`; mount
  `box.Operations(authorize)` beside the app's own descriptors.
- Choosing `Hold` or `Resend`, and why `Hold` is the default.
- Passing `outbox.Owner` for payloads with personal data (erasure will
  find them).
- What is guaranteed while hibernating, and the drain-time case that
  waits for the next request (delayed, never lost).
- Overlap swaps: payload compatibility across versions is the app's.

- [ ] **Step 1: Write the guide, the recipe and the CHANGELOG entry.**
- [ ] **Step 2: Copy review** of the guide and the recipe (the
  `copy-review` skill, or Luna per the repo's practice for agent-run
  work); apply the edits verbatim.
- [ ] **Step 3: Run** `go test . -run 'Skill|Docsite'` and
  `go test ./internal/docsite/`. Expected: PASS (skill budget,
  documented symbols, nav).
- [ ] **Step 4: Commit** (`docs: the outbox guide and skill recipe`).

---

## After the last task

Push the branch, update its description, and let CI run the full gate
on the fleet (`ci requires browser node`; one branch at a time). The
branch then goes to Paul for review and landing; nothing here merges.
