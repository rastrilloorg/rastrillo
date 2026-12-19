# 🤖 totp

`amadan.net/rastrillo/rastrillo/totp`

An authenticator-app second factor: RFC 6238 time-based one-time
passwords, the six digits every authenticator app produces, on the same
two seams the [passkey](/docs/reference/passkey) package uses. At
sign-in it completes [secondfactor](/docs/reference/secondfactor)'s
pending half-session; at step-up it makes a valid-but-stale session
fresh again.

It is the factor for the person without a passkey-capable device, and
the one whose proof is a plain form field: every endpoint here is a form
POST, so a confirm page built on it works with JavaScript off — which is
also the moment a passkey ceremony cannot run.

[Second factors and authenticator apps](/docs/second-factors) is the
guide.

## The trust boundary

Nobody is signed in from nothing by this package's own handlers:
`Handlers.SignIn` demands a live half-session, `Handlers.StepUp`
demands a session. The [signin](/docs/reference/signin) package does
sign people in by address and code alone, through the calls below and
behind its own limiter.

```go
func (h *Handlers) Check(subject, submitted string) (bool, error)
func (h *Handlers) CheckAs(account, subject, submitted string) (bool, error)
func (h *Handlers) NewDecoy() ([]byte, error)
func (h *Handlers) CheckDecoy(decoy []byte, submitted string) error
```

`Check` spends the subject's current code: true means a live step was
spent, so the same code never works twice. Each call is one of the
subject's guesses (see [Guessing](#guessing)), and `ErrSlowed` means
none is left yet: nothing was checked, so answer it as a pause.
`CheckAs(account, subject, code)` draws on `account`'s budget instead,
so an address nobody holds can be slowed exactly as a known one. For an
address with no authenticator, run
`CheckDecoy` against a decoy made once at boot with `NewDecoy`: it does
the same work and matches nothing, so the time an answer takes says
nothing about who has enrolled.

## New, Config and Schema

```go
func New(cfg Config) (*Handlers, error)
```

`Config` requires `DB`, `Sessions`, `Key` and `Issuer`. `Gate` is the
shared second-factor seam — leaving it nil keeps enrolment and step-up
working and makes sign-in refuse. `Issuer` names the app in the
authenticator's list, so make it the name people know the app by:
they will see it beside the code for years. `StepUpFailedPath` defaults
to `/signin?reauth=1&totp=failed`, and `Logger` is optional. `Now` is
the guess budget's clock, for tests; codes are always checked against
the real time.

Merge `Schema` into your boot set. It is two tables: a sealed secret
per subject, confirmed or not, and the last step it verified at; and
each account's guess budget, keyed by a hash.

`Handlers` is one per process — the enrolment limiter's state lives on the
value. Register it with the gate, `g.Add(tp)`, so `Handlers.Enrolled`
answers the `secondfactor.Factor` contract.

## Secrets at rest

A TOTP secret is symmetric: whoever reads it can mint codes. It is
sealed under `Config.Key` (AES-256-GCM, `crypto.SealSym`) before it
touches the database, so a copied database file is not a copied factor.
Derive the key from the instance key with `crypto.Derive` — never store
it beside the data it seals. Losing it loses every enrolment.

## Enrolment

| Call | What it does |
|---|---|
| `Handlers.Begin` | Mints a secret and returns what to show. An unconfirmed secret from an abandoned attempt is replaced; a confirmed one is `ErrEnrolled`. |
| `Handlers.Pending` | The enrolment `Begin` started and nobody has confirmed yet, so a set-up page can be a GET that shows the same QR after a refresh. |
| `Handlers.PendingOrBegin` | The pending enrolment, or a new one when there is none, in one write that never replaces a pending secret: two tabs opening the set-up page at once both show the secret stored first. `ErrEnrolled` once confirmed. |
| `Handlers.Confirm` | Checks one code against the unconfirmed secret and, if it verifies, makes the factor live. |
| `Handlers.Disable` | Removes the authenticator, confirmed or not. |

`Enrolment` is what a set-up page shows: `Key` to type in by hand, `URI`
for the `otpauth:` link, and `QR`, the same URI as an inline SVG — mark
it `template.HTML`. The factor is live only once `Confirm` has seen a
code from it, which is what proves the app really scanned the QR.
The screen-reader label for `Enrolment.QR` is in English. On pages in
another language, call `Enrolment.LabelledQR` and pass a label in that
language.

`Begin` and `Disable` belong on pages behind `sessions.RequireFresh`,
like every change to how an account is entered. `ErrEnrolled` says to
disable first rather than silently replacing a live secret, which would
let a stale session swap the factor out from under its owner.

## The endpoints

Mount them behind `csrf.Protect` like every other mutating route:

| Route | Handler | Fields |
|---|---|---|
| `POST /totp/signin` | `Handlers.SignIn` | `code` |
| `POST /totp/stepup` | `Handlers.StepUp` | `code`, `return_to` |

`SignIn` verifies the code against the pending half-session's subject
and completes it through the gate, so the real session carries the first
factor's method plus `+totp`. Each code is one of the half-session's
five guesses (`secondfactor.Gate.Guess`) and one of the subject's own.
A miss redirects to the confirm page with `?totp=failed`; the fifth miss
redirects with `?totp=exhausted`. If the subject's budget has no room
for a code, the page gets `?totp=wait`. That does not use up a
half-session guess, so say there have been too many tries and to wait a
few minutes. Which digits were wrong is never said.

`StepUp` verifies a code for the caller — whose session may be stale,
which is the point — and rotates the session fresh with `Method`
(`"totp"`) and `AuthTime` now, which is what satisfies
`sessions.RequireFresh` again. Success redirects to the form's same-site
`return_to`, else `/`; a miss, or a code the subject's budget had no
room for, to `Config.StepUpFailedPath` with `return_to` carried along.

Under a [`basepath`](/docs/reference/basepath), and on the app's direct host, both answer 404 and log an error, because a tenant there signs people in through its hub.

## Guessing

Six digits is a million-code space, and a code stays valid for the
current 30-second step plus one either side, so a guess is worth three
in a million. Every check of a live authenticator, at sign-in, at
step-up or through `Check`, draws on one budget per subject, kept in
SQL: five guesses at once, then one more every twenty minutes, 77 in a
day at most. Opening a fresh half-session buys no fresh guesses. A
right code gives its guess back. The budget slows a guesser down and
never locks anyone out: the next guess is at most twenty minutes away.
At sign-in the half-session also holds five guesses, counted before
each code is checked, so parallel guesses cannot slip past it; after
the fifth miss the person starts again from the first factor.
Enrolment keeps a budget of ten misses in fifteen minutes per subject,
in memory, the [password](/docs/reference/password) plugin's shape. A
verified code's step is remembered and never accepted twice, so a code
read over a shoulder is spent the moment its owner uses it.

`Handlers.Sweep(now)` forgets budgets that are full again; call it from
the app's sweep loop. Correctness never depends on it.

```go
func Code(key string, t time.Time) (string, error)
```

`Code` is the code an authenticator holding `key` — the base32 string
`Enrolment` shows — produces at `t`. It is there for a test that wants
to play the phone, and it is also the only way a code is computed here:
verification runs the same function across the window.
