# Area A7: guidance

The instructions agents follow when they build on Rastrillo: `SKILL.md`,
`skill/*.md`, `AGENTS.md`, `README.md` and the documentation site under
`docs/site/`. This area runs after A1 to A6 are triaged. Their
confirmed findings are at the end of this brief, under "Confirmed
findings from A1 to A6".

Report guidance that is:

- **wrong**: tells an agent to do something unsafe, or describes a
  framework behaviour the code does not have;
- **missing**: leaves out a step without which an app following the
  guide is exploitable (for example a finding from A1 to A6 that the
  guide should warn about);
- **unsafe by example**: a code sample that, copied as is, has a hole.

For each, give the file and line of the guidance, the app an agent
would build from it, and the attack on that app. The `File:line` field
points at the guidance; name the code it disagrees with in the
scenario.
