# Area A2: authorization and tenancy

Who may read or change which rows, and which app or instance a request
is really for: owner scoping, operation checks and policies, CSRF, the
root app and its instances, base paths, and the generator that writes
an app's stores and authorization code.

Look first at:

- **Unscoped owned data.** `scope/scope.go` and the code
  `internal/generate` emits (`store.go`, `actions.go`,
  `scopechange.go`, `mergeablestore.go`, `opsgen/`): is there any
  generated or documented read, update or delete of an owned model that
  skips the owner filter; can a request change a row's owner?
- **`op.Check` and policy gaps.** `op/check.go`, `op/define.go`,
  `action/`, `route/`: an operation reachable through one door without
  the check another door applies; a refused check that still did the
  work; IDs parsed from the path that are trusted without a lookup.
- **Slug and instance confusion.** `basepath/`, `instance/`,
  `handoff/`, `rootcall/`, `roster/`, `provision/`, `carlos/`: a request
  for `/acme` served with `/bob`'s data or keys; a handoff, roster or
  root call signed for one instance accepted by another; an origin
  check that a lookalike host passes.
- **CSRF group escapes.** `csrf/csrf.go` and where the root package
  mounts it (`serve.go`, `run.go`): a state-changing route outside the
  protected group, a method the check skips, a token valid across
  instances under one origin.
- **Security headers and origins.** `securityheaders.go`, `origin.go`,
  `scheme.go`: what an app behind a proxy believes about its scheme and
  host.
- **Storage.** `db/`, `gormlite/`, `migrate/`, `objrec/`: raw SQL built
  from input, compare-and-swap writes that are not atomic, object keys
  built from input.
- **Privacy and audit.** `privacy/`, `audit/`: export or erasure that
  reaches another person's rows.
