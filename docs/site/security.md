# 🤖 Security review

Rastrillo's defaults do a lot for you: they check the origin of every form post, scope data to its owner and refuse a token what it was not given. Your app's `make ci` also scans for known vulnerable dependencies and leaked secrets. None of that can see the mistakes an app makes in its own code. A second pair of eyes can, so a Rastrillo app keeps a short record of when it last had one, and its agent offers another when one is due.

## Why a second model

The model that wrote your code is the worst one to review it. It reads what it meant, not what it wrote, and models from one provider tend to miss the same things. So the review is done by a capable model from a different provider, with read-only access to your code at one commit. It never reviews its own work, and nobody records a review a model did of itself.

## When a review is due

Your agent offers a review:

- before the first public deploy;
- after a change to sign-in, sessions, tokens, OAuth or MCP, uploads, raw SQL, tenancy or a public form (a partial review of that change will do);
- when the app upgrades to a Rastrillo release with a security advisory the reviewed version does not cover;
- and a full review at least every 90 days.

The command only knows dates and versions. The changes in the second item are for your agent to notice, and the scaffolded `AGENTS.md` asks it to. Only a full review restarts the 90 days.

## Ask the app where it stands

```sh
make security
```

Run it in the app's directory. `make security` uses the Rastrillo your app pins; `rastrillo security` does the same with the CLI on your PATH, which may be older. It reads the log and prints one line. A new app has no review yet:

```text
Security review: none recorded; review due (skill/security.md)
```

After a full review it says when, on which version, and what is still open:

```text
Security review: last full 2026-11-20 on v0.52.0 (12 days ago), 1 open finding
```

When one is due, the reasons follow:

```text
Security review: last full 2026-08-01 on v0.53.0 (124 days ago), due: last full review is 124 days old; reviewed on v0.53.0, before v0.55.0 added security fixes
```

The command exits 0 whatever it finds. Add `--strict` and it exits 1 when a review is due, for a pipeline that should stop. `make ci` and `rastrillo doctor` print the same line, and neither fails on it.

If a line of the log cannot be read, the status says which one and keeps reading. A line it cannot read never counts as a review.

## The log

`.rastrillo/security-reviews.txt` is a plain text file in your repo. One line per review:

```text
2026-11-20 full v0.52.0 3f9c2a1 reviewer-name 1
```

The fields are the date, `full` or `partial`, the Rastrillo version, the commit reviewed, who or what reviewed it, and how many findings are still open. A line starting with `#` is a comment. Your agent adds a line after each review. The order does not matter: the newest `full` review is the one that counts.

## The brief

The reviewer gets a written brief: what an attacker would try, and the places this framework expects an app to hold. It lives in the framework's `skill/security.md`, so your agent has it at the version your app builds against. It asks the reviewer to report only what it can point at in the code, and to run nothing against a live deployment.

A person reads every critical or high finding before it is fixed or dismissed. Keep findings out of public issues and commit messages until the fix has shipped.

## An app from before this

An older app has no log, so the status says `none recorded; review due`. Write one:

```sh
go run amadan.net/rastrillo/rastrillo/cmd/rastrillo security --init
```

It creates `.rastrillo/security-reviews.txt` with a short comment at the top, and leaves an existing file alone. `rastrillo doctor -fix` does not create it. Older apps also lack the `AGENTS.md` section that tells the agent to run `make security` at the start of a session; copy it from a new app's `AGENTS.md`.
