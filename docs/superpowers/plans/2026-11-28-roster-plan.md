# Roster carries the account's plan: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a root's signed roster snapshot can say which plan the account
is on and when it last lapsed, and the instance stores and exposes both,
as it does the custom origin.

**Architecture:** Two optional snapshot fields beside `Origin`, stored
with the sequence in `roster_state`, read through the receiver and at boot,
with an `OnPlan` hook that fires after a change. Built exactly as `Origin`
was (`roster/origin.go`, `migrations/0002_roster_origin.sql`).

**Tech Stack:** Go, rastrillo `roster`, `handoff/handofftest`, `migrate`.

**Spec:** patrix/patrix `docs/superpowers/specs/2026-11-27-paid-plans-design.md`
§5.4 (on branch `paid-plans` of patrix/patrix; Paul approved
2026-11-27). Design step 1 of §7.

## Global Constraints

- The repo's own AGENTS.md and the amadan skill
  (`.claude/skills/amadan/SKILL.md`): atomic commits on branch
  `paid-plans`, describe the branch, never merge, tag or release.
- `skill/code.md` and `rastrillo budget code` clean for touched files;
  every public symbol documented (the docsite check); reference pages in
  `docs/site/reference/` updated; a CHANGELOG entry under an unreleased
  heading.
- Wire compatibility: an empty `Plan` and a zero `LapsedAt` are left out
  of the token, so a snapshot without them has the same bytes as today;
  `Verify` already refuses unknown fields, so instances must upgrade
  before a root sends either (say so in the docs, as for `Origin`).
- `Plan` is empty or a name of 1 to 64 characters, lower-case letters,
  digits and inner hyphens. `LapsedAt` is Unix seconds, ≥ 0, never after
  `IssuedAt` + 300 (a root's clock may be slightly ahead). Anything else
  is `ErrClaims` at `Sign` and `Verify`.
- Field names on the wire: `plan`, `lapsed_at`.

## Review Focus

1. A snapshot from an old root (no plan fields) after one that set a plan
   clears the plan: the instance reads "no plan" (empty, zero). Pin it
   (`TestSnapshotWithoutPlanClearsIt`).
2. A replayed or older snapshot never changes the stored plan (the
   sequence rule holds for it as for members; `TestOlderSnapshotKeepsPlan`).
3. `OnPlan` fires once per change, not on retries or repeats, and only in
   the process that applied it (as `OnOrigin`).

---

### Task 1: plan and lapse in the snapshot, the store and the receiver

**Files:**
- Modify: `roster/token.go` (fields, checks), `roster/receiver.go`
  (Config.OnPlan, store with the sequence), `roster/record.go` (if the
  state row is written there)
- Create: `roster/plan.go`, `roster/plan_test.go`,
  `roster/migrations/0003_roster_plan.sql` (via the repo's migration
  tooling if it has one for sets; else hand-written as 0002 was)
- Modify: `handoff/handofftest` (a helper that signs a snapshot with a
  plan and lapse date), `docs/site/reference/roster.md`,
  `docs/site/reference/handofftest.md`, `CHANGELOG.md`

**Interfaces:**
- Produces:
  ```go
  // in roster.Snapshot
  Plan     string `json:"plan,omitempty"`
  LapsedAt int64  `json:"lapsed_at,omitempty"`

  type Plan struct {
      Name     string    // "" when the root named none
      LapsedAt time.Time // zero when it never lapsed or holds a paid plan
  }
  func (r *Receiver) Plan(ctx context.Context) (Plan, error)
  func StoredPlan(ctx context.Context, db *sql.DB) (Plan, error)
  // Config.OnPlan runs after a snapshot that changes Plan or LapsedAt is
  // applied and answered, in the process that applied it.
  OnPlan func(previous, next Plan)

  // handofftest
  func (r *Root) RosterPlan(t testing.TB, audience string, sequence int64,
      state roster.State, plan string, lapsedAt time.Time,
      members ...roster.Member) string
  ```

- [ ] **Step 1: tests** in `roster/plan_test.go` and `token_test.go`:
  `TestSignVerifyPlanRoundTrip`; `TestPlanLeftOutWhenEmpty` (a snapshot
  with no plan signs to the same bytes as before this change: compare
  with a golden or with a snapshot built without the fields);
  `TestPlanNameRefused` (uppercase, 65 chars, leading hyphen →
  `ErrClaims`); `TestLapsedAtRefused` (negative; after IssuedAt+300);
  `TestReceiverStoresPlan` (apply → `Plan(ctx)` and `StoredPlan`);
  `TestSnapshotWithoutPlanClearsIt`; `TestOlderSnapshotKeepsPlan`;
  `TestOnPlanFiresOnceOnChange` (change → once; same snapshot retried →
  not; a later snapshot with the same plan → not);
  `TestOldReceiverRefusesPlan` (an `Origin`-era verifier: covered by
  `Verify` refusing unknown fields; assert `ErrMalformed`/whichever the
  current code returns).
- [ ] **Step 2:** run `go test ./roster/ ./handoff/...`: FAIL.
- [ ] **Step 3:** implement, following `origin.go` and
  `0002_roster_origin.sql`.
- [ ] **Step 4:** PASS; `rastrillo budget code` clean for touched files;
  docsite check (the repo's command for undocumented symbols) clean.
- [ ] **Step 5:** commit "roster: snapshots carry the account's plan and
  lapse date"; push; `amadan branch describe rastrillo/rastrillo
  paid-plans -summary …`.
