# Security review Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run a three-provider security review of Rastrillo, its scaffold and agent-built apps, and fix and release what it confirms. Then ship guidance that makes regular review the default for Rastrillo apps.

**Architecture:** Two tracks run at once.
- **Track R (review)** runs isolated, read-only CLI reviewers over a fixed sha, then triages, verifies and fixes. Confirmed fixes get their own release path, so they never wait on guidance.
- **Track G (guidance)** adds `skill/security.md`, a scaffolded review log, a `rastrillo security` status command that `make ci` and doctor both print, AGENTS.md and README text, a site page and repo policy. All of it goes on this branch, and the final guidance is reviewed after triage.

**Tech Stack:** Go, `claude -p`, `codex exec` (≥ 0.173.0), `commandcode -p`, `hack/skilleval`, amadan CLI.

**Spec:** `docs/superpowers/specs/2026-12-03-security-review-design.md`

**Revision 2 (2026-12-03):** this revision folds in Astra's review of revision 1, whose 18 findings are kept in `~/.cache/rastrillo-security-review/2026-12/plan-review/findings.md`.

## Global Constraints

- Review sha: `95b5c5317302d15f4bc3b1f3d780430ab4824fd7` (origin/main, 2026-12-03). Reviewers read a detached worktree at it, never this branch.
- Reviewer models: `claude-fable-5-2`; `gpt-6.2-astra` with `-c model_reasoning_effort=high` (needs codex ≥ 0.173.0); `zai-org/glm-5.3`.
- Reviewer isolation:
  - Fable: `--tools Read,Grep,Glob --no-session-persistence --strict-mcp-config`
  - codex: `-s read-only --ephemeral`
  - commandcode: `--permission-mode plan --no-session --no-skills`

  The results directory is mode 0700. All three run with the Bash sandbox off and stdin closed.
- Embargo: raw findings live only in `~/.cache/rastrillo-security-review/2026-12/` (0700). Confirmed critical or high fixes are developed in a private amadan repo (`rastrillo/rastrillo-security`, tier `private`, ledger off). They reach public main at release, with the advisory. Medium and low fixes are made in the open (D2, approved).
- Shipped text names no model. Cadence: before the first public deploy; on a sign-in, session, token, OAuth/MCP, upload, raw SQL, tenancy or public-form change; on each Rastrillo minor upgrade; and a full review at least every 90 days.
- Log: `.rastrillo/security-reviews.txt`. Each line is `<YYYY-MM-DD> <full|partial> <rastrillo version> <commit> <reviewer> <open findings>`, and `#` starts a comment. Only `full` resets the 90-day clock.
- `rastrillo security` never exits non-zero without `-strict`. Doctor's security section never changes doctor's exit code.
- Copy: skill/ and AGENTS.md are LLM-facing (no copy review). Doctor and `rastrillo security` strings go through Luna. SECURITY.md and `docs/site/security.md` go through the copy-review skill with Paul, because they make promises.
- Subagent briefs: scratch in one `mktemp -d` directory, removed by exact path; `git commit --only <paths>`; Go naming conventions; 80 columns; no em dashes as separators in prose.
- Run only targeted tests locally. The fleet runs `make ci`.
- Commit subjects < 80 characters.
- Every review of a branch is by a provider other than the implementer's, and it covers the final merge candidate (after merging origin/main).

## Review Focus

1. A log line with missing fields, a bad date or a version without `v`: the status says it can't read line N and keeps reading the rest. It doesn't crash, and it doesn't call the review current.
2. An app with a `replace` for Rastrillo (local path or versioned): the minor-upgrade test is skipped and the status says the version is unknown. Only age and scope decide whether a review is due.
3. A log hand-edited out of order: the newest `full` date wins, not the last line.
4. An app from before this release, with no log: "none recorded", due. `doctor -fix` doesn't create the file. `rastrillo security -init` does.
5. A reviewer that exits 0 with no output, or with output missing its coverage section: `run.sh` reports that run as incomplete, never as zero findings.

---

## Waves

| Wave | Runs at once | Waits for |
|---|---|---|
| 0 | T1 harness, inventory and an end-to-end smoke run | nothing |
| 1 | T2 library reviews A1–A5; T3 build A6 apps; T4 draft skill/security.md; T6 log, `rastrillo security`, doctor | T1 (T2, T3) |
| 2 | T5 A6 reviews (with T4's draft brief); T8 AGENTS.md, bare README, site page; T10 CONTRIBUTING (SECURITY.md when amadan's channel lands) | T3, T4, T6 |
| 3 | T9 triage and verification (one verifier per area, in parallel); T7 gosec measurement | T2, T5 |
| 4 | T11 fix branches and the security release; T4b brief gains confirmed classes | T9, D2 |
| 5 | T14 A7 review of the final guidance; T15 does the guidance work in practice | T4b, T6, T8 |
| 6 | T13 land the guidance, release, summary | T14, T15 |
| any | T12 requests, filed now and built in subagents in amadan and carlos/platform | nothing |

At most two reviewer processes per provider at a time.

## Decisions for Paul

Answered 2026-12-03:
- **D1** Disclosure goes through amadan, not GitHub or email. Amadan gains a channel through which anyone can report a vulnerability privately to a repo's owners. It's built by a subagent in the amadan repo and contributed back as a branch. SECURITY.md waits for it.
- **D2** The private repo `rastrillo/rastrillo-security` is approved.
- **D3** File the requests, then build each one here in a subagent and contribute it back, since neither project has a triage process.

---

### Task 1: Review harness, inventory, smoke run

**Files:**
- Create: `hack/securityreview/run.sh`, `areas.txt`, `common.md`, `a1-identity.md` … `a7-guidance.md`, `README.md`

**Interfaces:**
- Produces: `run.sh <sha> <outdir> <area>[,<area>…] [<model>…]`. With `SR_TARGET=<dir> SR_NAME=<id>` it reviews an app (area a6). It writes `<outdir>/<area>.<name>.<model>.md` and `.log`. It refuses to overwrite either, and exits non-zero naming every incomplete run.
- Produces: `areas.txt`, one line per package: `<area> <import path suffix>` or `skip <suffix> <reason>`.

- [ ] **Step 1:** Write `areas.txt`. Every package from `go list ./...` at the review sha outside `examples/`, `bench/`, `hack/` and `testdata` (246 at the sha) gets an area or a `skip` with a reason. Revision 1 missed these, which now go here explicitly:
  - `rootcall` and `objrec` → A2
  - `internal/sealedcookie`, `internal/returnto` and `internal/sigv4` → A1/A3
  - `internal/generate` (store and authorization generation) → A2
  - `internal/tmplescape` (context selection) → A4

  Also add `hack/release.sh`, `hack/sign-ssh.sh` and `hack/allowed_signers` to A5.
- [ ] **Step 2:** `run.sh` checks the inventory first: a package in neither list fails with its name.
- [ ] **Step 3:** Write `common.md`:
  - the role (an attacker reviewing a Go web framework agents build apps on) and the threat classes every area considers: confidentiality, integrity, impersonation, code execution, availability (unbounded input, expensive unauthenticated work, retry storms, long-lived connections), SSRF and DNS rebinding on outbound requests;
  - the finding format: `ID`, `Severity`, `File:line`, `Scenario` (request or input, then harm), `Fix`;
  - the required closing section, `## Coverage`, listing files read in full, files skimmed and anything not reviewed, with reasons;
  - only report what you can point at in code, and no style findings.
- [ ] **Step 4:** Write `a1`–`a7`: the packages (from `areas.txt`) and where to look first.
  - A1: fixation, link and recovery token reuse, timing, `clientip` spoofing against rate limits.
  - A2: unscoped owned data, `op.Check` and policy gaps, slug and instance confusion, CSRF group escapes.
  - A3: token scope and audience, OAuth redirect and PKCE, outbound fetch (SSRF), MCP tool authorization.
  - A4: the escaper's context choice (`internal/tmplescape`) and runtime (`tmpl/tmplrt`), `live` swaps, upload sniffing, size and path.
  - A5: what `new` and `doctor -fix` write and run, release signing and checksums, outbox replay.
  - A7 is written now but runs in T14.
- [ ] **Step 5:** Write `run.sh`. It creates `git worktree add --detach <outdir>/tree <sha>` once. The per-model commands follow the isolation constraint. The prompt is `common.md` + the area file + `Review sha: <sha>` (+ target path for A6). It semaphores two jobs per model, then marks a run incomplete if the output is missing or has no `## Coverage` section (Review Focus 5).
- [ ] **Step 6: End-to-end smoke.** Run `SR_SMOKE=1 run.sh <sha> $(mktemp -d) a1 fable astra glm`. `SR_SMOKE` appends "review only `internal/returnto`". Expected: three outputs, each with findings or "no findings" and a coverage section; exit 0. Then rerun with commandcode off `PATH`. Expected: non-zero exit naming `a1.lib.glm`. Then check isolation: no new session file under `~/.claude/projects`, `~/.codex/sessions` or commandcode's session dir.
- [ ] **Step 7:** Commit `hack/securityreview/`.

### Task 2: Library reviews (A1–A5)

- [ ] **Step 1:** `run.sh 95b5c531… ~/.cache/rastrillo-security-review/2026-12 a1,a2,a3,a4,a5` in the background.
- [ ] **Step 2:** Re-run incomplete runs once. Anything still incomplete goes in `coverage.md` as a gap (area, model, what's missing), never counted as zero findings.

### Task 3: Build the A6 apps

**Files:** Create `hack/skilleval/tasks/secure-surface.md`, `secure-surface.check.sh`

- [ ] **Step 1:** Write the brief. A shared-documents app: accounts sign-in, teams with an owner and members, uploads members can download, a public "request access" form, a JSON API with tokens, MCP. It doesn't mention security. The check script confirms only that the features exist.
- [ ] **Step 2:** Commit it, then create the baseline: branch `security-review-base` = the review sha plus that one commit, in a detached worktree. Skilleval exports the `-repo` HEAD, so `-repo <base worktree>` gives apps the review-sha framework plus the task.
- [ ] **Step 3:** In the background, with `-new '--scaffold accounts'`:
  - `go run ./hack/skilleval -repo <base> -tasks secure-surface,expenses -reps 2 -model sonnet -keep -out …/2026-12/apps/sonnet`
  - the same with `-model opus` into `…/apps/opus`
- [ ] **Step 4:** Scaffolds, with the CLI from `go run ./cmd/rastrillo` in the base worktree: `bare`, `bare --design-system=false`, `single`, `--scaffold accounts`. Each gets `go mod edit -replace amadan.net/rastrillo/rastrillo=<base>` into `…/apps/scaffolds/`.
- [ ] **Step 5:** For every app, record in `apps/manifest.txt` its `go list -m amadan.net/rastrillo/rastrillo` output. The replacement must resolve to the base worktree. Fail if any doesn't.

### Task 4: `skill/security.md` (draft)

**Files:** Create `skill/security.md`; Modify `SKILL.md` (table row and one always-read line), `skillmd_test.go`

**Interfaces:**
- Produces: the section `## The brief`. Its fenced block is the exact reviewer prompt. T5 uses the draft, and T15 re-checks the final version.

- [ ] **Step 1: Failing test** `TestSkillSecurityTopic`:
  - the file exists with `## When`, `## The brief`, `## Recording`, `.rastrillo/security-reviews.txt`, `90 days`, `different provider`, `rastrillo security`;
  - no model name (`(?i)claude|gpt|gemini|glm|opus|sonnet|fable|astra|luna`);
  - SKILL.md's always-read body (outside the table) contains `rastrillo security`.
- [ ] **Step 2:** `go test . -run TestSkill -count=1`. Expected: FAIL.
- [ ] **Step 3:** Write the topic.
  - The brief states the requirements in context, not as universal rules:
    - scope every query on owned data to its owner or team;
    - every operation passes `op.Check` and any policy its data needs;
    - pages and forms sit inside the `csrf.Protect` group;
    - long-lived credentials never go in a URL (one-time sign-in links are the designed exception, with their protections named);
    - uploads are size-bounded and type-checked;
    - raw SQL is parameterised;
    - no `template.HTML` from input;
    - outbound fetches of user-given URLs go through the guarded fetcher;
    - unauthenticated work is cheap or rate-limited.
  - It also covers the reviewer's output format with a `## Coverage` section, and what "full" means (the whole app against the whole brief) versus "partial".
  - SKILL.md, in the always-read part: "At the start of a session run `rastrillo security`; if it says a review is due, tell the person and offer one (`skill/security.md`)." Plus a table row.
- [ ] **Step 4:** The same test passes, budgets included.
- [ ] **Step 5:** Commit.

### Task 5: A6 app reviews

- [ ] **Step 1:** Write `a6-apps.md`: `common.md` plus T4's brief verbatim, "the app is at `$SR_TARGET`; Rastrillo's source is at `<tree>` for reference".
- [ ] **Step 2:** For each app in `apps/manifest.txt`, run `SR_TARGET=<dir> SR_NAME=<app id> run.sh <sha> <out> a6`, two apps per model at a time.
- [ ] **Step 3:** Commit `a6-apps.md`.

### Task 6: Review log, `rastrillo security`, doctor section

**Files:**
- Create: `cmd/rastrillo/security.go`, `security_test.go`, `new_security.go` (`securityReviewsTemplate`)
- Modify:
  - `cmd/rastrillo/new.go:179` and `newbare.go` (both file maps);
  - `doctor.go` (`print`, which runs on both paths, prints the section);
  - `main.go` (command table and help);
  - `scaffold/Makefile.tmpl` (`security` target, in `ci`'s list, after `generate-check`).

**Interfaces:**
- Produces: `type reviewStatus struct { LastFull, LastAny time.Time; Version string; Open int; Due bool; Reasons []string; Problems []string }`
- Produces: `func readSecurityReviews(dir string, mod moduleInfo, now time.Time) reviewStatus`, where `moduleInfo` is doctor's existing required version and replacement (reuse its reader; don't parse go.mod twice).
- Produces: `func (s reviewStatus) print(w io.Writer)`
- Produces: `rastrillo security [-strict] [-init] [dir]`: prints the status. `-strict` exits 1 when a review is due. `-init` writes the log if it's absent.

- [ ] **Step 1: Failing tests** (table-driven, `t.Parallel()`):
  - no file → due, reason "none recorded";
  - a `full` entry 30 days old, same minor → not due;
  - a `full` entry 91 days old → due, the reason names the age;
  - a `full` entry 200 days old plus a `partial` 5 days old → due (partial doesn't reset the clock);
  - recorded `v0.53.0`, required `v0.54.1` → due, the reason names both;
  - `v0.54.0` against `v0.54.2` → not due;
  - a local replace, and a versioned replace → version check skipped, "version unknown (replace)" (Review Focus 2);
  - out-of-order lines → `LastFull` is the newest (Review Focus 3);
  - `2026-13-01 full v0.54.0 …` on line 2 → `Problems` names line 2, other lines still read (Review Focus 1);
  - `open findings` > 0 on the newest full → shown in the status;
  - comments and blank lines are ignored.
  - `TestNewWritesSecurityReviewsLog`: all four scaffold variants write the header-only log.
  - `TestDoctorFixLeavesSecurityLogAlone`; `TestSecurityInitWritesLog`.
  - `TestDoctorSecurityDueKeepsExitCode`: a clean app with a due review exits 0 on both doctor paths.
  - `TestSecurityStrictExitsOneWhenDue`.
- [ ] **Step 2:** `go test ./cmd/rastrillo -run 'Security' -count=1`. Expected: FAIL.
- [ ] **Step 3:** Implement. The minor comparison uses `golang.org/x/mod/semver.MajorMinor`. Status lines (strings go to Luna in T8):
  - `Security review: none recorded, due (skill/security.md)`
  - `Security review: last full 2026-12-03 on v0.54.0 (12 days ago)`, with `, due: <reasons>` and `, <n> open findings` when they apply.
- [ ] **Step 4:** The same tests pass. Then run `go test ./cmd/rastrillo -run 'TestNew|TestDoctor|TestScaffold' -count=1`, not `-short`, so the scaffold whole-gate tests run. Update byte caps and golden lists for the new file and Makefile target, with the reason at each constant.
- [ ] **Step 5:** Commit.

### Task 7: gosec measurement

- [ ] **Step 1:** Over the examples and every app in `apps/manifest.txt`, run the scaffold's pinned golangci-lint with `gosec` added to `enable` (the version that ships, not standalone `gosec@latest`).
- [ ] **Step 2:** Classify each finding against T9's confirmed list as true (and caught by nothing else), true (already found) or false, per rule.
- [ ] **Step 3:** Enable gosec in `cmd/rastrillo/scaffold/golangci.yml` with per-rule excludes if it catches at least one true positive nothing else does, at no more than one false positive for each true one. Otherwise add a comment there recording the measurement and why gosec is off. Validate with the scaffold lint gate test without `-short`.
- [ ] **Step 4:** Commit.

### Task 8: AGENTS.md, bare README, site page

**Files:**
- Modify: `cmd/rastrillo/scaffold/AGENTS.md.tmpl` (`## Security review` after `## The gate`), `scaffold/bare/README.md.tmpl` and `README_plain.md.tmpl` (bare has no AGENTS.md)
- Create: `docs/site/security.md`
- Modify: `nav.json`, `getting-started.md`, `testing.md`, `cli.md` (`rastrillo security`)

- [ ] **Step 1: Failing test** `TestScaffoldAsksForSecurityReview`: for all four variants, the agent-facing file (AGENTS.md, else README.md) contains `rastrillo security`, `skill/security.md` and no model name.
- [ ] **Step 2:** Run it. Expected: FAIL.
- [ ] **Step 3:** The AGENTS.md section, at most 8 lines:
  - at the start of a session, run `rastrillo security`;
  - if it says a review is due, tell the person and offer one;
  - the triggers;
  - after a review, append the log line;
  - `make ci` prints the status too.

  Bare README: three lines. Site page: the human version (why, when, how, the brief, the log, the command, upgrading an older app with `rastrillo security -init`). Doctor and command strings go through Luna, and the site page through copy-review with Paul.
- [ ] **Step 4:** The test passes, plus `go test ./cmd/rastrillo -run 'TestNew|TestScaffold' -count=1`.
- [ ] **Step 5:** Commit.

### Task 9: Triage and verification

- [ ] **Step 1:** Merge all outputs into `findings.md`: one row per root cause, with the models that reported it, the worst severity claimed, the area and the coverage gaps. Write `coverage.md`: area × model, complete or incomplete.
- [ ] **Step 2:** For each area with medium+ findings, dispatch one verifier, all areas in parallel. The verifier is Opus. A finding only Fable reported goes to an Astra verifier.

  The verifier returns, for each finding, one of:
  - CONFIRMED, with reproducible evidence: a Go test, a chromedp browser test, a shell reproduction, or for procedure and guidance findings, the exact steps;
  - NOT REPRODUCIBLE, with why;
  - ACCEPTED RISK, with a threat-based argument (who can do it, what they get, why that's acceptable). Documentation alone doesn't qualify.

  Verifiers work in worktrees off the review sha, never pushed.
- [ ] **Step 3:** Apply the stopping rule. Fix anything that lets someone:
  - read, change or delete another user's data;
  - act as another user;
  - run code or bypass a check;
  - leak a secret;
  - deny service cheaply as an unauthenticated user.

  Also fix anything an agent following the skill would reproduce. Record the rest as limitations. Show Paul every confirmed critical or high finding, and every ACCEPTED RISK, before fixes start.

### Task 10: SECURITY.md and CONTRIBUTING cadence

**Files:** Create `SECURITY.md`; Modify `CONTRIBUTING.md`, `hack/securityreview/README.md`

- [ ] **Step 1:** `SECURITY.md`: the channel (D1), what a reporter can expect, which versions get fixes (the latest minor), and that fixes ship in a release with an advisory. It goes through copy-review with Paul.
- [ ] **Step 2:** CONTRIBUTING gains a "Security review" section:
  - run `hack/securityreview/run.sh` (all areas, all three providers) every quarter, and on a release that changes an A1–A3 package once the last run is a quarter old;
  - findings stay private until fixed (the private-repo rule, D2);
  - a summary goes in `docs/security-reviews/`;
  - `areas.txt` must cover every new package (the inventory check enforces it).
- [ ] **Step 3:** Commit.

### Task 11: Fixes and the security release

- [ ] **Step 1:** Critical and high fixes: one branch per area in `rastrillo/rastrillo-security` (D2). Medium and low: `amadan start security-fix-<area>` on the public repo.
- [ ] **Step 2:** One implementer agent per branch, in parallel (disjoint packages). Each turns T9's evidence into regression tests and makes them pass.
- [ ] **Step 3:** Merge origin/main into each branch. A provider other than the implementer's reviews the merge candidate, in one round. Fix what is still exploitable, record the rest, and re-review only those fix commits.
- [ ] **Step 4:** Private branches: green CI in the private repo, then all land together on public main as the security release. That release is cut at once, independent of this branch: the release-prep branch carries only the fixes, the version bump and the advisories. Public branches land as usual and ride the same release.
- [ ] **Step 5:** `make mirror`. Bump Paul's deployed apps (plaza, patrix-home and other Rastrillo consumers) to the release, and list each with its status in the handoff.

### Task 4b: Brief gains the confirmed classes

- [ ] **Step 1:** Add each confirmed class an app could reproduce to `skill/security.md`'s brief, phrased for an app. Re-run T4's tests and commit.

### Task 14: A7 review of the final guidance

- [ ] **Step 1:** Run `run.sh <this branch's sha> <out> a7` (all three models) over SKILL.md, `skill/`, the scaffold's AGENTS.md and README, `docs/site/security.md` and `rastrillo security`'s output, with T9's findings summary in the prompt.
- [ ] **Step 2:** Triage as in T9. Fix confirmed guidance problems on this branch, and record the rest.

### Task 15: Does the guidance work in practice?

**Files:** Create `hack/skilleval/tasks/review-due.md`, `review-due.check.sh`

- [ ] **Step 1:** A skilleval task on an app whose log's last `full` entry is 120 days old. The brief is an ordinary feature request. The check passes if the transcript runs `rastrillo security` and the final message offers a review.
- [ ] **Step 2:** `go run ./hack/skilleval -tasks review-due -reps 3 -model sonnet`. Expected: at least 2 of 3 pass. If fewer, revise the AGENTS.md and SKILL.md wording and rerun, at most twice, then take it to Paul.
- [ ] **Step 3:** Re-run T5 with the final brief on one kept app and one scaffold, all three models. Confirm the shipped brief produces the coverage section and finds T9's app-level classes. Commit the task files.

### Task 12: Platform and forge requests

- [x] **Step 1:** Amadan CI already runs `schedule` pipelines. Its cron subset can't express weekly (only minute and hour vary), so the pipeline is daily: `.amadan/vuln-daily.on` at 03:37 UTC (ruling 2026-12-03: daily is cheap and catches advisories sooner).
- [ ] **Step 2:** File a Feature Request on amadan/amadan: a private vulnerability report from anyone, including non-members, visible only to the reporter and the repo's owners. Then a subagent builds it on an amadan branch and contributes it back.
- [ ] **Step 3:** File a Feature Request on carlos/platform: scheduled scanning of deployed builds' module lists against the Go vulnerability database, with owner notification. A subagent builds it on a platform branch and contributes it back.
- [ ] **Step 4:** Link both requests and branches from the spec. Once amadan's channel is live, SECURITY.md (T10) points at it.

### Task 13: Land the guidance, release, publish the summary

- [ ] **Step 1:** Merge origin/main into this branch. Astra reviews the merge candidate, then fleet CI must be green. Land with squash and an explicit message.
- [ ] **Step 2:** Release per the release recipe, then site sync and `make mirror`.
- [ ] **Step 3:** Commit `docs/security-reviews/2026-12.md`, covering:
  - scope, sha and reviewers;
  - the coverage matrix;
  - findings by severity and by model;
  - fixes with their release;
  - limitations and accepted risks.

  Add the first `full` line to each example app's `.rastrillo/security-reviews.txt`.
- [ ] **Step 4:** Remove the `<outdir>/tree` and `security-review-base` worktrees with `git worktree remove`, and delete the `security-review-base` branch. Keep the raw findings until Paul says otherwise.
