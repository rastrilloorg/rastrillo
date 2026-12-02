# Rastrillo adopts Fiesta 2.0.0

Status: design, awaiting Paul's approval (2026-12-01). Branch `fiesta-2`.

## Why

Fiesta 2.0.0 shipped on 2026-11-27 (tag v2.0.0, module
`amadan.net/rastrillo/fiesta/v2`). Rastrillo v0.52.0 still pins Fiesta
v1.10.0, so `rastrillo new` builds 1.x apps: Paul built an app on
2026-12-01 and it did not get Fiesta 2. Every app an agent builds through
Rastrillo's skill or the CARLOS skills gets 1.x until Rastrillo moves.

Fiesta's handover is rastrillo discussion #451. Fiesta's own upgrade guide
is `UPGRADING.md` at v2.0.0.

## Goals

1. `rastrillo new` builds apps on Fiesta 2.0.0: Fiesta 2's files,
   linked in Fiesta 2's order, every page under its 16 kB budget.
2. An existing app upgrades with `go get` + `rastrillo doctor -fix`:
   one command, including Paul's app from 2026-12-01.
3. Rastrillo's own gallery, examples, docs and skill describe 2.0.
4. Release v0.53.0, sync rastrillo.org, bump the CARLOS skills and ship
   carlosframework.com, so agents reading either skill build on 2.0.

## Non-goals

- Respelling markup. Rastrillo already writes only the attribute
  spelling: `fiesta migrate -n ui/partials ui/layouts` changes nothing,
  and `markupspelling_test.go` gates it. `rastrillo markup --fix` stays
  for apps that still carry the class spelling; `doctor` does not run it.
- The Fiesta 2.0 follow-ups (fiesta discussion #69) and Fiesta changes
  of any kind. If Rastrillo needs one, it is a Fiesta release first.
- Patrix, Plaza, Fiesta's site or other downstream apps. They upgrade
  on their own branches after v0.53.0.

## Anti-goals

- A page that renders differently from v0.52.0 other than Fiesta 2's
  three documented changes (UPGRADING.md "What changes on screen").
- A page over its byte budget, or a budget raised to fit.
- `doctor -fix` rewriting a file it does not recognise, or deleting a
  file an app changed.
- Vendored files that differ from Fiesta's release bytes.

## Approaches considered

**Upgrading existing apps** (Paul picked A):

- A. `doctor -fix` edits the app's layout and removes the 1.x files it
  once wrote. One command upgrades an app. New: until now doctor only
  advised about layouts.
- B. As v0.51 did for `data.css`: `doctor -fix` copies the new files and
  names the line to change, and the CHANGELOG gives the edit.

B leaves every existing shell app broken between `go get` and the hand
edit: the layout keeps linking `static/shell.css`, which would keep
serving the 1.x slide while the shell's layout rules (moved out of
`tokens.css` into `shell-<kind>.css`) are missing.

**Layout shape** (Paul picked 1):

- 1. Keep the layout's lines. `{{pageStylesheet}}` keeps its line and
  serves core + extras. The shell file moves behind a helper, so
  doctor's edit is small and survives most hand-edited layouts.
- 2. One `{{range pageStylesheets}}` for every stylesheet link. No layout
  edit at the next Fiesta file change, but doctor would replace a block
  apps often edit, and the layout would hide which files a page links.

**Core and extras: one link or two** (my call): one. Every shell page
needs `extras.css` (the account menu is a dropdown), and a second
gzipped stream costs a few hundred bytes against ~600 bytes of headroom
on generated list screens.

## Design

### Files an app vendors

`static/` holds Fiesta 2.0.0's own bytes, unchanged: the bytes its Go
API returns (`CoreCSS()`, `ExtrasCSS()`, `ShellCSS(kind)`, `DataCSS()`,
`ThemeCSS`, the scripts), which is what Rastrillo vendors and compares
against today, not the built files in Fiesta's `releases/2.0.0/`
(those are flattened and stripped; Rastrillo minifies on serve):

| v0.52 (Fiesta 1.10) | v0.53 (Fiesta 2.0) |
| --- | --- |
| `tokens.css` | `core.css`, `extras.css` |
| `theme.css` | `theme.css` (the chosen theme, as now) |
| `shell.css` | `shell-console.css`, `shell-sidebar.css`, `shell-topbar.css` |
| `data.css` | `data.css` |
| scripts | Fiesta 2's scripts, plus `rastrillo.js` and `live.js` as now |

Every app vendors all three shell files, whatever its shell, as it
vendors `shell.css` today: an app can change its layout's shell without
running `doctor -fix` again, and the files cost disk, not page weight.
`doctor`'s byte comparison against the library keeps working, because
each file is Fiesta's own.

### What a page links

Order, matching Fiesta 2's: core + extras, theme, shell file, `data.css`.
On a page built with Assets the shell file joins the core URL, so its
rules come before the theme (see the shell bullet below).

- `{{pageStylesheet}}` returns one URL: a slice of `core.css` and
  `extras.css` joined in that order, cut to the page's hooks like
  `tokens.css` is today. The slicer slices one source per URL, so
  Assets needs a joined source; how is the builder's (a vendored-name
  pair that Assets reads as one file is the obvious shape).
- Pages built without Assets (`ui/pages.go:168`, `wholeStylesheet`;
  every scaffold passes Assets, so only hand-built apps reach it) cannot
  link two files from the one `pageStylesheet` URL. There,
  `pageStylesheet` links `core.css` whole and `pageComponentStylesheets`
  yields `extras.css` whole first, so extras lands after the theme. The
  themes set only `:root` custom properties; the builder checks that
  none of them is one `extras.css` also sets at `:root`, and stops to
  ask if one is. (My call.)
- Renders outside `ui.Pages` (`ui.Funcs`' defaults) cannot read their
  page, so `pageComponentStylesheets` there yields `extras.css` then
  `data.css`, whole, and no shell file: an exception to the anti-goal
  for a shell layout rendered that way, which renders without its
  shell's rules until it binds its own `pageComponentStylesheets`
  (`extras.css`, `shell-<kind>.css`, `data.css`, after the theme), as
  the gallery does. No caller in this repo depends on the default
  (scaffolds, examples and the sign-in screen render through
  `ui.Pages`; the gallery binds its own), and linking all three shell
  files would opt every column and stage page into the phone's view
  transitions, which log an error when skipped, for about 12 kB it
  never used at v0.52. (Paul's ruling, option B.)
- `{{range pageComponentStylesheets}}` gains the shell file before
  `data.css`. A page links at most one shell file: the one its root
  names (`rst-shell-console|sidebar|topbar`); otherwise
  `shell-sidebar.css` if the page shows a shell part, an `rst-shell-*`
  hook a shell file styles (shell bar, account card: Fiesta's rule for
  shell parts without a shell kind); otherwise none. Not any hook a
  shell file styles: the shell files also style cards, dropdowns and
  `.rst-sr-only`, which almost every page shows, so that rule would
  link `shell-sidebar.css` nearly everywhere.
  On a page built with Assets (every scaffold) the shell file does not
  ride `pageComponentStylesheets`: it joins `{{pageStylesheet}}`'s one
  URL after `core.css` and `extras.css`, sliced with them to the
  page's hooks (`Assets.StylesheetWith`; a live page's shell file from
  its own hooks). One gzip stream shares core's selectors, custom
  properties and property names: on a sidebar list page (day) the core
  and shell slices cost 4524 + 3125 = 7649 bytes as two files and 6804
  joined, which is 845 bytes and the whole of the page's growth over
  v0.52 (Task 2's budget diagnosis). The join puts the shell's rules
  before the theme rather than after it; that changes nothing, because
  the themes set only custom properties and `color-scheme` at `:root`,
  and no shell file sets either there (its `:root`/`html` rules set
  `scroll-padding-block-start` and view-transition animations only).
  A stale core URL is answered with core, extras and all three shell
  files whole, no-cache. Without Assets the shell file stays in
  `pageComponentStylesheets`, whole; outside `ui.Pages` none is linked
  (above).
  This puts no new line in any layout: the layouts that link
  `shell.css` today lose that line and nothing else, and `column` and
  `stage` get the shell file through the line they already have if a
  page uses shell parts. (This refines option 1: there is no separate
  `pageShellStylesheet` helper, as first described to Paul.)
- `theme.css` stays linked whole through `asset`.

The five layouts in `ui/layouts/` drop the `shell.css` comment and link.
Scaffolded layouts are copies of these, so `rastrillo new` follows.

### Budget

`perf/perftest/firstload.go` names `tokens.css` and holds per-file
references (`tokens.css` 21000, `shell.css` 500). They become the new
files' references. The existing budget rules stay as they are (unsliced
pages, live pages and component-script allowances). The shell file
counts against the page's base budget, as `shell.css` does today, not
against the component-stylesheet allowance it would otherwise inherit
by riding `pageComponentStylesheets` (`firstload_report.go:136,174`).
On sliced pages it rides inside the core URL, which settles that: the
measured shell list page fell from 17123 to 16223 bytes (sidebar, day)
once the shell slice joined core's gzip stream. Bytes move between files rather than grow: 1.x's
`tokens.css` carried the shell layout rules that 2.0's shell files hold,
and 2.0 drops the class spelling (`fiesta.css` went from 27.6 to 16.7
KiB gzipped). Measure a generated list screen per shell first; if a
shell page is over 16 kB, stop and bring the numbers to Paul rather
than raise the budget.

### `rastrillo doctor` and `-fix`

`doctor` reports, and `-fix` does, for an app whose Rastrillo pins
Fiesta 2:

1. **Files.** Write the 2.0 files that are missing or differ, with
   `-fix`'s existing rules unchanged: a file the app recorded as its own
   needs the force path; any other differing vendored file is
   overwritten, as today (`doctor.go:430,457`, `doctor_pairs.go:24`).
2. **Old files.** Remove `static/tokens.css` and `static/shell.css` only
   when their bytes equal a copy some Rastrillo release vendored (the
   1.x releases' bytes, embedded as hashes). A changed copy stays, with
   a line saying so and what replaced it.
3. **Layout.** In each layout under the app's templates:
   - remove the `{{asset "static/shell.css"}}` link line (and the
     scaffold's comment above it when it is the scaffold's text);
   - if the layout has no `pageComponentStylesheets` line (apps made
     before v0.51), add the scaffold's line after the theme's link.
   Edit only when the line matches the scaffold's text, allowing for
   whitespace. A layout it cannot edit gets advice naming the file and
   the line, as `doctorDataAdvisory` does today.
   The 2.0 files, the removals and the layout edits land as one group.
   Today's writer commits per file or designated pair and drops each
   group's backups before the next (`doctor_write.go:15,74`), so it is
   extended to stage the whole upgrade and roll all of it back on a
   failure it sees. If a restore fails, or the process dies part way,
   each original stays beside its file as a named `.old-*` backup: the
   error names it, and the next `doctor` run lists any such backup or
   staged `.new-*` file. There is no journal to resume from.
4. **The app's scaffolded tests** that name 1.x files: the scaffold's
   `TestBareAssetNameStaysFresh` GETs `/static/tokens.css`, and the bare
   shape's test matches `/static/tokens\.[hex]\.css`. `-fix` rewrites
   those exact lines to `core.css`; anything else is advice.
5. Retire advisories 2.0 makes moot (the `data.css` advisory becomes
   step 3's edit).

Every new doctor line is user-facing copy: Luna reviews it.

Upgrade order for an app, as the CHANGELOG states it: `go get
amadan.net/rastrillo/rastrillo@v0.53.0`, install the matching CLI
(`go install amadan.net/rastrillo/rastrillo/cmd/rastrillo@v0.53.0`;
doctor uses its own compiled-in library and refuses a mismatch,
`doctor.go:887`), then `rastrillo doctor -fix`, then look at a page in
each shell at 390px (UPGRADING.md step 6). Between `go get` and
`doctor -fix` pages are unstyled: `pageStylesheet` names `core.css`,
which is not in `static/` yet. The app's own
`TestVendoredAssetsMatchTheLibrary` fails in that window, but an
existing app's copy of that test says to add a missing file to
`vendoredIsMine` rather than to run `doctor -fix`
(`scaffold/vendored_test.go.tmpl:37`). New scaffolds get a message that
names `doctor -fix` for a missing file; existing apps rely on the
CHANGELOG, which leads with the three commands. Accepted.

### Go API

`ui.TokensCSS()` becomes `ui.CoreCSS()` and `ui.ExtrasCSS()`;
`ui.ShellCSS()` becomes `ui.ShellCSS(kind)`; `ui.ShellNames()` is new;
`ui.VendoredAssets`, `vendored.Names` follow. These are exported, so the
CHANGELOG lists them under the upgrade. The ~100 `TokensCSS()` test
calls move to whichever file now holds the rules they check.

### Rastrillo's own code and tests

- Import path to `/v2` everywhere (14 files), `go get
  amadan.net/rastrillo/fiesta/v2@v2.0.0`; tidy the five example modules
  and the testdata modules that carry `fiesta v1.10.0 // indirect`.
- `ui/stylesheet.go`'s `stylesheet` constant, `scripts.go`,
  `funcs.go`, `ui/vendored.go`, `internal/vendored/names.go`,
  `componentStylesheets`.
- The two-spelling tests go: `ui/markup_v3_test.go` (the cases that
  compare spellings), `TestBothSpellingsComputeTheSameStyles`,
  `ui/shim_test.go`'s class-selector checks on `fiesta.js`. The slicer's
  class handling stays where it serves the seven utility classes; what
  2.0 leaves dead the builder removes.
- Tests that read exact `tokens.css` text (`ui_test.go`, `sizing_test.go`,
  `header_rule_test.go`, `stageart_test.go`, `cssfloor_test.go`) read
  the 2.0 file that now holds the rule.
- Phone shell browser tests expect 2.0's slide: only index to page and
  back; every other navigation instant, no cross-fade.
- Regenerate the generated templates (`tmpl/internal/corpus`,
  `examples/tickets`) and the gallery.

### Examples

`blog` and `tickets` vendor their own `tokens.css` and `theme.css`:
replace with 2.0's files. `tickets` links `/static/tokens.css` directly:
link the 2.0 files. `notes` joins `TokensCSS()` and the theme: use
core + extras. `blog`'s top-bar layout links no shell file today; under
2.0 its shell would be unstyled, so it gets `shell-topbar.css`.

### Docs, skill, gallery

Every mention of `tokens.css`, `shell.css` and "an attribute or a
class" moves to 2.0: `SKILL.md`, `skill/design.md`, `skill/screens.md`,
`skill/partials.md`, `DESIGN.md`, `README.md`, `docs/site/*`
(templates, reference/ui, reference/perftest, cli, design-system,
assets, testing). The tour's patches and lessons follow (`go test
./tour`). Docs are user-facing copy: Luna reviews them.

### CHANGELOG

`## Unreleased` leads with the upgrade, since a skipped `doctor -fix`
leaves pages unstyled: the two commands, what `-fix` edits and removes,
what it leaves for a person, the 390px look. Then: Fiesta 2.0.0, the
phone slide change, the Go API renames.
It must also say that outside `ui.Pages` no shell file is linked, so a
shell layout rendered with `ui.Funcs` binds its own
`pageComponentStylesheets`.

### Release and distribution

After the branch lands, by the existing recipes: release v0.53.0 (signed
tag, `make release`, both forges, mirror), sync rastrillo.org, bump the
CARLOS skills' Rastrillo version line (`README.md`; they don't name
Fiesta) and ship carlosframework.com in the same batch. Then upgrade
Paul's 2026-12-01 app with `doctor -fix` as the field check, if Paul
says where it is.

## Left to the builder

- How Assets reads core + extras as one source, and the slice cache key.
- How a page's shell kind is read (the page plan's hooks carry
  `rst-shell-*`); a live page's shell file from its own hooks, not the
  union's.
- The exact embedded hashes of 1.x `tokens.css`/`shell.css` copies.
- Which slicer class-handling code 2.0 leaves dead.
- Test placement and the task order, with the budget measurement first.

## Calls I made (for Paul to check)

1. Every app vendors all three shell files.
2. Core and extras reach a page as one trimmed link.
3. The shell file rides `pageComponentStylesheets`, so no layout gains
   a line; doctor's layout edit is a deletion (plus the pre-v0.51 line).
4. `doctor -fix` rewrites the scaffold's own test lines that name
   `tokens.css`.
5. Over-budget shell pages stop the work for a decision; no budget raise.
   Existing budget allowances stay; the shell file counts against the
   base budget.
7. Vendored bytes are Fiesta's Go API bytes, as today.
8. Hand-built apps without Assets get extras after the theme, after a
   check that no theme property conflicts.
9. `doctor -fix` applies the whole upgrade or none of it.
6. The blog example's missing shell link is fixed here.
