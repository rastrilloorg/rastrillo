# Security review: Rastrillo, its scaffold, and the apps agents build

Status: draft for Paul's review, 2026-12-03 (rev 2, after Astra's review). Branch `security-review`.

## Problem

Rastrillo ships secure defaults (CSRF, owner scoping, security headers,
proof-of-work on public forms, audit declarations) and every scaffolded
app's `make ci` runs govulncheck, gitleaks, staticcheck, golangci-lint,
`csp` and `routes`. Three gaps remain:

1. Nobody has run a deliberate, multi-model security review of the
   framework, the scaffold, or what agents build from the skill.
2. Nothing tells an app's owner or agent to get a security review, when,
   by whom, or of what. `SKILL.md`, `skill/*.md` and the scaffolded
   `AGENTS.md` never mention one.
3. Known-vulnerability checks run only when somebody runs `make ci`;
   a dormant app is never rechecked as advisories are published. The
   scaffold's lint set has no security linter. The repo has no
   `SECURITY.md`.

## Goals

- **G1** Find and fix what a capable reviewer would find in Rastrillo's
  security-relevant code, its scaffold, and apps agents build with the
  skill, using three providers so their blind spots differ.
- **G2** Make that review repeatable for Rastrillo itself: committed
  briefs and a runner, on a stated cadence.
- **G3** Make regular review the default for Rastrillo apps: the skill
  says when and how, the scaffold carries a review log, `doctor` says
  when one is due, and the scaffolded `AGENTS.md` tells the agent to
  raise it.
- **G4** Close the automated gaps: decide on gosec from measurement,
  ask the platform for scheduled vulnerability scanning of deployed
  builds, add a disclosure policy.

## Non-goals

- Penetration testing live deployments.
- Replacing govulncheck/gitleaks; model review sits on top of them.
- Naming specific models in shipped guidance (they go stale): shipped
  text says "a capable model from a different provider than the one
  that wrote the code".

## Reviewers

| Reviewer | Invocation | Note |
|---|---|---|
| Fable 5.2 | `claude -p --model claude-fable-5-2` | |
| GPT-6.2 Astra | `codex exec -m gpt-6.2-astra -c model_reasoning_effort=high -s read-only --ephemeral` | needs codex ≥ 0.173.0 |
| GLM-5.3 | `commandcode -p -m zai-org/glm-5.3` | |

All three run read-only, with no session persistence, against a detached
worktree at a fixed sha, and each reviews independently. Every package
is assigned to an area in `hack/securityreview/areas.txt`, and the runner
refuses to start when one isn't. Every output ends with a coverage section.
A run without one is incomplete, never zero findings. There's one round, followed by verification. There's no
convergence loop ([[review-loops-need-a-stopping-rule]]).

## Review areas

Each area is reviewed by all three models. Line counts are non-test Go.

| # | Area | Packages / targets |
|---|---|---|
| A1 | Identity and sessions | internal/sealedcookie, internal/returnto, auth, signin, sessions, password, passkey, webauthn, totp, secondfactor, lastsignin, mail (magic links), pow, clientip, keyring, vault, crypto |
| A2 | Authorization and tenancy | rootcall, objrec, internal/generate, action, route, scope, op, basepath, instance, roster, handoff, provision, carlos, privacy, audit, db, gormlite, migrate, csrf, root `*.go` (incl. securityheaders.go) |
| A3 | API, tokens, OAuth, MCP | internal/sigv4, api, apitoken, granttoken, oauth, oidc, mcp, assertion |
| A4 | Rendering and client | internal/tmplescape, tmpl and tmpl/tmplrt (own escaper; skip `internal/corpus/*_gen.go`), ui (templates, JS), live, form, blobs (uploads), view |
| A5 | Background, CLI, supply chain | outbox, jobs, background, eventlog, cmd/rastrillo (new, doctor), hack/release.sh and signing, scaffold templates, Makefile pins |
| A6 | Apps | all four scaffold variants (bare, bare without design system, single, accounts); apps agents built from the skill (skilleval `-keep`, a new security-surface task) |
| A7 | Guidance | the final SKILL.md, skill/*.md, AGENTS.md and README, site page: wrong, missing or unsafe advice, run after triage with A1–A6's findings in view |

Every area also covers availability (unbounded input, expensive
unauthenticated work) and SSRF/DNS rebinding where it fetches.

A6 reviewers get the **same brief we ship** in `skill/security.md`, so
the review we run is the review we tell users to run.

## Findings handling

- Raw output stays private (0700) in `~/.cache/rastrillo-security-review/2026-12/`
  until fixes are released: the GitHub mirror is public. Critical and high
  fixes are made in a private amadan repo and reach public main as one
  security release with advisories, cut independently of the guidance
  work. Medium and low fixes are made in the open.
- Each finding carries severity, file:line, attack scenario, fix.
- Triage merges duplicates across models and areas. Then each unique
  finding of medium or higher severity is verified by a fresh agent with
  reproducible evidence (Go or browser test, shell reproduction, or exact
  steps for procedure and guidance). Rejecting a finding as accepted risk
  needs a threat-based argument, not a pointer to docs.
- Stopping rule: fix what lets an attacker read, change or delete
  another user's data, act as another user, run code, or bypass a
  check. Also fix what leaks a secret, lets an unauthenticated caller
  deny service cheaply, or what an agent following the skill would
  reproduce. Record the rest as limitations in the summary.
- After release, commit a summary to `docs/security-reviews/2026-12.md`:
  scope, sha, reviewers, findings by severity, fixes, limitations.

## Guidance shipped to app builders

**`skill/security.md`** (new topic, ≤ 9,000 bytes, indexed in SKILL.md):
- *When:* before the first public deploy; on any change to sign-in,
  sessions, `Authorize`, tokens, OAuth/MCP, uploads, raw SQL, tenancy or
  public forms; on each Rastrillo minor upgrade; at least every 90 days.
- *Who:* a capable model from a different provider than the one that
  wrote the code, given the brief below; a person for anything it flags
  as high.
- *The brief:* Rastrillo's invariants as a checklist (every query
  owner-scoped; every page and form inside the `csrf.Protect` group;
  `Authorize` on every operation; no secret in a URL; uploads through
  `blobs` with type and size checks; raw SQL parameterised; no
  `template.HTML` from user input; …), plus whatever classes A1–A6 turn
  up.
- *Recording:* append a line to `.rastrillo/security-reviews.txt`.

**`.rastrillo/security-reviews.txt`** (scaffolded in all four variants):
comment header, one line per review:
`<YYYY-MM-DD> <full|partial> <rastrillo version> <commit> <reviewer> <open findings>`.
Only a `full` review (the whole app against the whole brief) resets the
90-day clock; a `partial` one after a change is recorded but doesn't.

**`rastrillo security [-strict] [-init]`** prints the status: none
recorded, or the last full review's date, age and version, open findings,
and "due" with reasons (none recorded, older than 90 days, or a newer
Rastrillo minor than recorded; with a `replace`, the version test is
skipped and the status says so). `-strict` exits 1 when due; `-init`
writes the log for an app scaffolded before it existed. The scaffold's
`make ci` runs it (never failing), so every agent that runs the gate sees
it. `doctor` prints the same section on both paths without changing its
exit code.

**Scaffolded `AGENTS.md`**, and the bare scaffold's README, which is the
only agent-facing file bare has: a short "Security review" section. It
says to run `rastrillo security` at the start of a session, offer a
review when one is due, lists the triggers, and says to append to the
log afterwards. `SKILL.md`'s always-read part carries the same one-line
instruction.

**`docs/site/security.md`**: the human version, linked from
getting-started and testing. Copy reviewed by Luna ([[luna-does-copy-review]]).

## Rastrillo's own cadence

- `hack/securityreview/`: per-area briefs (A1–A7) and `run.sh`, which
  runs all three reviewers over a sha into a results directory.
- CONTRIBUTING: run it every quarter. Also run it on a release that changes an
  A1–A3 package, a quarter after the previous run.
- Root `SECURITY.md`: how to report a vulnerability, and that fixes ship
  as a patch release with an advisory.

## Automated gaps

- **gosec:** run it over the examples, both scaffolds and the A6 apps.
  Enable it in the scaffold's `golangci.yml` (with recorded excludes) if
  the true-positive rate justifies it. Otherwise record why not in that file.
- **Scheduled vulnerability scanning:** a feature request to
  carlos/platform to scan deployed builds (`go version -m` against the
  Go vulnerability database) on a schedule and notify the owner. The
  platform provides this; we don't build a workaround. If amadan CI can't
  schedule a run for Rastrillo's own govulncheck, a request to amadan
  as well.

## Decisions (Paul, 2026-12-03)

1. Disclosure goes through amadan. Amadan gains a channel through which
   anyone, including non-members, can report a vulnerability privately to
   a repo's owners. It's built in the amadan repo by a subagent and
   contributed back. `SECURITY.md` waits for it. Amadan discussions
   can't serve, because creating one needs the writer role and they're
   public on a public repo.
2. A private amadan repo (`rastrillo/rastrillo-security`) holds critical
   and high fixes until the security release.
3. The amadan and carlos/platform requests are filed, then built here by
   subagents and contributed back as branches, since neither project has
   a triage process. Amadan CI already schedules pipelines, so Rastrillo's
   govulncheck needs no request. It runs daily (`.amadan/vuln-daily`),
   because amadan's cron subset can't express weekly.

### Requests and contributions

- amadan: request [amadan/amadan#195](https://amadan.net/amadan/amadan/-/discussion/195),
  branch [private-vuln-reports](https://amadan.net/amadan/amadan/-/branch/private-vuln-reports),
  decisions in [#208](https://amadan.net/amadan/amadan/-/discussion/208).
- carlos/platform: request [carlos/platform#1672](https://amadan.net/carlos/platform/-/discussion/1672),
  branch [deployed-vuln-scan](https://amadan.net/carlos/platform/-/branch/deployed-vuln-scan),
  decisions in [#1681](https://amadan.net/carlos/platform/-/discussion/1681).
