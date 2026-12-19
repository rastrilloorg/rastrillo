# Durable outbox

Status: approved by Paul, 2026-12-01, with decisions D1 to D14 as written.
Depends on the platform's instance next-due push for its failed-probe
guarantee only; it ships without it.

## Why

A comparison with Laravel Rust (laravel.com/rust) showed Rastrillo has
no durable background work: `jobs` and `background` live in memory, and
a restart, deploy or hibernation loses anything in flight. The comparison
raised it; the reason to build it is that our apps keep hand-rolling the
same thing. Six apps built on Rastrillo carry their own outbox table:

| App | What it carries | Where |
| --- | --- | --- |
| Tito Go | email, webhooks, billing reports, scheduled messages | `internal/instance/outbox*.go`, `webhooks_deliver.go`, `billing_outbox.go` |
| Patrix | notification and billing email | `internal/patrix/emailjob/` |
| Correomona | mailing-list campaigns | `internal/correomona/{queue,tick,wake}.go` |
| Leaveportal | calendar writes, email | `internal/leaveportal/delivery/outbox.go` |
| Equipo | APNs push | `push/sender.go`, `migrations/0096_push.sql` |
| Comercio | stuck-order recovery sweep | `internal/shopapp/sweep.go` |

Apps without one lose work: Comercio's receipt email and the amadan
hub's invite email are sent in the request and never retried on failure.

The goal is that the next app, usually written by an agent, gets this
from the framework in a few lines instead of writing a seventh version.

## Goals

- Work recorded in the same SQLite transaction as the change that caused
  it, so either both happen or neither does.
- Delivered after commit, retried with backoff, and never lost to a
  restart, a deploy or hibernation.
- A sleeping instance wakes when work comes due, without a client
  request and without keeping it awake in between.
- Each kind of work chooses what happens when a send's outcome is
  unknown: send again, or hold it for a person.
- A person or an agent can see held and failed work, retry it or cancel
  it, through the same API and MCP doors as every other operation.
- The table declares its personal data like every other framework table.

## Non-goals

- Durable workflows (multi-step functions that resume). The eventlog and
  idempotent handlers cover that ground.
- Redis, SQS or any store other than the app's own SQLite database.
- Work shared across instances. Each instance has its own database and
  its own outbox.
- Ordering. Items are delivered roughly by due time; nothing is FIFO per
  key or per kind.
- Recurring schedules. `carlos schedule` already does that.
- Moving existing apps. Patrix, Correomona and Leaveportal could adopt it
  later; Tito Go probably keeps its own, because its `emails` table is
  also the organizer's recipients list and it throttles per sender.
- A page for operators in v1 (see Decisions, D9).

## Anti-goals

These would make it a failure even if it works:

- Sending something twice that a person would notice, when the kind said
  to hold uncertain sends.
- Keeping a hibernating instance awake, or billing idle wakes, to poll
  for work that is not due.
- An API large enough that agents misuse it. Enqueueing work is one call.
- Hiding a failure. Failed and held work stays visible until someone acts.

## Constraints from the code and the platform

- One SQLite database per instance, opened by `db.Open` as a single
  `*gorm.DB` (modernc.org/sqlite, so `UPDATE … RETURNING` is available).
  Usually one process, but not always: an overlap swap starts the new
  generation and health-checks it before the old one stops
  (platform `internal/activator/swap.go`), so two versions of the app,
  with different kinds registered, can drain the same table for a while.
- Framework tables ship as a `Schema *migrate.Set` the app merges into
  its boot schema (`migrate.Merge(eventlog.Schema, apitoken.Schema,
  Schema)`), each table declared with `migrate.Data` (kind, owner,
  erasure treatment, audit exemption). `audit.CheckSchema` enforces it.
- Background goroutines start through a `background.Group` (Go, After,
  Loop), which `Serve` stops before the database closes. Bare `go`
  statements are fenced off by `background.Untracked`.
- Hibernation: when an instance goes to sleep, the platform's activator
  calls `GET /api/next-due` (answered by `Options.NextDue`, guarded by
  `carlos.Tick`), records the time, and wakes the instance when it
  arrives, with no request. Once up, the app's own code does the work.
  Worst-case lateness is about one sweep interval (30 s) plus spawn.
  Two limits of that contract (platform `internal/activator/activator.go`
  around line 5115): the probe runs once, *before* the SIGTERM drain, so
  anything enqueued during the drain is not in the recorded time; and a
  failed probe records "nothing due", so the instance sleeps until the
  next request. Sidecars avoid both by pushing their time over the
  control socket (`POST /v1/next-due`) while alive; instances cannot,
  because the stop path overwrites it with the probe. Unit-backed
  instances are never probed, and do not hibernate.
- `carlos.ScheduleAt` one-shot timers exist but are capped at 1000 per
  host, and Correomona notes that each wake bills an idle window. The
  outbox uses `NextDue`, not timers.
- A background goroutine has no request holding the instance awake. The
  idle window after the last request is what lets a send finish; a send
  cut off by hibernation is a crash mid-send.
- `mail.Sender` is synchronous and already classifies the platform's
  answers (`SubmitError.Code`: `RATE`, `CAP_REACHED`, `PAUSED`,
  `REJECTED`, …; `ErrUnconfirmed` when the outcome is unknown).
- Readability conventions: Go naming, 80 columns, why-only comments.

## Approaches considered

- **A. One table owned by the framework (chosen).** A `rastrillo_outbox`
  table, kinds registered in code with their policy, `Enqueue(tx, …)`
  inside the domain transaction. Matches Patrix, Correomona and
  Leaveportal; one call for agents to learn.
- **B. Framework engine over app-owned tables.** Apps embed the state
  fields in their own model. Needed for Tito Go's recipients table, but
  a larger API with generics and more ways to get it wrong. Can be added
  over A later if an existing app wants to move.
- **C. Built on the eventlog.** Side effects are not events, the
  platform half of the eventlog is designed but not built, and it is far
  more machinery than the problem needs.

## Design

### The table

`rastrillo_outbox`, declared in `outbox.Schema`:

| Column | Meaning |
| --- | --- |
| `id` | integer primary key |
| `kind` | the registered kind's name |
| `key` | the caller's idempotency key; `UNIQUE (kind, key)` |
| `owner` | the subject the work concerns, or null |
| `payload` | JSON, frozen at enqueue |
| `state` | `queued`, `sending`, `sent`, `failed`, `held`, `cancelled` |
| `attempts` | sends started |
| `due_at` | when it may next be sent |
| `lease_until` | while `sending`, when the claim expires |
| `last_error` | the last failure's message, truncated |
| `created_at`, `finished_at` | timestamps |

A partial index on `(due_at) WHERE state = 'queued'` keeps the due query
cheap.

Enqueueing an existing `(kind, key)` is a no-op that reports the
existing row, the way `billing_outbox` uses `INSERT OR IGNORE`. That is
what makes "enqueue in the same transaction as the change" safe to retry.

### Kinds

A kind is registered once at boot with a typed payload and its policy:

```go
receipts := outbox.Register(box, outbox.Kind[Receipt]{
	Name:        "receipt",
	Send:        sendReceipt, // func(ctx, outbox.Item[Receipt]) error
	Uncertain:   outbox.Hold, // or outbox.Resend
	Backoff:     outbox.Waits(time.Minute, 5*time.Minute, 30*time.Minute,
		2*time.Hour, 5*time.Hour),
	MaxAttempts: 6,
	Timeout:     time.Minute,
})
```

Defaults when a field is zero (my calls, from what the apps converged
on): `Uncertain: Hold`, waits of 1m, 5m, 30m, 2h, 8h, `MaxAttempts` of
the waits plus one, `Timeout` 1 minute. `MaxAttempts` of `outbox.Forever`
covers Tito Go's billing case ("an accrual is money and retries
forever").

Registering a name twice, or enqueueing a kind that was never
registered, is a startup or enqueue error, never a silent drop.

A drainer claims only the kinds its own process registered. A row whose
kind this version does not know stays `queued`: during an overlap swap
it belongs to the other generation, and after a kind is removed from the
code it waits for a person. The list operation shows such rows as having
no handler, and a pass logs them once, so they cannot sit unseen.
Payload compatibility between versions is the app's concern, as with any
other table: a kind that changes its payload shape keeps reading the old
one until the old rows are gone.

### Enqueueing

```go
err := receipts.Enqueue(tx, "order-"+id, Receipt{OrderID: id},
	outbox.Owner(subject))            // options: Owner, At(t)
```

`tx` is the `*gorm.DB` of the caller's transaction. `outbox.At(t)` sets
a future due time (Tito Go's scheduled messages, Leaveportal's calendar
writes).

The payload is frozen at enqueue. A kind that must re-check something
just before sending (an unsubscribe, a withdrawn offer, a post no longer
live) reads it in `Send` and returns `outbox.Skip(reason)`, which ends
the item as `cancelled` with the reason recorded.

### Waking after commit

GORM has no after-commit hook, so the outbox offers one:

```go
err := box.Transaction(ctx, func(tx *gorm.DB) error { … })
```

It is `db.Transaction` plus a kick of the drainer once the commit
succeeds, and only if something was enqueued. `Enqueue` inside a plain
`db.Transaction` still works; the item is picked up by the next pass
(see Draining), at most a minute later while the instance is awake.

### Draining

One drainer per box, run through the app's `background.Group`. A pass:

1. Recovers expired leases: each `sending` row whose `lease_until` has
   passed is an outcome nobody knows. `Resend` kinds go back to `queued`
   with their backoff; `Hold` kinds go to `held`.
2. Claims due rows with one `UPDATE … SET state = 'sending',
   lease_until = now + Timeout + margin, attempts = attempts + 1 …
   RETURNING`, a batch at a time.
3. Sends each outside any transaction, under a context bounded by the
   kind's `Timeout`, then records the result in its own short write.

Leases rather than a plain read: a single drainer makes a plain read
safe in principle, but the boot pass, a kick and the sweep can overlap,
two generations overlap during a swap, and Correomona's tests found
exactly that race. The claim is one `UPDATE`, so SQLite's write lock
makes it atomic across processes as well as goroutines.

A pass runs:

- at boot (after migrations), which is also how a hibernation wake gets
  its work done;
- on a kick after a commit;
- on an in-process timer armed for the earliest future `due_at`, re-armed
  after each pass;
- every minute while the instance is awake, as a safety net for missed
  kicks (`background.Loop`).

None of these is a request, so none of them keeps the instance awake.

On shutdown the drainer finishes the item it is sending and stops; the
rest stay `queued`. `Serve`'s existing stop order (Background before the
database closes) covers it.

### What Send returns

| Return | Outcome |
| --- | --- |
| `nil` | `sent` |
| any other error | temporary: `queued` again at the next backoff step, or `failed` once `MaxAttempts` is used |
| `outbox.Permanent(err)` | `failed` now, no retry |
| `outbox.Uncertain(err)` | the kind's `Uncertain` policy: `Resend` retries, `Hold` moves it to `held` |
| `outbox.RetryAfter(d, err)` | temporary, but wait `d` instead of the backoff step |
| `outbox.Pause(d, err)` | temporary, and no item of this kind is claimed for `d` |
| `outbox.Skip(reason)` | `cancelled`, reason recorded |

`Pause` is the single hook for rate limits: Equipo stopping on a 429,
Patrix's daily cap, the platform's `RATE` and `CAP_REACHED`. Throttling
finer than per kind (per sender, per device) stays in the app's `Send`.
A pause lives in memory; after a restart the next send will hit the
limit again and pause again, which is acceptable.

### Hibernation

`box.NextDue()` returns the earliest of: `due_at` of any `queued` row,
`lease_until` of any `sending` row (so a send cut off by sleep is
recovered on the next wake), and the end of any active `Pause`. The app
wires it into `Options.NextDue`. An app with its own next-due function
combines the two with `rastrillo.EarliestDue(a, b, …)`, a small helper
this work adds. Off CARLOS nothing asks, and the in-process timer does
the job.

#### Pushing the next due time

The platform spec `2026-12-01-instance-next-due-push-design.md`
(carlos/platform, branch `instance-next-due-push`, approved by Paul
2026-12-01) closes the failed-probe gap. A running instance pushes its
next due time over its control socket (`PUT /next-due`); a successful
probe still decides at stop, and a failed probe falls back to the last
pushed time instead of 0.

Rastrillo's side, as that spec describes it:

- `carlos.PushNextDue(ctx, t time.Time) error` beside `ScheduleAt`, with
  its own request path (the existing helper is schedule-specific). Zero
  time pushes 0. Off CARLOS it returns `ErrNotOnCarlos`; past
  `MaxAhead` it refuses without dialling.
- `rastrillo.Serve` owns the pusher, not the outbox. It pushes what
  `Options.NextDue` returns, so an app that combines its own schedule
  with the outbox's through `EarliestDue` pushes the right value with no
  extra work. With `Options.NextDue` unset, `Serve` never pushes.
- The pusher is one goroutine in the app's `background.Group`: at most
  one push in flight, the latest value pending, nothing sent when the
  value has not changed. A 404 stops it for the life of the process (an
  older platform); other errors are logged and retried on the next
  change.
- The outbox tells `Serve` after each pass that the next due time may
  have changed, through a hook `Serve` hands it (the builder names it).
  A final push at shutdown costs nothing and starts to count if the
  platform later closes the drain gap.

What v1 guarantees, then: work due when the instance goes to sleep
wakes it, including when the probe fails, and a crashed instance is
woken for its pending retries and expired leases. One case still waits
for the next request: an item enqueued by a request that was still
draining when the probe ran. The platform spec defers that on purpose
and logs late pushes so it can be decided on evidence. It delays the
item; it never loses it.

The push is not a prerequisite for the outbox. Against a platform
without the verb, the pusher stops on its first 404 and the outbox
behaves as described above, with the failed-probe gap still open.

### Mail

Email is the most common payload, so v1 ships a ready kind:

```go
mails := outbox.Mail(box, sender) // outbox.Kind[mail.Message] preset
```

It maps the platform's answers onto the table above: `RATE`,
`CAP_REACHED`, `PAUSED` and `MAILER_UNAVAILABLE` → `Pause` or
`RetryAfter`; `REJECTED`, `FROM_NOT_ALLOWED`, `BAD_REQUEST` → `Permanent`;
`ErrUnconfirmed` → `Uncertain` with `Hold`.

Today's transports cannot say whether a failed send might have gone.
The submit transport returns an ordinary error when the connection
drops after the request was written (`mail/submit.go` around line 216),
and the SMTP transport returns ordinary errors from the body, the final
acknowledgement and `QUIT` alike (`mail/mail.go` around line 222). Under
"ordinary error → retry" either could deliver twice. So this work
extends both transports to wrap a failure that happened after the
message may have been accepted in a new `mail.ErrMaybeSent`: for submit,
anything after the request body was fully written; for SMTP, anything
from the end of DATA on. The preset maps `ErrMaybeSent` to `Uncertain`.
A `Sender` from outside the framework that does not use it is treated
as the docs say: its ordinary errors are retried.

### Seeing and acting on work

Three operations, built on `op` so they get the JSON API and MCP doors
the way other framework operations do (agent parity):

- **list** items by state and kind (held and failed first);
- **retry** a `held` or `failed` item: it is sent once more, now. If
  that send fails for any reason it goes straight back to `failed` or
  `held`, without another automatic backoff run. A person retrying
  something that already used its budget is asking for one more try,
  not for five more hours of them. `attempts` keeps counting, so the
  row shows the lifetime total;
- **cancel** a `queued`, `held` or `failed` item.

The app mounts them behind its own admin policy; the outbox does not
decide who is an operator.

### Retention and personal data

- `sent` and `cancelled` rows are deleted 30 days after `finished_at` by
  the minute pass (a few rows per pass, not a sweep that holds the
  database). `failed` and `held` rows stay until someone acts on them.
- The table is declared `migrate.Personal`, owner column `owner`,
  treatment `EraseRow`. That is a declaration, as for every other table
  today: erasure itself is not implemented yet (`docs/site/audit.md`,
  phases 2 to 5 of the audit work), and when it is, it will remove a
  person's rows here like anywhere else. v1 builds no erasure path of
  its own. Payloads that hold personal data must be enqueued with
  `outbox.Owner` so that future erasure finds them; the docs and the
  skill say so.
- Not audited, with the reason "delivery bookkeeping; the change that
  enqueued it is audited". Not exported: it is transient delivery
  state, not something the person created.

### Where it shows up

- Package `outbox` at the repo root, beside `jobs` and `background`.
- `rastrillo.EarliestDue` and the next-due pusher in the root package;
  `carlos.PushNextDue` in the `carlos` package.
- Docs: a `docs/site/outbox.md` guide and its reference page; the jobs
  and background docs point to it for work that must survive a restart.
- SKILL.md: a short recipe (enqueue in the transaction, choose `Hold` or
  `Resend`, wire `NextDue`), within the existing skill budget.
- Not in the scaffold. The scaffold byte caps have no headroom, and most
  new apps do not need it on day one.

## Testing

- `box.Drain(ctx)` runs one pass synchronously, for app tests.
- A fake clock for backoff, leases, pauses and retention.
- Crash recovery: a row left `sending` with an expired lease goes to
  `queued` for `Resend` and `held` for `Hold`.
- Restart: an item enqueued and committed before the process stops is
  sent after a new box opens the same database.
- Enqueue rolled back with its transaction leaves no row.
- `NextDue` reports queued, leased and paused times correctly.
- The pusher sends what `Options.NextDue` returns after a pass, skips
  unchanged values, keeps only the latest pending value, stops on 404,
  and never runs when `Options.NextDue` is unset.
- `carlos.PushNextDue` sends 0 for the zero time, refuses past
  `MaxAhead` without dialling, and returns `ErrNotOnCarlos` off CARLOS.
- Concurrent passes never send one item twice (the lease claim), in
  one process and in two processes on one database file.
- A drainer leaves rows of kinds it did not register untouched.
- Manual retry: one send, then back to `failed` or `held` on failure.
- Mail transports: a drop after the body is written, and an SMTP error
  after DATA, both return `mail.ErrMaybeSent`.
- `audit.CheckSchema` passes with `outbox.Schema` merged.
- The mail preset maps every `SubmitError` code.

## Decisions I made (Paul to check)

- D1. Payload frozen at enqueue; re-checks happen in `Send` via `Skip`.
- D2. Default for an unknown outcome is `Hold`, not `Resend`. Double
  sends are the worse failure for email, the most common payload.
- D3. `NextDue` rather than `carlos.ScheduleAt` for waking, to avoid the
  1000-timer ceiling and per-timer idle wakes.
- D4. A one-minute in-process pass while awake as the safety net, rather
  than requiring every enqueue to go through `box.Transaction`.
- D5. Rate limiting is only `Pause` and `RetryAfter`; finer throttles
  stay in app code.
- D6. Retention: 30 days for finished rows; failed and held kept.
- D7. Ships a mail preset in v1.
- D8. Not in the scaffold.
- D9. Operations (list, retry, cancel) through API and MCP in v1; a page
  for operators (a `ui` partial) is a follow-up.
- D10. A drainer claims only kinds it registered; unknown kinds stay
  queued and are listed as having no handler (overlap swaps).
- D11. The mail transports gain `mail.ErrMaybeSent`; the preset holds
  those, and retries ordinary errors.
- D12. Manual retry is one more send, not a fresh backoff budget.
- D13. Personal data is declared only; erasure arrives with the audit
  phases.
- D14. The failed-probe gap is closed through the platform's push verb
  (Paul agreed to the platform spec and its six recommendations,
  2026-12-01); the drain gap stays open, as a delay, until the platform
  decides it.

## Left to the builder

- Batch size per claim and the lease margin.
- Exact column types and the migration's index names.
- How `box.Transaction` tracks "something was enqueued" (a value on the
  tx's context or statement is fine).
- Truncation length for `last_error`.
- How the operations are named in the op descriptor, following the
  existing ones.
