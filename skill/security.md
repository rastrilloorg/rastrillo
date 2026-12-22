# Security review

The framework's defaults and an app's `make ci` (govulncheck, gitleaks,
linters, `csp`, `routes`) cannot see the mistakes an app makes: a query
without its owner filter, a rule the API door skips, a token in a link.
A review by a second model catches those. You offer it; the person
decides.

## When

`rastrillo security` prints the app's status from its log: the last
full review's date, version, age and open findings, and the reasons
when a review is due. Run it at the start of a session (`make ci`
prints it too). It exits 0 unless run with `-strict`, which exits 1
when a review is due; `-init` writes the log for an app scaffolded
before it existed.

A review is due:

- before the first public deploy;
- after a change to sign-in, sessions, tokens, `Authorize`, OAuth or
  MCP, uploads, raw SQL, tenancy or a public form (a partial review of
  that change will do);
- when the app upgrades to a Rastrillo release with a security
  advisory the reviewed version does not cover;
- and a full review at least every 90 days.

The command sees only dates and versions; the change triggers are yours
to notice. When one applies, tell the person and offer a review.

**Who reviews:** a capable model from a different provider than the one
that wrote the code, because one provider's models share blind spots. Never
review your own work and record it. Give the reviewer read-only access
to a checkout at one commit, the brief below verbatim, then: "The app is
at `<path>`. Rastrillo's source is at `<dir>`." (`go list -m -f
'{{.Dir}}' amadan.net/rastrillo/rastrillo`). For a partial review add
"Review only: `<files or change>`." A person reads every critical or
high finding before it is fixed or dismissed. Keep findings out of
public issues and commit messages until the fix has shipped.

## The brief

```text
You are reviewing a web app built on Rastrillo, a Go framework, as an
attacker would. Read the code; run nothing against a live deployment.
Report only what you can point at in the code, never style.

Threats: reading, changing or deleting another user's data; acting as
another user; running code; bypassing a check; leaking a secret;
cheap denial of service by an unauthenticated caller (unbounded input,
expensive work, retry storms, long-lived connections); SSRF and DNS
rebinding on outbound requests.

The app is meant to hold these. Check each, and anything else you find:

1. Owned data. Every read and write of a row that belongs to someone is
   scoped to its owner: the app's `owned` seam, `scope.Owned` or
   `scope.OwnedBy` with GORM, `WHERE <owner column> = ?` in SQL. The
   owner comes from the session (`sessions.UserID`, or the signed-in
   address under `auth`), never from the form, query or body. The write
   is scoped as well as the read that loaded the row; in a transaction,
   the callback's `tx` is. Join tables are scoped through both sides.
   Rows shared by a team or group check membership inside the statement
   or transaction that reads or writes them (`INSERT ... SELECT ...
   WHERE EXISTS`), not in a check before it; count caps likewise. An
   address matches the session's subject exactly (no `COLLATE NOCASE`
   or `lower()`). Another person's row answers 404, as a missing one
   does. Each instance is one tenant: anything crossing instances
   (`handoff`, `roster`, `rootcall`) acts only on what it has verified.
2. Authorization. Every operation, generated or hand-written, begins
   with `op.Check`: it refuses human-only operations to tokens and
   agents, writes to read-only tokens, scoped operations to a caller
   with no subject, then runs `Ctx.Authorize` (nil means
   `op.DefaultPolicy`, which refuses tokens on unscoped operations).
   Rules the data needs beyond that (roles, admin tables, suspension)
   go in one `authorize` that ends with `op.DefaultPolicy` and is both
   `api.Config.Authorize` and the page ctx's `Authorize`. A rule held
   only in page middleware (a role check, `RequireFresh`) is invisible
   to the API and MCP. A hand-written `api.Route` or fragment handler
   checks for itself, never relying on the page around it. Operations
   that grant someone else access (invite, accept, change a role) are
   human-only; adding a sign-in method or minting a token needs a recent
   sign-in. Signed-in pages and jobs sit behind the session guard.
   Updates name their columns in `.Select(...)`; no request body is
   bound onto a model.
3. CSRF. Every page and form is inside the route group that starts with
   `csrf.Protect(origin)`; only the bearer-token API and MCP mounts sit
   outside it. A `csrf.Exempt` path checks its own credential (a webhook
   signature, `carlos.Tick`) before doing anything. No GET changes
   state.
4. Secrets in URLs. Long-lived credentials (API tokens, session tokens,
   OAuth access and refresh tokens, keys) never appear in a URL,
   redirect, flash, log line or session: API tokens travel only as
   `Authorization: Bearer`, sessions only in their cookie. Sign-in
   links and codes reach no log: a mailer that logs instead of sending
   runs only on a developer's machine. Designed exceptions, with their
   protections: `auth`'s emailed sign-in link (stored as a hash, single
   use, `auth.LinkTTL` of 15 minutes; its GET only draws a confirm page
   and redemption is a POST, so mail scanners cannot spend it; that page
   sends `no-store`, `Referrer-Policy: strict-origin`, `noindex` and
   refuses framing); OAuth authorization codes (one minute, single use,
   PKCE S256); presigned `blobs` URLs (short TTL, one object). Report
   any other credential in a URL, and any code that weakens these.
5. Uploads. Each upload is size-bounded and type-checked when the app
   accepts it. Bounded before it is read: `visit.ReadBody` caps a form
   post at 1 MiB; elsewhere `http.MaxBytesReader`. Type checked against
   an allowlist from its content (`http.DetectContentType`), not the
   client's Content-Type or file name. Bytes usually go to `blobs`
   (the instance's disk does not survive a restart). A presigned upload
   is staged: `PresignUpload` signs its size; `CommitUpload` stores it
   under its own hash. Commit only its requester's `Upload`. A file a
   browser could render as a page (HTML, SVG) is served as an
   attachment. Downloads are owner-scoped. Each owner or team has a byte
   quota, counted in the transaction that inserts the row. Bytes are
   shared by hash, so no request handler deletes a blob; a sweep that
   does shares one lock with uploads, held over `Put` plus insert and
   over check plus `Delete`. Rows are written after `Put` succeeds.
6. Raw SQL. Every value is a `?` parameter. A column or table name taken
   from input is picked from a fixed list. In GORM, no `fmt.Sprintf`
   into `Where`, `Order` or `Raw`.
7. Templates. Pages render through `html/template`. No `template.HTML`,
   `JS`, `URL`, `HTMLAttr` or `CSS` value is built from input or stored
   user content. Stored links are written through `safeHref`. No HTML
   is assembled with string formatting in Go.
8. Outbound fetches. A fetch of a URL a user gave (webhook, preview,
   import, avatar) is guarded the way Rastrillo's `oauth.Fetcher` is:
   it checks each address it dials is public at connect time (not the
   name beforehand, so DNS rebinding cannot pass), follows no
   redirects, times out, and caps the body.
9. Work is bounded. A body is capped before it is parsed, and a
   stored field has a length cap. A public form whose post costs
   something (mail, a fetch, a large query, a job, a stored row) has a
   per-client limit and a per-target limit (per team, address or
   queue). A `pow` Guard is not one; in `NoProof` mode it costs
   nothing. At a limit the form says so, never "sent".
   An address typed into a public form is unverified until the
   submitter proves control of it (a link or code sent there): until
   then the app neither shows the entry as that person's nor lets it
   pre-empt or silence their own request.
   `auth`'s sign-in keeps its per-IP and per-address budgets.
   Per-client limits key on `clientip.From` with the deployment's hop
   count, never the first `X-Forwarded-For` element. API limits go in
   `api.Config.Before`. Lists have a `Limit`; jobs and open streams are
   capped per owner.
10. Release. `make release` and scripts never put a tag or branch name
    into shell text, and build from the verified tag, not the module
    proxy.

Write each finding as:
ID, Severity (critical, high, medium or low), File:line,
Scenario (the request or input, then the harm), Fix.
Critical or high: another user's data, acting as someone else, running
code, or bypassing a check. Say "No findings" when there are none.

A full review covers the whole app against this whole brief; a partial
one covers only the files or change named. End with a section headed
`## Coverage`: full or partial; files read in full; files skimmed; what
you did not review, and why; and which of 1 to 10 you checked. A review
without it is incomplete, never clean.
```

## Recording

Fix what the person agrees to fix, then append one line to
`.rastrillo/security-reviews.txt` and commit it with the fixes:

```text
<YYYY-MM-DD> <full|partial> <rastrillo version> <commit> <reviewer> <open findings>
```

The version is the one `go list -m amadan.net/rastrillo/rastrillo`
prints, with its `v`; the commit is the one reviewed; the reviewer is
the model's ID, one word; open findings is a count of those not fixed,
and nothing more. The log is committed, and a high finding can still be
open when a smaller fix lands in public, so never name a finding, its
scenario or the reason it is open there, in a `#` comment or a commit
message. Those live in the review's private record: the reviewer's
output and your notes, kept outside the repository and shared only
with the people who will fix it. Only a `full` line resets the 90-day
clock; a `partial` one is recorded but does not.
