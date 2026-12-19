# Page weight warns unless an app opts in

Status: design, 2026-11-24. Branch `advisory-page-weight`. A small
change to the first-load check from page-weight 2
(`2026-11-02-page-weight-2-design.md`).

## Why

Since v0.45 the perf lane fails any page over 16 kB of framework CSS
and JS, gzipped, and the only way past is a `weight` record per page in
`.rastrillo/budgets.txt`, with a reason. People don't understand it and
it gets in their way (Paul, 2026-11-24). One app answered with 22
records, every one carrying the same reason: its design loads
`light.js`, `anchor.js` and an account card on every page.

Three things go wrong:

- An upgrade breaks a build over a number the app never chose.
- One app-wide decision becomes a record per page, and the records go
  stale and ask to be lowered or deleted as pages change.
- The limit protects Rastrillo's own weight, but the cost falls on app
  authors, who mostly can't act on it without dropping the look.

## Goals

- In an app, an over-weight page is reported, not failed, unless the
  app opts in.
- An app opts in with one line that covers every page.
- Rastrillo's own CI still fails when the framework gets heavier.

Non-goals: changing the 16 kB limit or the slicing; changing timing
budgets. Anti-goals: an upgrade that turns an app's build red over
weight; framework growth that nothing catches.

## Approaches

- **A. Opt in from `budgets.txt` (chosen).** Advisory by default; an
  app-wide `weight *` record turns the gate on. Limits already live in
  that file, so people and agents look there.
- B. Opt in from code (`perftest.FirstLoad` in the app's perf test, or
  a `ScreenConfig` field). No new syntax, but the decision hides in a
  test file and an app-wide number still needs a new setting.
- Dropped: a `make perf WEIGHT=strict` switch. It turns the gate on
  per run rather than recording a decision, so CI and laptops disagree.

## Design

**Default.** `perftest.Screens` weighs every page as now. A page over
its limit prints one line through the perf output `make perf` already
shows, with its weight, the limit and its largest files (or, for a
page linking the whole `tokens.css`, how to link its slice). The test
does not fail. After the walk, one summary line: how many pages are
over and the heaviest, e.g. "8 pages over their limit; heaviest
`GET /identities/{id}/edit`, 28,800 bytes".

**Opting in.** A new record form:

    weight * 24000 the day design loads light.js and anchor.js everywhere

With it, every page is held to that many bytes as a flat ceiling, the
same meaning a per-page record has today, and an over-weight page
fails with today's message and hints. One `weight *` per file.

**Per-page records** (`weight GET /x 20000 <reason>`) keep working and
fail their page when it is over, so no app's records break on upgrade.
A per-page record beats `weight *` for its page. The "lower it" rule
(under 60% of the record) and the "no such screen" rule stay.

**Still fails everywhere:** a hook missing from a page's slice, since
that page renders unstyled.

**Rastrillo itself stays strict.** `perftest.FirstLoad`, which the
shell-and-theme test calls, keeps failing over-weight pages. The
scaffold test fails if a freshly generated app's perf lane reports any
page over its limit, so the framework cannot grow past 16 kB on its
own screens unnoticed.

**Docs and messages.** Update the perf lane and `budgets.txt` sections
of `docs/site/testing.md`, `docs/site/reference/perftest.md`, the
scaffold's `perf_test.go` comment and `AGENTS.md`, and any skill page
that tells agents to add weight records. The CHANGELOG says apps may
delete weight records they added only to pass. New and changed
messages go through copy review.

## Left to the builder

- **Stale-record rule under the default** (my call): today a record
  for a page back under the shell's limit fails with "delete the
  record". With the gate off, that record is the page's only limit, so
  only apply that rule when a `weight *` record is present, comparing
  against that.
- Exact wording of the advisory and summary lines, through copy review.
- Whether `weight *` also needs a `default` form to enforce the
  framework's own per-shell limits: not now; add it if an app asks.
