# App head and icons Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every app `rastrillo new` makes has a favicon drawn from its
name, a real tab title, description, theme colours, a manifest and
Open Graph/Twitter tags with an absolute preview image. `rastrillo brand`
swaps in an official logo, and `rastrillo doctor -fix` brings existing
apps up to the same head.

**Architecture:** A shipped partial, `site-head`, called by all five
shells, writes every tag from a per-`Pages` `site` function (name,
description, fingerprinted icon URLs, theme colours) and the request's
public origin (a new `Localized.Origin`). The images are ordinary files
in the app's `static/`, drawn by a new CLI-only package, `internal/mark`,
from one SVG and rasterised with `oksvg`. `new`, `brand` and `doctor`
write them.

**Tech Stack:** Go 1.27, `html/template` plus the compiled-template
generator (`tmpl`), `github.com/srwiley/oksvg` + `rasterx` (new, CLI
only), `image/png`, chromedp for the browser tests.

**Spec:** `docs/superpowers/specs/2026-12-16-app-head-and-icons-design.md`
(approved 2026-12-16). Read it first; this plan argues from it.

**One change from the spec:** §3 says to draw the PNGs with the
standard library and hand-written anti-aliasing. Since Paul approved
`oksvg` for logos, the drawn mark is one SVG rasterised by `oksvg` at
every size. That's less code, and the mark and a logo take the same
path. The dependency stays CLI-only as decided.

## Global Constraints

- Never Rastrillo's mark or name in an app's icons, card, manifest or
  description.
- `og:url` and `og:image` are absolute (origin + base + path) or left
  out. Never root-relative, and **never with the query string**.
- Head tags reach a page only through the `site-head` partial. Shell
  blocks read nothing from the page's data but what shells already read
  (`ui/ui.go:454-461`), plus the new `Origin`.
- A missing file or setting leaves its tag out. No link to a file the
  app doesn't have, because a linked 404 fails the harness's `Screen`.
- New dependencies: `github.com/srwiley/oksvg` and
  `github.com/srwiley/rasterx` only (plus what they pull in:
  `golang.org/x/image`, `golang.org/x/net`). They are imported only by
  `internal/mark`, and only `cmd/rastrillo` imports `internal/mark`.
  CHANGELOG gets "New dependency: …".
- Drawn output is deterministic: the same name and theme give the same
  bytes. Seeding is FNV-1a plus SplitMix64 as in `ui/stageart.go`,
  never `math/rand`.
- The card has no lettering.
- `doctor` advises and never fails a run on these checks.
- Image files never join `VendoredAssets`.
- File names under `static/`: `favicon.svg`, `favicon.ico`,
  `apple-touch-icon.png`, `icon-192.png`, `icon-512.png`, `og.png`,
  `site.webmanifest`.
- Card size 1200×630; touch icon 180 px, opaque; ICO holds one 32 px
  PNG; a raster logo is at least 512 px on its short side.
- Code style: 80 columns, Go naming conventions, comments say why only.
  The repo spells it "colour".
- Every user-facing string (CLI messages, `AGENTS.md` text, docs, the
  placeholder description) goes through copy review before the branch
  lands: Luna, `codex exec -m gpt-6-luna`, for agent-run work.
- Locally: targeted tests only (`go test ./pkg/ -run TestX`), with
  `GOFLAGS=-mod=mod` where scratch modules need it. The full gate runs
  on the CI fleet.
- Commit subjects are under 80 characters.

## Review Focus

1. **An app bumped to this release but not yet through `doctor -fix`.**
   It has no icon files and no `Site`, so its pages must render with
   no icon, manifest or card links and no broken tags. Pinned in Task 3
   (`TestSiteHeadLeavesOutWhatTheAppLacks`).
2. **An app name with markup or quotes,** such as `Tom & Jerry's "Café"`.
   It must be escaped in `<title>`, the meta tags, the manifest JSON
   and the SVG. Pinned in Task 2 (`TestManifestAndSVGEscapeTheName`)
   and Task 3 (`TestSiteHeadEscapesTheName`).
3. **A hand-edited `theme.css`** using `var()`, `oklch()`, a named
   colour or no `light-dark()`. Parsing reports false, and callers
   fall back to the pinned theme without crashing. Pinned in Task 1
   (`TestParseRefusesWhatItCannotRead`).
4. **A page under base `/acme`, locale `/fr`, with `?return_to=…`.**
   `og:url` is `https://hub.example/acme/fr/orders`, with no query.
   Pinned in Task 3 (`TestShareURLCarriesBaseAndLocaleNotQuery`).
5. **An awkward logo:** an SVG with only width and height and no
   `viewBox`, a transparent PNG, a wide logo. It is fitted and padded,
   never stretched or cropped, and the touch icon comes out opaque.
   Pinned in Task 2 (`TestFromLogoFitsWithoutStretching`).

---

### Task 1: Theme colours and the request's public origin

**Files:**
- Create: `internal/themecolour/themecolour.go`, `internal/themecolour/themecolour_test.go`
- Modify: `basepath/basepath.go` (add `PublicOrigin`), `basepath/basepath_test.go`
- Modify: `ui/localizer.go:47-92` (`Localized.Origin`, `ForRequest`), add `ui/origin.go`, `ui/origin_test.go`

**Interfaces:**
- Produces:
  - `themecolour.Pair struct{ Light, Dark string }` (`#rrggbb`, lower case)
  - `themecolour.Theme struct{ Accent, Background Pair }`
  - `themecolour.Parse(css []byte) (Theme, bool)`: reads `--rst-accent`
    and `--rst-bg` as `light-dark(#hex, #hex)` from the first `:root`
    rule. It accepts 3- or 6-digit hex and reports false for anything
    else.
  - `basepath.PublicOrigin(r *http.Request) string`: the product origin
    for a product-path request. On a direct host it is
    `"https://" + carlos.Host()` when `SameHost(r.Host, that)`, else "".
    Outside the middleware it is "". If importing `carlos` makes a
    cycle, add `DirectOrigin string` to `Config` and fill it in
    `FromEnv` instead.
  - `ui.WithOrigin(origin string) func(http.Handler) http.Handler` and
    `ui.OriginFrom(r *http.Request) string`. When `basepath.PathRouted(r)`,
    the answer is `basepath.PublicOrigin(r)`, even if empty. Otherwise
    it is WithOrigin's value.
  - `ui.Localized.Origin string`, filled by `ForRequest` from `OriginFrom`.

- [ ] **Step 1: Write the failing tests**
  - `TestParseReadsTheShippedThemes`: for each of `day`, `signal` and
    `plain`, `Parse(ui.ThemeCSS(name))` is ok. `day` gives
    `Accent{"#1f56d6","#7aa2ff"}` and `Background{"#fbfbfc","#0c0d0f"}`.
  - `TestParseRefusesWhatItCannotRead`: `--rst-accent: var(--x)`,
    `oklch(…)`, `red`, a bare `#123456` with no `light-dark`, and an
    empty file all give `ok == false`.
  - `TestPublicOrigin`: a product-path request under slug `acme` gives
    the config origin. A `ServeDirect` request on `carlos.Host()` gives
    `https://<that host>`. A `ServeDirect` request with `Host: evil.example`
    gives "". A request outside the middleware gives "".
  - `TestOriginFromPrefersTheBasePath`: with both WithOrigin and a
    base-path request on a spoofed direct host, the answer is "", not
    WithOrigin's value. With WithOrigin only, it is WithOrigin's value.
- [ ] **Step 2: Run them and see them fail**
  `go test ./internal/themecolour/ ./basepath/ ./ui/ -run 'TestParse|TestPublicOrigin|TestOriginFrom'`.
  The expected failure is undefined names.
- [ ] **Step 3: Implement** the interfaces above. `Parse` is a small
  scanner, with no CSS library.
- [ ] **Step 4: Run them and see them pass** (same command).
- [ ] **Step 5: Commit** `Read theme colours; add the request's public origin`

### Task 2: `internal/mark`, the drawn mark and logo files

**Files:**
- Create: `internal/mark/mark.go` (names, `Files`), `internal/mark/draw.go`
  (the SVG generator), `internal/mark/raster.go` (oksvg, PNG, ICO),
  `internal/mark/logo.go`, `internal/mark/manifest.go`, plus `_test.go`
  for each.
- Create: `internal/mark/deps_test.go`
- Modify: `go.mod`, `go.sum`, `.rastrillo/budgets.txt` only if the new
  package exceeds its default.

**Interfaces:**
- Consumes: `themecolour.Theme` (Task 1).
- Produces:
  - constants `FaviconSVG`, `FaviconICO`, `TouchIcon`, `Icon192`,
    `Icon512`, `Card`, `Manifest`, holding the Global Constraints file
    names.
  - `type Files map[string][]byte`: a file name under `static/` and its
    content.
  - `Drawn(name string, theme Theme) (Files, error)`: all seven files.
  - `FromLogo(logo []byte, name string, theme Theme) (Files, error)`:
    all seven, from an SVG, PNG or JPEG, sniffed by content.
  - `IsDrawn(faviconSVG []byte) bool`: true when the file carries the
    marker comment `<!-- drawn mark -->`, which only `Drawn` writes.
  - `DataURI(svg []byte) string`: a `data:image/svg+xml,` URI for
    inline use.
  - `ErrLogoTooSmall`, `ErrLogoHasText` (an SVG with `<text>` or
    `<filter>`), `ErrLogoFormat`.

- [ ] **Step 1: Write the failing tests**
  - `TestDrawnIsDeterministic`: `Drawn("notes", day)` twice gives equal
    `Files`, byte for byte.
  - `TestDrawnDiffersByName`: `favicon.svg` differs between "notes" and
    "plaza", and between "patrix" and "plaza".
  - `TestDrawnFiles`: all seven keys are present. Decoded, the PNGs are
    180², 192², 512² and 1200×630. The touch icon's corner pixel is
    opaque (alpha 255). `favicon.ico` starts `00 00 01 00 01 00` with a
    32×32 PNG entry. `favicon.svg` has the marker,
    `@media (prefers-color-scheme: dark)` and the dark accent, and no
    `<text>`.
  - `TestDrawnUsesTheThemeAccent`: the centre pixel of `icon-512.png`
    from a theme with accent `#ff0000` is reddish (R > 200, G < 60).
  - `TestManifestAndSVGEscapeTheName`: the name `Tom & Jerry's "Café"`
    round-trips through `json.Unmarshal` of the manifest, and the SVG
    parses with `encoding/xml`.
  - `TestFromLogoFitsWithoutStretching`: a 1000×250 red PNG makes an
    `icon-512.png` whose red area is about 4:1. An SVG with only
    `width="80" height="20"` works the same way. A transparent PNG
    makes an opaque touch icon. `IsDrawn` is false on the result.
  - `TestFromLogoRefuses`: a 300×300 PNG gives `ErrLogoTooSmall`. An SVG
    with `<text>` gives `ErrLogoHasText`. A GIF gives `ErrLogoFormat`.
  - `TestOnlyTheCLIImportsMark` in `deps_test.go`: `go list -deps` of
    `amadan.net/rastrillo/rastrillo`, `./ui` and the scaffold's runtime
    packages does not include `oksvg`.
- [ ] **Step 2: Run them and see them fail**
  `go test ./internal/mark/`. The expected failure is undefined names.
- [ ] **Step 3: Implement `Drawn`.** `draw.go` writes one square SVG
  (`viewBox="0 0 64 64"`): an accent shape on the background, legible at
  16 px, with its geometry chosen by the seeded generator. Keep the
  shape count low, so it reads as a mark and not a pattern. The card is
  a second SVG, 1200×630: a backdrop of the same seed's lines in the
  background and accent colours, with the mark centred at 280 px.
  `raster.go` rasterises both with oksvg/rasterx to each size and wraps
  the 32 px PNG in an ICO header (6-byte header plus a 16-byte entry).
  `manifest.go` writes `name`, `short_name` (the name cut to 12 runes),
  `icons` (192 and 512), `theme_color`, `background_color` and
  `"display": "browser"` with `encoding/json`.
- [ ] **Step 4: Implement `FromLogo`.** An SVG becomes `favicon.svg`
  as it is, after the `<text>`/`<filter>` check. A raster logo becomes
  an SVG embedding it as a base64 PNG. Both are fitted into each size
  with 10% padding on the theme background. The card centres the logo
  at up to 480×360.
- [ ] **Step 5: Run them and see them pass** (same command).
- [ ] **Step 6: Commit** `Draw app marks and logo files in internal/mark`

### Task 3: `ui.Site`, the `site-head` partial and the shells

**Files:**
- Create: `ui/site.go`, `ui/partials/site-head.html`, `ui/site_test.go`
- Modify: `ui/pages.go` (`PagesConfig.Site`, binding in `NewPages`),
  `ui/funcs.go` (defaults, doc comment count), `ui/funcs_test.go:849`
  (exact sets)
- Modify: `ui/layouts/{column,topbar,sidebar,console,stage}.html`
- Modify: `ui/ui_test.go:2471` (block names), `internal/designsystem/page.go:2060`
  (`shellFuncs`), `basepath/basepathtest/leaks.go:10`
- Modify: `assets.go` (add `(*Assets).Has(name string) bool` if no
  equivalent exists)
- Regenerate: `tmpl/internal/corpus/rastrillo_templates_gen.go` and any
  other compiled-template outputs the shells feed (`go generate`, per
  that package's doc).

**Interfaces:**
- Consumes: `themecolour.Parse`, `ui.Localized.Origin` (Task 1).
- Produces:
  - `ui.Site struct{ Name, Description string }`
  - `PagesConfig.Site Site`
  - `ui.SiteHead struct{ Name, Description, Icon, IconICO, TouchIcon,
    Manifest, Card, ThemeLight, ThemeDark string }`. Paths are
    fingerprinted and root-absolute, through `Assets.Path`, and "" when
    the file or setting is absent.
  - template funcs: `site` (`func() SiteHead`, bound per `Pages`;
    `ui.Funcs`'s default returns the zero value), `shareURL`
    (`func(data any, path string) string`: `Origin` + `Base` + path, or ""
    with no `Origin`) and `sharePath` (`func(data any) string`: `Return`
    with its query and fragment cut).
  - Partial blocks that a page may define: `description`, `image`,
    `image-alt`, `share-title` (default: the `title` block) and
    `share-path` (default: `sharePath $`).
  - Each shell calls `{{template "site-head" .}}` right after
    `<meta name="viewport">`, and its default title becomes
    `{{(site).Name}}`.

- [ ] **Step 1: Write the failing tests** in `ui/site_test.go`. Render
  each of the five shells through `NewPages` with a fixture app FS
  holding the seven static files, `Site{Name: "Notes", Description:
  "Shared notes."}`, and data carrying `Origin: "https://notes.example"`.
  - `TestSiteHeadWritesEveryTag`: the output has `<title>Notes</title>`,
    `name="description" content="Shared notes."`, a `rel="icon"` with
    an SVG `type`, `rel="icon" sizes="32x32"`, `rel="apple-touch-icon"`,
    `rel="manifest"`, two `theme-color` metas with
    `media="(prefers-color-scheme: light)"`/`dark`,
    `og:site_name`, `og:title`, `og:description`, `og:type` `website`,
    `og:url` `https://notes.example/`, `og:image` starting
    `https://notes.example/static/og.`, `og:image:width` 1200,
    `og:image:height` 630, `og:locale`, and `twitter:card`
    `summary_large_image`.
  - `TestSiteHeadLeavesOutWhatTheAppLacks`: with no static files, no
    `Site` and no `Origin`, there is no `rel="icon"`, `manifest`,
    `og:image` or `og:url` and no empty `content=""` meta, and the page
    still renders.
  - `TestSiteHeadEscapesTheName`: `Tom & Jerry's "Café"` appears escaped
    in `<title>` and in `content=`.
  - `TestShareURLCarriesBaseAndLocaleNotQuery`: data with
    `Base: "/acme"` and `Return: "/fr/orders?return_to=%2Fx#top"` gives
    `og:url` `https://hub.example/acme/fr/orders`.
  - `TestPageOverridesTheCard`: a page defining `description`, `image`
    as `https://cdn.example/a.png` and `image-alt` gets those values,
    and no `og:image:width`/`height`.
  - `TestShareTitleOverride`: a page defining `title` as "Step 2" and
    `share-title` as the site name gets `<title>Step 2</title>` and
    `og:title` "Notes".
  - `TestColourSchemeMetaOnlyWithoutScheme`: with `Scheme: "dark"` there
    is no `name="color-scheme"` meta. Without one it is
    `content="light dark"`.
  - Update `TestTheShellsKeepTheirOverridableBlockNames` so each
    shell's list gains `site-head` just before `title` (it follows the
    viewport meta, which comes before `<title>` in all five). Add a
    sibling test pinning the partial's blocks: `description`, `image`,
    `image-alt`, `share-title`, `share-path`.
  - Extend `basepathtest.Leaks` to read `content=` on `og:url` and
    `og:image` metas, with a test that a root-relative `og:image` under
    base `/acme` leaks.
- [ ] **Step 2: Run them and see them fail**
  `go test ./ui/ ./basepath/... -run 'TestSiteHead|TestShareURL|TestPageOverrides|TestShareTitle|TestColourScheme|TestTheShellsKeep|TestLeaks'`
- [ ] **Step 3: Implement** `ui/site.go` (`Site`, `SiteHead`, building
  `SiteHead` once in `NewPages` from `cfg.Site`, `cfg.Assets` and
  `themecolour.Parse` of `static/theme.css`, with the theme colours
  left empty when it doesn't parse), the funcs, the partial and the five
  shell edits. The partial guards every tag with `{{with}}`, so nothing
  empty is written. Add `site`, `shareURL` and `sharePath` to the
  exact-set lists and the gallery's `shellFuncs`.
- [ ] **Step 4: Regenerate compiled templates**, then run
  `go test ./tmpl/... ./internal/designsystem/ -run 'Corpus|Shell'`.
  The expected result is PASS.
- [ ] **Step 5: Run Step 2's command; expect PASS.**
- [ ] **Step 6: Commit** `Write favicon, preview and meta tags in every shell`

### Task 4: `rastrillo new` writes the icons and wires the head

**Files:**
- Modify: `cmd/rastrillo/new.go:119-200` (static files), `cmd/rastrillo/newbare.go`
  (design-system bare: files; plain bare: inline favicon),
  `cmd/rastrillo/new_auth.go`
- Modify: `cmd/rastrillo/scaffold/render.go.tmpl` (`Site` in
  `PagesConfig`, `Origin` in `withRequest`),
  `cmd/rastrillo/scaffold/routes.go.tmpl` (guard `"origin"`,
  `ui.WithOrigin(app.origin)`, in the page group),
  `cmd/rastrillo/scaffold/auth.go.tmpl:205-245` (sign-in `Pages` gets
  `Site`; `Brand.Name` reads the site name; `Brand.Mark` is
  `<img src="<site Icon>" alt="" width="48" height="48">`. Use an
  `<img>`, not the inline SVG: its `<style>` would need
  `style-src 'unsafe-inline'`.), `cmd/rastrillo/scaffold/signin.html`
  (defines `share-title` as `{{(site).Name}}` and `share-path` as `/`),
  `cmd/rastrillo/scaffold/bare/app_plain.go.tmpl:37-45`,
  `cmd/rastrillo/scaffold/AGENTS.md.tmpl`
- Modify: `internal/scaffoldcheck/reading_test.go:56-205` (the
  fourteenth allowance, `siteHead`, with its reason and measured bytes)
- Modify: `harness/rig.go:177`, `harness/watch.go:104-107` (comments
  only)
- Test: `cmd/rastrillo/new_scaffold_test.go`, `cmd/rastrillo/newbare_test.go`,
  `cmd/rastrillo/scaffold/browser_test.go.tmpl`

**Interfaces:**
- Consumes: `mark.Drawn`, `mark.DataURI`, `themecolour.Parse` (Tasks 1
  and 2), `ui.Site`, `ui.WithOrigin` (Tasks 1 and 3).
- Produces: in a scaffolded app, the seven files under
  `internal/<pkg>/static/` and `render.go` holding exactly one
  `ui.Site{Name: "<name>", Description: "<placeholder>"}` literal. Task 5
  parses that literal, and Task 6 detects the placeholder by exact match.
- Placeholder description: `fmt.Sprintf("Welcome to %s.", name)`, to be
  confirmed in copy review. Define it once as
  `func placeholderDescription(name string) string` in
  `cmd/rastrillo/new_site.go`.

- [ ] **Step 1: Write the failing tests**
  - `TestNewWritesTheIcons`: for the single, accounts and design-system
    bare shapes, the seven files exist and `mark.IsDrawn(favicon.svg)`
    is true. `render.go` contains `ui.Site{` with the name and
    `placeholderDescription(name)`.
  - `TestNewPlainBareHasAnInlineFavicon`: the `--design-system=false`
    page source has `rel="icon" href="data:image/svg+xml,`, a
    description meta, and no `og:` tags.
  - The scaffold's `browser_test.go.tmpl` gains
    `TestHeadServesItsFiles`. Every `rel=icon`, `apple-touch-icon`,
    `manifest` and `og:image` URL on the home page returns 200 with the
    right `Content-Type` (`image/svg+xml`, `image/x-icon` or
    `image/vnd.microsoft.icon`, `image/png`, `application/manifest+json`).
    `og:url` is absolute. Run under `RASTRILLO_SLUG=acme`, both carry
    `/acme/`.
  - The accounts scaffold's signin test gains: `/signin?return_to=%2Fx`
    renders `og:url` ending in the app's `/` and `og:title` equal to the
    app name, has no `return_to` anywhere in a `<meta>`, and its brand
    shows an `<img>` whose `src` is the fingerprinted `favicon.svg`.
- [ ] **Step 2: Run them and see them fail**
  `go test ./cmd/rastrillo/ -run 'TestNewWritesTheIcons|TestNewPlainBare'`.
- [ ] **Step 3: Implement** the scaffold changes above. The theme comes
  from `themecolour.Parse(ui.ThemeCSS(options.Theme))`. `AGENTS.md` gets
  the spec §7 section: the mark is drawn, ask the human for a logo and
  description when the app is for a real organisation, product or event,
  and keep the mark for a prototype or personal tool. Name the commands
  (`rastrillo brand --logo`) and the place to edit (`Site.Description`
  in `render.go`).
- [ ] **Step 4: Rebalance the byte caps.** Run
  `go test ./internal/scaffoldcheck/ -run TestNewAppsReadInFewerBytes`,
  record the overage as the `siteHead` allowance with a reason in the
  same style as `headEarly`, and run it again for PASS.
- [ ] **Step 5: Run Step 2's command and a scaffolded app's tests.**
  `go test ./cmd/rastrillo/ -run 'TestNew|Scaffold'`. The scaffolded
  browser tests run on the fleet. Expect PASS.
- [ ] **Step 6: Commit** `Scaffold apps with a drawn mark, site settings and origin`

### Task 5: `rastrillo brand`

**Files:**
- Create: `cmd/rastrillo/brand.go`, `cmd/rastrillo/brand_test.go`
- Modify: `cmd/rastrillo/main.go` (command table, usage)
- Create: `docs/site/reference/brand.md`

**Interfaces:**
- Consumes: `mark.Drawn`, `mark.FromLogo`, the errors (Task 2);
  `themecolour.Parse` (Task 1).
- Produces: `runBrand(args []string) error` with flags
  `--logo <path>`, `--redraw` and `--dir <app root>` (default `.`).
  Exactly one of `--logo` or `--redraw` is required. Also
  `siteNameIn(renderGo []byte) (string, bool)`, which reads the
  `ui.Site` literal's `Name` with `go/parser`. Task 6 reuses it.

- [ ] **Step 1: Write the failing tests**
  - `TestBrandLogoReplacesEveryFile`: in a scaffolded temp app,
    `brand --logo logo.svg` rewrites all seven files, `IsDrawn` is false
    on the result, and `render.go` is unchanged.
  - `TestBrandRedrawFollowsARename`: after editing `Site.Name` to
    "Ledger", `--redraw` gives a manifest `name` of "Ledger" and a
    favicon different from before.
  - `TestBrandRefusesClearly`: a small PNG's error names 512 px. A
    `<text>` SVG's error says to outline the lettering or pass a PNG. A
    plain bare app gets advice naming `app.go`'s inline favicon and no
    file change. With neither flag, or both, you get the usage.
  - `TestBrandFallsBackToThePinnedTheme`: an app whose `theme.css` doesn't
    parse is drawn in its pinned theme (the `vendoredTheme` constant read
    as doctor's `readPin` does).
- [ ] **Step 2: Run them and see them fail**
  `go test ./cmd/rastrillo/ -run TestBrand`.
- [ ] **Step 3: Implement** `runBrand`. Find `internal/<pkg>/static` as
  doctor does, and write the files atomically: write them all to temp
  names, then rename.
- [ ] **Step 4: Run them and see them pass.**
- [ ] **Step 5: Commit** `Add rastrillo brand for official logos and redraws`

### Task 6: `rastrillo doctor` brings existing apps up

**Files:**
- Create: `cmd/rastrillo/doctor_head.go`, `cmd/rastrillo/doctor_head_test.go`
- Modify: `cmd/rastrillo/doctor.go` (call the new checks and fixes),
  `cmd/rastrillo/doctor_upgrade.go` (reuse `atTopLevel`)
- Test: an upgrade end-to-end test alongside
  `cmd/rastrillo/doctor_upgrade_fix_test.go`

**Interfaces:**
- Consumes: `mark.Drawn`, `mark.IsDrawn`, `siteNameIn`,
  `placeholderDescription`; the shells' exact `site-head` call line and
  title line (Task 3).
- Produces:
  - `upgradeHead(src string) (string, layoutOutcome)`: inserts the
    shells' `site-head` line after the top-level
    `<meta name="viewport" …>`, and replaces a stock
    `{{block "title" .}}Hello{{end}}` with the shells' new title line.
    It reports advice when the viewport line isn't at top level.
  - `upgradeRender(src, name string) (string, bool)`: an exact-match
    edit of the stock `withRequest` lines (adds `Origin`) and the stock
    `ui.NewPages(ui.PagesConfig{` (adds `Site:`).
  - `upgradeRoutes(src string) (string, bool)`: adds the `origin` guard
    after the stock csrf guard line.
  - `upgradeSignin(src string) (string, bool)`: the stock
    `"Brand": map[string]any{"Name": "<name>"}` reads the site name, and
    the sign-in `Pages` gets `Site`.
  - Advice findings `drawnMark` and `stockDescription`, worded as in
    spec §6 (final wording from copy review).

- [ ] **Step 1: Write the failing tests**
  - `TestUpgradeHeadInsertsOnce`: a stock layout gains exactly one
    call, and running it again changes nothing. The stock title is
    replaced; a customised title is left alone. A layout whose viewport
    sits inside `{{if}}` gets advice and no edit.
  - `TestUpgradeRenderAndRoutesStockOnly`: stock `render.go` and
    `routes.go` from the previous release's templates are edited and
    still `gofmt`-clean. A customised `withRequest` gets advice naming
    the line.
  - `TestDoctorWritesMissingIconsOnly`: an app with no icons gains all
    seven. An app with a hand-made `favicon.svg` keeps it and gains the
    other six.
  - `TestDoctorAdvisesOnDrawnMarkAndPlaceholder`: a drawn favicon and
    the placeholder description each produce advice, and the exit
    status is unchanged.
  - `TestDoctorFixMatchesAFreshApp` (end to end): scaffold with the
    previous release's templates (the `testdata` fixtures pattern in
    `doctor_upgrade_fix_test.go`), run `doctor -fix` then
    `rastrillo generate`, render the home page, and compare its
    `<head>` tags with a fresh scaffold's. Icon hashes may differ.
- [ ] **Step 2: Run them and see them fail**
  `go test ./cmd/rastrillo/ -run 'TestUpgradeHead|TestUpgradeRender|TestDoctorWrites|TestDoctorAdvises|TestDoctorFixMatches'`.
- [ ] **Step 3: Implement** `doctor_head.go`. Plain bare apps get advice
  only, as spec §6 says.
- [ ] **Step 4: Run them and see them pass.**
- [ ] **Step 5: Commit** `Bring existing apps' head up to date in doctor -fix`

### Task 7: Examples, gallery, tour, docs and release notes

**Files:**
- Modify: `examples/{blog,notes,tickets}`. Each gets the seven static
  files (run `rastrillo brand --redraw` against each), `ui.Site` in its
  render code and the origin guard, plus `notes/…/genlayout.html` if it
  calls a shell.
- Modify: the design-system gallery and the tour's shell renders, so
  they pass a `Site` named for the example app each one shows, never
  "Rastrillo".
- Modify: `docs/site/templates.md:1339`, `docs/site/reference/ui.md:663`
  (the partial, the new blocks, `site`, and `head` still last),
  `docs/site/reference/harness.md:189`, `docs/site/reference/brand.md`
  (from Task 5), `CHANGELOG.md` (feature, "New dependency:
  github.com/srwiley/oksvg, github.com/srwiley/rasterx", doctor -fix
  note).
- Modify: the agent skill text that covers starting an app (find it
  with `git grep -l "rastrillo new" -- '*.md' skill/`), adding the
  spec §7 lines.

- [ ] **Step 1: Write the failing test**: extend the examples' existing
  render tests so each home page has `rel="icon"` and an `og:title`.
- [ ] **Step 2: Run them and see them fail**
  `go test ./examples/... -run Home`.
- [ ] **Step 3: Implement** the examples, gallery and tour, then the
  docs.
- [ ] **Step 4: Copy review.** Gather every new user-facing string
  (CLI messages from Tasks 5 and 6, the `AGENTS.md` and skill lines,
  the placeholder description, the docs prose) and run Luna's copy
  review. Apply its edits as given.
- [ ] **Step 5: Run the touched packages' tests:**
  `go test ./examples/... ./internal/designsystem/ ./cmd/rastrillo/ -run 'Home|Shell|TestNew|TestBrand|TestDoctor'`.
  Expect PASS.
- [ ] **Step 6: Commit** `Examples, docs and changelog for app head and icons`

### Finishing

- [ ] Merge `origin/main` if it moved, push the branch, and let the
  fleet run the full gate. Fix what it finds.
- [ ] Whole-branch review by Astra (`codex exec -m gpt-6.2-astra`, per
  the session rules: an Opus session reviews with Astra).
- [ ] Land with an explicit `-squash` and `-message`, then `make mirror`.
