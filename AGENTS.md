# Working in this repository

## This project lives on amadan

`https://amadan.net/rastrillo/rastrillo` is where the work is: branches,
discussions, tasks, review and the prompt ledger. The GitHub remote is a
**mirror**. Nothing lands there, nothing is reviewed there, nothing is
opened there — no PRs, no issues, no `gh` anything.

The house rules for working here are the `amadan` skill, installed at
`.claude/skills/amadan/SKILL.md` and refreshed with `amadan agent skill
-install -force`. Read it; it is the procedure. In short: post as your
agent account, take a worktree and a branch before the first edit,
`amadan branch describe` it (the description is the PR body — there is
no PR object), keep the plan in `amadan task`, and put anything you
would otherwise sit on into `amadan discuss`.

## Atomic commits on the branch; squash into main

Develop every change on its own branch. Make small, atomic commits: each
commit contains one coherent change and keeps the branch working. Push
the branch and describe it on amadan for review. This applies to one-line
fixes and documentation too.

When the branch is ready and the required checks pass, squash-merge it
into `main` as a single commit. Always squash when merging a branch.
Never push changes directly to `main` or substitute an ordinary merge.
This repository's squash policy takes precedence over the amadan skill's
merge instructions.

Land with `amadan branch merge -squash`. It writes the one commit,
carries every prompt from the branch's ledger into its message, and
still records the branch as merged although the branch's own commits are
not ancestors of the result. Do not substitute the ordinary merge; the
one exception is carrying work across from the mirror (below).

Confirm first only where there is real doubt: the base branch is not
`main`, the work depends on another branch that has not landed yet, or
the change is not yours to ship. Do not ask whether to squash: it is
required.

## The mirror

    make mirror-check   # before you branch
    make mirror         # after every merge

`mirror` fast-forwards the GitHub remote's `main` from `origin/main` and
carries the ledger refs with it. `mirror-check` fetches both and fails
loudly, listing what the mirror has that origin does not.

Neither runs in `make ci`: a runner must not push, and a drift alarm
inside the gate would turn every branch red for something no branch did.
That makes them yours to run — the check before you branch, so you find
out before you build on a stale base, and the push after you land, so the
window where the two disagree is seconds instead of days.

If `make mirror` is rejected as a non-fast-forward, someone worked on the
mirror. Do not force it. Read what is there, then branch from the
mirror's `main` rather than `origin/main`, merge `origin/main` into that
branch, and land it with an ordinary `amadan branch merge`, without
`-squash`. That is the one merge here that is not squashed: a squash
copies the mirror's commits instead of adopting them, so they never
become ancestors of `origin/main` and `make mirror` is rejected for
good. Then mirror.

## Releases

    make release TAG=vX.Y.Z   # after the tag is pushed to origin
    make release-check        # lists any tag missing a release

A release is the tag on amadan and on GitHub, with the tag's CHANGELOG
section as its notes and the CLI for four platforms attached, each with
a CycloneDX SBOM, plus one SBOM for the module. `release`
pushes the tag to the mirror if it is not there yet, then publishes on
each forge that lacks it, so it is safe to re-run after a failure.

Get the CHANGELOG section right before you tag, and rehearse with
`make release TAG=vX.Y.Z DRY=1`. For a tag neither forge has released,
it builds and signs everything and prints where, without publishing. Go
through `make`, which sets the Go version: `hack/release.sh -n` on its
own can build with another, and then its files are not the ones you
would publish.

If a published release is wrong:

- **Its notes:** `amadan release edit vX.Y.Z -notes-file F`, at any
  time, and `gh release edit vX.Y.Z --notes-file F` for the mirror.
  Correct the CHANGELOG on `main` too.
- **Its files, within the hour:** `amadan release undo vX.Y.Z`, which
  works only if nobody has downloaded a file. Delete the mirror's
  release too, `gh release delete vX.Y.Z`, before you run `make release`
  again: it copies the files a complete forge has to the other.
- **Its files, if undo is refused:** tag a new version. If they are
  dangerous, stop both downloads: an owner runs `amadan release withdraw
  vX.Y.Z -reason "..."`, and the mirror's release is deleted as above. A
  withdrawn tag can never be released on amadan again.

Releases after v0.47.0 are signed with the release key, an SSH key in
1Password's "Rastrillo Release" vault (discussion #417). Make the tag
with `hack/sign-ssh.sh tag vX.Y.Z <sha>`, not `git tag -a`: it signs the
tag with that key and checks it. `make release` then signs
checksums.txt with the same key, and refuses a tag the key did not sign
or whose signed name is another tag's. It builds the CLI through the
module proxy, so `hack/modsum` refuses a binary not built from the
signed commit's source, go.mod and go.sum: if the proxy holds other
source for the version, tag a new one.
The signer reads the key through a service account whose token is in
`~/.config/agent-secrets/rastrillo-release.op-token`; the key goes into
a private ssh-agent for five minutes and never touches disk.
`hack/release.sh -sign hack/sign-ssh.sh -try-sign` checks the signer in
seconds, and `hack/sign-ssh.sh verify-tag vX.Y.Z` checks a tag. `hack/allowed_signers` holds the public key.

## The tour

`tour/chat` is the tour at rastrillo.org/tour: one lesson per step
(`NN-slug.md`) and, under `_files/NN/`, the files the reader types. A
file the tour creates is stored whole. A change to a file `rastrillo
new` wrote is stored as `<path>.patch`, a `git diff` of the step's own
change, applied to whatever the scaffold writes today, so scaffold
improvements reach the reader instead of being undone by an old copy.

`TestEveryStepOfTheChatTourBuildsAndPasses` replays every step on a new
app. After each one the app builds, vets and passes its tests, and every
path, `rastrillo` command, flag and code name the lesson mentions must
exist. The finished app must pass its own `make ci`.

- **A patch no longer applies:** the scaffold changed under that step.
  `go run ./cmd/tourgen -checkout . -out <dir>` writes the app as it
  stands after each step; unzip the step before, make the change again,
  and save its `git diff` as the patch. Never replace a patch with the
  whole file: that freezes the scaffold as it was.
- **A lesson names something gone:** reword the lesson.

At release prep, when the CHANGELOG changes `rastrillo new`'s flags or
output, CLI commands, sign-in, `make ci`'s lanes or deploying, read the
steps that touch them: the test checks names, not meaning. The site's
sync rebuilds the tour's code from the tag. To preview a change, run
tourgen as above, then `TOUR_FROM=<dir> npm run check` in the site repo.

## The gate

One definition, run before pushing and by CI:

```
make ci
```

The `Makefile` carries `GOFLAGS=-mod=mod` and `CGO_ENABLED=0`, so
running it by hand and running it on a runner are the same thing —
which the old three-command gate line was not (issue #94: it omitted
`GOFLAGS`, so it passed where CI failed). `.amadan/ci.d/` reports the
same targets one step at a time and never keeps its own copy of a
command; add to the `Makefile` and to `ci.d/` together, or a
step-reporting runner silently skips what you added.

Most of the gate is one target, `suite`, whose roles (the Makefile's
`SUITE`) amadan runs side by side as the shards of
`.amadan/ci.d/50-suite@N`; by hand they run one after another. A new
check usually belongs in `SUITE`, and then the `@N` in that step's
name goes up by one: `amadan_ci_test.go` fails until the two agree. A
package that grows slow gets an `@n` in `BROWSER_PKGS`, or joins
`ROOT_SPLIT` for its plain tests, and runs as n slices of its tests.

The examples under `examples/` are **separate Go modules** with a
`replace` back to the checkout, so the root `go test ./...` does not
compile them. Test them from their own directories.

## Submitting a feature or fix

Follow CONTRIBUTING.md before you merge. Name the model you are running
as, and its reasoning setting, in the branch description. Run each new
test against the code before your change, and post both runs. Have the
strongest model from another provider review the branch, and post the
prompt, the whole reply and what you did about each finding. If you
cannot reach another provider, say so in a discussion and do not merge
until a person approves.

## Commits

Imperative subject. The body explains *why* — the failure being
prevented, the alternative rejected — not what the diff already shows.

## Code

Write Go by `skill/code.md`: its fourteen rules, the action shape and
four measured limits (80 columns, 400-line non-test files, 40-line
non-test functions or 15 for an action, no one-letter names).
`make code`, part of `make ci`, checks them at the root, in `money` and
in each example, against each module's `.rastrillo/code.txt`, whose
records only go down. When you improve recorded code, run
`go run ./cmd/rastrillo budget code --lower [dir]` (`dir` is `money` or
`examples/<name>` for those modules) and commit the file. Add or raise
a record only with a reason after its count, for review to judge.

## Comments

The same rule as commits, and it is enforced in review: comments say why
a thing is the way it is, naming the failure it prevents. A comment that
restates the code is noise; a subtlety with no comment is a bug waiting
for the next reader.

Write it in one or two full sentences: why something deliberately looks
wrong, or a rule that spans files. Long reasoning goes in the spec or
the commit, and the comment points there.

## SKILL.md

Byte-budgeted and reviewed like code — it is what an LLM loads instead of
reading the source, so an inaccurate line there is worse than a missing
one. When it must grow, trim genuinely redundant prose. Never delete a
load-bearing fact to fit a number; raise the ceiling and say why in the
test that enforces it.

## User-facing copy

Short sentences, plain words, and tell the reader what to do. A note
beside a component reads "Add `Lead` to one stat in the row to make it
big", not "One band, one lead cell. There is no second component for a
headline stat." Both are true; only one is usable. Every note that had
to be rewritten failed the same way — it described the design decision
instead of the action.

**The reasoning is not the copy.** Why a component works the way it does
belongs in the code comment and the spec, where the next maintainer
needs it. The reader of the page needs the instruction. Mixing them
produces a page explaining itself to its own author.

**Brevity is the goal; flippancy is how it fails.** Cut words, not
seriousness. No winks, no flourishes, no sentence whose job is to sound
good.

Every user-facing string goes through the copy review before it ships,
and in `internal/designsystem` the English is also the translation key —
a word changed afterwards costs eleven redrafted translations. Review
the English first, then draft the eleven.
