# Rastrillo in Rust and in Blood, and their bakeoff entries

Paul asked for both on 2026-12-23, to be built overnight and added to the
TodoMVC bakeoff. This is the short design. It rests on
`2026-12-23-conformance-design.md`, which says what a port is and how it is
tested. Everything here not marked as Paul's is Claude's call, for Paul to
change.

## Intent

A second and a third implementation show that the spec describes
Rastrillo and not only the Go code. The bakeoff entries show the same app
with and without Rastrillo in each language, as `go` and `go-rastrillo`
already do.

## What is built

| | Rust | Blood |
|---|---|---|
| Repo | `rastrillo/rust`, private until Paul says otherwise | `rastrillo/blood`, the same |
| Aim | Passes `core`, meant for production later | Experiment. Cannot pass `core` on 0.0.19 |
| Server | axum on tokio | Blood's `http` |
| Database | rusqlite, bundled SQLite | `bsqlite` |
| HTML | maud, escapes by default | `http.HtmlBuf`, escapes by default |
| Bakeoff entry | `rust-rastrillo` | `blood-rastrillo` |

Each repo holds the library, its `core` probe and a `conform.toml`. Each
library reads like its own language: Rust has a builder, extractors and
`Result`; Blood has services, `needs` and `fails`. Neither copies Go's
names.

A port is written from `rules/core.md`, `probe/core.md` and `shared/`
only. Any time its author has to read Go source, that is a gap in the
spec, to be reported and fixed there.

## Blood's limits

The gates found three (discussion 789). None is worked around with C
SQLite or a process per request.

- **A bug in a handler ends the process.** ERR rules about a crash are
  known failures.
- **New connections hang while it drains.** Part of RUN-8 is a known
  failure, unless the port can close the listener itself through Blood's
  public API.
- **A reader that attaches before the first write breaks the connection.**
  The library writes once when it opens the database, and reopens a
  connection after a failed commit, as `bsqlite`'s README says to. An
  unfinished write is reported as failed, never as saved.

The README's first paragraph says it is an experiment, that Blood's
cryptography is unaudited, and that it is not for production.

## The bakeoff entries

They follow the bakeoff's own rules: one unattended builder session each,
the same brief, contract, tests, review and fix round, on Carloku at
`todo-<slug>.bfj.oncarlos.com`. The builder gets the port's README as it
stands. The entries use a pinned commit of each library.

The existing entries are not touched. The `add-blood` branch belongs to
another session, which is measuring now, so these entries start from
wherever that lands and measuring waits for it.

## Order

1. The rest of the `core` rules, vectors and shared files are written
   first, apart from their checks, so that the ports need not wait.
2. Kit checks (Tasks 4 to 10) carry on, and both ports start once
   `probe/core.md` exists. Each port runs the kit as checks land.
3. When a port passes what it can, its bakeoff entry is built, reviewed
   and deployed.
4. Measured last, on a quiet machine.

## Left for Paul

Making any repo public, publishing the bakeoff's report page and its copy
review, starting the paid AWS box for load tests, and anything that would
change existing Go apps.
