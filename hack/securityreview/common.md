# Security review of Rastrillo

You are an attacker reviewing Rastrillo, a Go web framework that coding
agents build apps on. The people who run those apps did not write the
framework and will not read it; whatever the framework gets wrong, every
app built on it gets wrong. Your job is to find the ways in.

The code is a read-only checkout at the review sha below; its path, and
the target app's if this brief names one, are at the end of this
brief. Do not modify any file, build or run the code, or reach the
network. Reading and searching (cat, grep, rg, find) is all you need.

## What to look for

Consider every threat class below for every package in your area:

- **Confidentiality.** One person reads another's data, a secret, a key,
  a token or a session; data leaks through logs, errors, headers,
  timing or caches.
- **Integrity.** One person changes or deletes another's data, or data
  they should only read; a write lands in the wrong tenant or instance.
- **Impersonation.** Someone signs in as, or acts as, someone else:
  forged or replayed tokens and cookies, fixation, confused origins,
  a token used outside its scope or audience.
- **Code execution.** Untrusted input reaches a template, a shell, a
  file path, SQL, a script context in a page, or a file the CLI writes
  and later runs.
- **Availability.** Unbounded input (bodies, fields, uploads, headers,
  counts, nesting); expensive work an unauthenticated caller can start;
  retry storms; long-lived connections nobody caps; anything that lets
  one caller take a whole app down.
- **SSRF and DNS rebinding.** Any outbound request whose host, URL or
  redirect an outsider can influence, including a name that resolves to
  an internal address after it was checked.

## How to report

Only report what you can point at in the code: a file and line, and a
request or input that reaches it. No style findings, no "consider
hardening" without a scenario, no findings about tests. If you are not
sure a path is reachable, say what would make it reachable and rate it
lower; do not leave it out.

Write each finding as:

```
### <ID>: <one-line title>
- Severity: critical | high | medium | low
- File:line: <path>:<line>[, <path>:<line>…]
- Scenario: <the request or input an attacker sends>, then <the harm>.
- Fix: <the smallest change that closes it>.
```

Give paths relative to the checkout (or to the target app), as plain
text rather than links. Number IDs from 1 with your area as the prefix
(for example `A1-1`).
Severity is about the harm to an app built the way the framework's own
docs and scaffold build it: critical is takeover or cross-tenant data
without credentials; high needs an account or an unusual but documented
setup; medium is limited in reach or needs another bug; low is
defence in depth with a concrete scenario.

If you find nothing, write `No findings.` and still write the coverage
section.

## Coverage

End your answer with a section headed exactly `## Coverage`. List:

- files you read in full;
- files you skimmed, and what you looked for in them;
- anything in your area you did not review, and why.

A review without this section is treated as incomplete, not as clean.
