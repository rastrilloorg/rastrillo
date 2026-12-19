# Advisory Page Weight Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In an app, a page over its first-load limit is reported, not
failed, unless `budgets.txt` has a `weight *` record; Rastrillo's own
CI stays strict.

**Architecture:** `budgetfile` learns `weight * <bytes> <reason>`
(`File.EveryPage`). `perftest`'s `firstLoadBudget` gains `advisory` and
`everyPage`; `Screens` builds an advisory budget unless the app has
`weight *`, while `FirstLoad` (the framework's own shell test) stays
strict. An advisory walk prints each over-weight page and one summary
line. The scaffold gate test fails on that summary line, so a fresh
app must still fit the defaults.

**Tech Stack:** Go, `perf/perftest`, `internal/budgetfile`,
`cmd/rastrillo` scaffold tests, Markdown docs.

**Spec:** `docs/superpowers/specs/2026-11-24-advisory-page-weight-design.md`

## Global Constraints

- Work in `/home/paulca/amadan.net/rastrillo/rastrillo-advisory-page-weight`
  on branch `advisory-page-weight`. Run git unsandboxed.
- Code: 80 columns, Go naming conventions, comments only say why.
- Local tests need `GOFLAGS=-mod=mod`. Run only targeted `-run` tests
  locally; scaffold gate tests and full suites run on CI.
- Commit with `amadan commit`, subject under 80 characters, body ending
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- New and changed user-facing strings (messages, docs, CHANGELOG) are
  reviewed by Luna (`codex exec -m gpt-6-luna`, sandbox off) in Task 4;
  the drafts below are drafts. No em dashes as separators.
- Unchanged: the 16 kB and other framework limits, slicing, timing
  budgets, the hook-against-slice check (fails everywhere), the "lower
  it" (under 60% of a record) and "no such screen" record rules.

## Review Focus

1. An app upgrading with per-page records and no `weight *`: each record
   still fails its page when over, and a record for a page now under
   16 kB is not told to go (Task 2 tests).
2. `weight *` and a per-page record for the same page: the page's
   record decides (Task 2).
3. A live page, or one loading a component script, under `weight *`:
   the ceiling is flat, with no `live.js` or component allowance (Task 2,
   live-page test).
4. A malformed `weight *` line (zero, a unit, no reason, a second one)
   is a parse error with its line number (Task 1).
5. A page linking the whole `tokens.css` in an advisory app: its line
   still says how to link the slice (Task 2).

---

### Task 1: `weight *` in budgets.txt

**Files:**
- Modify: `internal/budgetfile/budgetfile.go` (`File`, `addWeight`,
  the `want:` text)
- Test: `internal/budgetfile/budgetfile_test.go`

**Interfaces:**
- Produces: `File.EveryPage *Weight`, nil when absent, with
  `Screen == "*"`, `Limit`, `Line`, `Reason` set.

- [ ] **Step 1: Write the failing tests**

In the existing parse test's input add a line
`weight *                   24000      the design loads light.js everywhere`
and assert `f.EveryPage` is `{Screen: "*", Limit: 24000, Line: <its
line>, Reason: "the design loads light.js everywhere"}`, and that
`f.Weights` has no `"*"` key. Add to the malformed-lines table:

```go
"weight every page zero":      "weight * 0 why",
"weight every page unit":      "weight * 24kB why",
"weight every page no reason": "weight * 24000",
"weight every page twice": "weight * 24000 why\n" +
	"weight * 25000 why",
```

- [ ] **Step 2: Run and see them fail**

Run: `GOFLAGS=-mod=mod go test ./internal/budgetfile/ -run 'Parse|Malformed|Refuse'`
(use the names the file's tests actually have). Expected: FAIL, `*` is
refused as a pattern.

- [ ] **Step 3: Parse `weight *`**

In `addWeight`, when `fields[1] == "*"`, read `fields[2]` as the bytes
and the reason from index 3, with the same positive-number error; a
second one is `second weight * record`. The `want:` text becomes
`want: weight <METHOD> <pattern> <bytes> <reason>, or weight * <bytes> <reason>`.

- [ ] **Step 4: Run and see them pass**

Same command. Expected: PASS.

- [ ] **Step 5: Commit**

`amadan commit -m "budgetfile: read a weight * record for every page"`

### Task 2: Screens reports weight unless the app opts in

**Files:**
- Modify: `perf/perftest/firstload.go` (`firstLoadBudget`,
  `withRecords`, `checkFirstLoad`, `weighPage`, the `firstLoadBudget`
  comment)
- Modify: `perf/perftest/firstload_report.go` (`reportWeight`,
  `staleRecord`, messages)
- Modify: `perf/perftest/screens.go` (`screens` uses `appBudget`)
- Modify: `perf/perftest/file.go` (package comment: weight fails only
  where asked)
- Test: `perf/perftest/firstload_test.go`

**Interfaces:**
- Consumes: `budgetfile.File.EveryPage` (Task 1).
- Produces:
  - `firstLoadBudget.advisory bool` (zero value strict, so
    `frameworkBudget` and every existing test stay strict) and
    `firstLoadBudget.everyPage *budgetfile.Weight`.
  - `withRecords` also sets `everyPage` from `file.EveryPage`.
  - `func appBudget(file *budgetfile.File) firstLoadBudget`:
    `withRecords(frameworkBudget, file)` with
    `advisory = file.EveryPage == nil`. `screens` passes it to
    `checkFirstLoad`; `FirstLoad` keeps `withRecords` and stays strict.
  - `reportWeight` and `weighPage` return `(total int, over bool)`.
  - The summary line starts `first-load weight: ` (Task 3 matches it).

A page's limit, first match wins: its own record; `everyPage`, flat,
reason `its weight * record, <FileName> line <n>`; the shell default
as today. Draft messages:

```go
everyPageLimitMsg = "its weight * record, %s line %d"
// The advisory per-page line is overMsg plus why and note, no hint.
overSummaryMsg = "first-load weight: %d of %d pages over budget, " +
	"heaviest %s at %d bytes; this is advice: to fail the build " +
	"over weight, add `weight * <bytes> <reason>` to %s"
```

`staleRecord`: "lower it" as today. "Delete the record" only when not
advisory, comparing against `everyPage.Limit` if set, else the shell
limit.

- [ ] **Step 1: Write the failing tests**

Use `checkOne`, `reported(t)` (call it before `checkOne`), `site`,
`page`, `commentSheet`, `livePage`, `slicedSite` as the file does; a
16500-byte slice is over 16000. Let `advised := frameworkBudget;
advised.advisory = true`, and `every(limit, line)` build a
`*budgetfile.Weight{Screen: "*", ...}`.

- `TestAnOverweightPageIsReportedWhenAdvisory`: `advised`, one page
  over. `recorder.failed` is false; a reported line starts
  `GET /orders: `, contains `over its 16000-byte budget` and
  `its largest files are`; a reported line starts
  `first-load weight: 1 of 1 pages over budget, heaviest GET /orders at`.
- `TestTheSummaryNamesTheHeaviestPage`: `advised`, `/a` at 16500 and
  `/b` at 18000. Summary contains `2 of 2 pages` and `heaviest GET /b`.
- `TestNoSummaryWhenEveryPageFits`: `advised`, one page at 12000. No
  reported line starts `first-load weight:`.
- `TestAnEveryPageRecordFailsAPageOverIt`: strict, `everyPage` 16200
  line 3, page at 16500. One error containing
  `its weight * record, .rastrillo/budgets.txt line 3`.
- `TestAnEveryPageRecordRaisesTheLimit`: `everyPage` 20000, page at
  16500. No failure.
- `TestAnEveryPageRecordIsFlatForALivePage`: `everyPage` 24000, a
  `livePage` over 24000 but under the live limit. Fails, citing the
  `weight *` record.
- `TestAPageRecordBeatsTheEveryPageRecord`: `everyPage` 20000,
  `records["GET /orders"]` 16100 line 4, page at 16500. Fails citing
  line 4.
- `TestAPageRecordStillFailsItsPageWhenAdvisory`: `advised` with that
  record. Fails.
- `TestARecordForALightPageIsKeptWhenAdvisory`: `advised`, record 20000,
  page at 15000. No failure.
- `TestARecordUnderTheEveryPageLimitMustGo`: strict, `everyPage` 20000,
  record 21000, page at 15000. One error containing `delete the record`.
- `TestAnUnslicedPageIsToldHowToSliceWhenAdvisory`: `advised`, the
  unsliced page from `TestAnUnslicedPageKeepsTheOldLimitAndSaysHowToSlice`.
  No failure; its reported line contains the `PagesConfig.Assets` hint.
- `TestAMissingHookFailsWhenAdvisory`: `TestAHookWithoutRulesInItsSliceFails`
  with `advised`. Still fails.
- `TestAnAppIsAdvisedUnlessItHasAWeightStarRecord`: `appBudget` of a
  parsed empty file is advisory; of `weight * 20000 why` is not, with
  `everyPage.Limit == 20000`.

- [ ] **Step 2: Run and see them fail**

Run: `GOFLAGS=-mod=mod go test ./perf/perftest/ -short -run 'Advisory|Summary|EveryPage|PageRecord|LightPage|AdvisedUnless|MissingHook'`
Expected: FAIL to compile (`advisory`, `everyPage`, `appBudget`).

- [ ] **Step 3: Implement**

As in Interfaces. `checkFirstLoad` keeps the weighed count and the
heaviest over page, and reports the summary after the loop when
advisory and anything was over. When advisory, an over page goes to
`report`, not `t.Errorf`.

- [ ] **Step 4: Run the package's first-load tests**

Run: `GOFLAGS=-mod=mod go test ./perf/perftest/ -short -run 'FirstLoad|Page|Record|Hook|Slice|Budget|Advis|Summary'`
Expected: PASS, the existing tests unchanged.

- [ ] **Step 5: Commit**

`amadan commit -m "perftest: report page weight unless the app has weight *"`

### Task 3: A fresh app still fits the defaults

**Files:**
- Modify: `cmd/rastrillo/new_scaffold_test.go` (`scaffoldGate`)
- Modify: `cmd/rastrillo/scaffold/perf_test.go.tmpl` (comment above
  `TestPerfScreens`)
- Modify: `cmd/rastrillo/scaffold/AGENTS.md.tmpl` (the Budgets bullet)

**Interfaces:**
- Consumes: the summary prefix `first-load weight: ` (Task 2).

- [ ] **Step 1: Fail the scaffold gate on the summary**

After `make` succeeds in `scaffoldGate`, fail if the output contains
`first-load weight: `, with a comment that an app only hears about
weight but Rastrillo's own scaffolds must fit the defaults, so every
`scaffoldGate` caller holds a fresh app to them.

- [ ] **Step 2: Reword the template comment and the AGENTS.md bullet**

`perf_test.go.tmpl`: every GET screen is held to 150ms, a new route
fails until measured or recorded, and page weight is reported, failing
only with a `weight` record. `AGENTS.md.tmpl` Budgets bullet: add that
page weight (16 kB of framework CSS and JS) is reported, not failed,
unless `budgets.txt` has `weight *`. If a scaffold size cap or golden
test fails, fit the wording to it; don't raise a cap.

- [ ] **Step 3: Run the template tests**

Run: `GOFLAGS=-mod=mod go test ./cmd/rastrillo/ -short -run 'New|Scaffold|Template|AGENTS'`
Expected: PASS. The gate tests themselves run on CI.

- [ ] **Step 4: Commit**

`amadan commit -m "Hold fresh scaffolds to the weight defaults"`

### Task 4: Docs, CHANGELOG and copy review

**Files:**
- Modify: `docs/site/testing.md` (perf lane section, `budgets.txt`
  records, the stale-record paragraph)
- Modify: `docs/site/reference/perftest.md` (FirstLoad section, the
  example line, "When it fails")
- Modify: `skill/screens.md` (Tests and budgets)
- Modify: `CHANGELOG.md` (`## Unreleased`)
- Modify: messages in `perf/perftest/firstload_report.go` and their
  tests, if review changes them

- [ ] **Step 1: Write the docs**

Say: `make perf` reports each page over its limit and a summary, and
does not fail; `weight * <bytes> <reason>` holds every page to that
many bytes, flat; a per-page record holds its own page and beats
`weight *`; `FirstLoad` called directly still fails; the hook check
fails everywhere. CHANGELOG under Unreleased, first: page weight no
longer fails an app's build unless it has a `weight *` record, and
apps may delete weight records they added only to pass.

- [ ] **Step 2: Copy review with Luna**

Send every new or changed string (Task 2's messages, Task 3's comment
and bullet, this task's prose) to Luna with the house style rules.
Apply its edits; update test assertions that quote changed text.

- [ ] **Step 3: Run the touched tests and doc checks**

Run: `GOFLAGS=-mod=mod go test ./perf/perftest/ ./internal/budgetfile/ -short`
and `GOFLAGS=-mod=mod go test ./... -short -run 'Doc|Skill|Changelog'`.
Expected: PASS (a skill size budget may need the wording trimmed).

- [ ] **Step 4: Commit**

`amadan commit -m "Docs: page weight is advice unless an app opts in"`

### Task 5: Land

- [ ] Push; update the branch description and tasks.
- [ ] `amadan ci status rastrillo/rastrillo -branch advisory-page-weight`
  until it settles; if main moved, merge `origin/main` and re-run.
- [ ] Ask Paul before merging. Land with `amadan branch merge
  rastrillo/rastrillo advisory-page-weight -squash -expect <full sha>
  -message "<subject under 80>\n\n<why>"`, then `make mirror`.
