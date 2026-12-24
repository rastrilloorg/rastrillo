# Security review harness

`run.sh` has three reviewer models read Rastrillo at one commit, one
review area at a time, and collects what they find. It is how the
quarterly security review runs. CONTRIBUTING.md says when to run it,
what stays private until it is fixed, and where the summary goes
(`docs/security-reviews/`).

    hack/securityreview/run.sh <sha> <outdir> <area>[,<area>...] [<model>...]

- `<sha>` is the commit under review. The reviewers read a detached
  checkout of it at `<outdir>/tree`, never your working tree. run.sh
  makes it, or reuses one only if it is the top of a clean checkout
  detached at `<sha>`.
- `<outdir>` holds the results. It must be mode 0700 (run.sh creates
  it so). Raw findings are embargoed: every outdir, smoke runs
  included, goes under `~/.cache/rastrillo-security-review/<yyyy-mm>/`,
  never in the repo or a shared temp directory.
- `<area>` is `a1` to `a7`; see the table below. Several can be given
  with commas, each once.
- `<model>` is any of `fable`, `astra` and `glm`; all three by default.

Each run writes `<outdir>/<area>.<name>.<model>.md` (the review) and
`.log` (the reviewer's own output, and `run.sh: exit <status>` last).
`<name>` is `lib` for the library. The prompt each area got is kept
beside them as `<area>.<name>.prompt`.

run.sh will not overwrite an existing `.md` or `.log`. It exits 0 only
if every run finished: the reviewer exited 0 and its review has a
`## Coverage` heading, exactly that, with something under it.
Otherwise it exits 1 and names each incomplete run, such as
`a1.lib.glm`. A review with no coverage section is
incomplete, never "no findings". Rerun just that one with a model
argument after moving its files aside.

When you are done, remove the checkout with
`git worktree remove <outdir>/tree`.

## Reviewing an app

    SR_TARGET=<app dir> SR_NAME=<id> hack/securityreview/run.sh \
        <sha> <outdir> a6

fable and astra start in the app's directory; glm starts in a
workspace of its own (see Isolation). All three can read the app and
the Rastrillo checkout. Results are `a6.<id>.<model>.md`. `<id>` may
only hold letters, digits, `_` and `-`; run.sh turns each `/` into `-`,
so `SR_NAME=opus/head/expenses/1` gives `a6.opus-head-expenses-1.*`.

## Reviewing the guidance

    SR_FINDINGS=<file> hack/securityreview/run.sh <sha> <outdir> a7

A7 runs after A1 to A6 are triaged. `<file>` holds their confirmed
findings; run.sh appends it to the a7 prompt and refuses a7 without
it. Keep the file in the embargoed directory too.

## Areas

`areas.txt` places every package `go list -tags browser ./...` finds (outside
`examples/`, `bench/`, `hack/` and testdata) in an area, or skips it
with a reason. run.sh checks this before it starts: a new package in
neither list stops the run with its name, so add a new package to
`areas.txt` in the change that creates it. `TestEveryPackageHasAnArea`
fails until you do. The prompt for an area is
`common.md`, then the area's brief, then the paths `areas.txt` gives it.

| Area | Brief | What it covers |
|---|---|---|
| a1 | `a1-identity.md` | sign-in, sessions, second factors, rate limits |
| a2 | `a2-authorization.md` | scoping, operations, CSRF, tenancy, storage |
| a3 | `a3-api.md` | API, tokens, OAuth, OIDC, MCP |
| a4 | `a4-rendering.md` | template escaping, ui, live, forms, uploads |
| a5 | `a5-supply-chain.md` | outbox, jobs, the CLI, scaffold, release |
| a6 | `a6-apps.md` | one app, with `SR_TARGET` |
| a7 | `a7-guidance.md` | skill, docs; runs after A1 to A6 are triaged |

## Isolation

Each reviewer can read but not write, run commands that change
anything, or keep a session:

- fable: `claude -p --tools Read,Grep,Glob --no-session-persistence
  --strict-mcp-config`
- astra: `codex exec -s read-only --ephemeral`
- glm: `commandcode -p --permission-mode plan --no-session --no-skills`.
  Use commandcode 1.100.3 or later: 1.36 does not know GLM 5.4.

commandcode needs two workarounds:

- **Where glm may read.** `commandcode -p` checks every path a tool
  touches against its workspace and ignores `--add-dir` when it does;
  the first denied read ends the run, with exit 0 and whatever glm last
  said as its answer. So each glm run starts in an empty directory,
  `<outdir>/.<area>.<name>.glm.workspace`, whose
  `.commandcode/settings.json` lists what it may read
  (`permissions.additionalDirectories`): the checkout, the app for a6,
  Go's source and the module cache. glm runs with
  `--output-format json`; run.sh takes the result line's `finalText` as
  the review and counts any stop reason but `end_turn` as incomplete,
  logging it with the input of every denied tool call.
- **Stubs.** commandcode 1.100.3 has no way to stop `-p --no-session`
  writing a two-file stub per run under
  `~/.commandcode/projects/<working dir>/`: `<id>.meta.json`
  (`"entrypoint": "print"`) and `<id>.checkpoints.jsonl` holding the
  prompt's first line (cut at about 120 characters) and no messages.
  Every prompt starts `# Run <id> <area>: ...`, with an ID new to each
  invocation, so a stub says which run made it. When a glm run ends, or
  run.sh is interrupted, run.sh removes by exact path the stubs naming
  that run, the workspace's project directory, and the workspace.
  Anything else, such as a transcript, is left in place, named in the
  run's log, and the run is incomplete.

None of the three leaves a transcript.

The prompt goes to each reviewer on stdin, read from the prompt file in
`<outdir>`; nothing else is on stdin. All three CLIs would also take
it as a command-line argument (`claude -p "<prompt>"`,
`codex exec "<prompt>"`, `commandcode -p "<prompt>"`), but on a shared
machine an argument is readable by every user in `/proc/<pid>/cmdline`,
and the a7 prompt carries embargoed findings. So stdin it is, for all
three.

Run run.sh with any agent sandbox turned off: the reviewer CLIs bring
their own, and codex cannot start its sandbox inside another. run.sh
checks the checkout is unchanged after the runs. Interrupting run.sh
(INT or TERM) stops the reviewers it started and nothing else.

## Settings

- `SR_SMOKE=1` asks for a review of `internal/returnto` only, to check
  the harness end to end cheaply. `0` or unset is a full review; any
  other value is refused. Put the smoke outdir under the embargoed
  directory too, such as
  `~/.cache/rastrillo-security-review/<yyyy-mm>/smoke/<n>`.
- `SR_TIMEOUT` caps each run (default `2h`).
- `SR_MAX_TURNS` caps glm's turns (default 200).

Two runs per model go at once; the three models run side by side.
