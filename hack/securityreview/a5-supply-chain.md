# Area A5: background, CLI, supply chain

What runs without a request, and what the `rastrillo` command writes and
runs on a developer's machine: the outbox and jobs, the CLI's `new`,
`doctor -fix` and `generate`, the scaffold templates, release signing
and the build pins.

Look first at:

- **What `new` and `doctor -fix` write and run.** `cmd/rastrillo/new*.go`,
  `cmd/rastrillo/doctor*.go`, `cmd/rastrillo/scaffold/`: files written
  outside the app directory, symlinks followed, existing files
  overwritten, commands run with names or paths from input, secrets
  (session keys, `sessionkey.go`) written with loose permissions or
  committed, the defaults a new app ships with (`main.go.tmpl`,
  `auth.go.tmpl`, `Makefile.tmpl`, `gitleaks.toml`).
- **`generate` and `dev`.** `cmd/rastrillo/generate*.go`,
  `internal/generate/prune/`, `internal/devloop/`,
  `internal/tmplmigrate/`: files deleted or rewritten outside the
  generator's own output.
- **Release signing and checksums.** `hack/release.sh`,
  `hack/sign-ssh.sh`, `hack/allowed_signers`, `Makefile`: what is
  signed, whether checksums cover every artifact, tag verification, and
  tool versions pinned by hash rather than by name.
- **The vendored JavaScript.** `crypto/js/vendor/`: `build.mjs`,
  `RECORD.md` and the bundle they pin, which every app using crypto v2
  serves. An input that is fetched and used before its hash is checked,
  a pin that can move without the bundle's recorded hash moving, and
  anything the bundle exports that `entry.mjs` does not name.
- **Outbox replay.** `outbox/`: a row delivered twice after a crash or a
  concurrent drain, a retry storm against a down relay, a message
  rendered with data from another tenant, retention that keeps secrets.
- **Jobs and background work.** `jobs/`, `background/`, `eventlog/`:
  job IDs a stranger can guess and poll, work an unauthenticated caller
  can start, goroutines that never end.
