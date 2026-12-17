# App head and icons: design

Date: 2026-12-16. Status: draft for Paul's approval. Builder check by
Astra (gpt-6.2-astra) done; its questions are answered inline.

## Why

Joe opened a generated Rastrillo app and expected a favicon. There was
none. A generated app should look finished from the first
`rastrillo new`: in a browser tab, on a home screen, and when someone
pastes a link into chat. Today every shell's `<head>` holds charset,
viewport, the framework's stylesheets and scripts, a `<title>` that
defaults to "Hello", and an empty `head` slot. No favicon, no
description, no `theme-color`, no link-preview tags. The harness even
pre-allows the `/favicon.ico` 404.

## Goals

- Every generated app, with sign-in or without, has from day one:
  a favicon (SVG, plus `.ico` and an Apple touch icon), a tab title that
  is the app's name, a description, `theme-color` and `color-scheme`,
  a web app manifest, and Open Graph and Twitter card tags with an
  absolute `og:url` and a preview image.
- The default mark is drawn from the app's name, so every app looks
  different with no design work. Never Rastrillo's own logo.
- An official logo replaces the drawn mark in one command.
- The agent building an app asks its human for an official logo when
  the app is for a real organisation or product.
- Existing apps get the same through `rastrillo doctor -fix`.

## Non-goals

- Per-instance names in multi-instance apps. No instance carries a
  display name today (`instance.Setup`, `roster.Snapshot`). Leave a
  seam; do not invent the name.
- A theme studio, brand colours, or anything beyond the icon and the
  card.
- Offline or installable-app behaviour (service workers). The manifest
  is for the name and icons a home screen shows, nothing more.

## Anti-goals

- Rastrillo's mark appearing in someone's app.
- A page with sign-in previewing as "Hello" or as a blank card.
- A gate: nothing here fails a build. `doctor` advises (Paul prefers
  advice over gates app authors did not choose).
- Root-relative URLs in `og:image`/`og:url`. Crawlers need absolute
  ones, and under a base path the root belongs to the hub.

## Approaches

- **A. The framework draws everything at runtime.** The shells write the
  tags, and Rastrillo serves the icons and card, drawn on request.
  Existing apps get it all from a version bump. The cost is a bigger
  framework and PNGs drawn at runtime.
- **B. `rastrillo new` writes it all as files.** That means the icons,
  the card and a filled-in `head` block in `layout.html`. It's simple
  and the author owns everything. The cost is that existing apps get
  nothing, a rename leaves stale icons, and the tags sit in a file
  authors often rewrite.
- **C. A mix (chosen by Paul).** The tags live in the shells, fed by the
  app's settings, so they can't drift or go missing. The images are
  ordinary files in `static/`, drawn by `new`, replaced by
  `rastrillo brand --logo`, and added to existing apps by
  `doctor -fix`.

## Design

### 1. The site head partial

A new shipped partial, `site-head`, holds every tag. Each of the five
shells (`ui/layouts/{column,topbar,sidebar,console,stage}.html`) calls
it right after `<meta name="viewport">`, before `head-early`, so an
app's `head` block still comes last and can override. The partial
writes:

- `<meta name="description">`
- `<link rel="icon" href="…/favicon.svg" type="image/svg+xml">`,
  `<link rel="icon" href="…/favicon.ico" sizes="32x32">`,
  `<link rel="apple-touch-icon" href="…/apple-touch-icon.png">`
- `<link rel="manifest" href="…/site.webmanifest">`
- `<meta name="theme-color">` twice, with `media` for light and dark.
- `<meta name="color-scheme" content="light dark">`. Leave it out when
  the page carries a `Scheme` (`data-theme` already sets it).
- `og:type` (`website`), `og:site_name`, `og:title`, `og:description`,
  `og:url`, `og:image` (with `og:image:width`, `og:image:height` and
  `og:image:alt`), `og:locale` from the localizer; then
  `twitter:card` (`summary_large_image`).

Icon and card URLs go through `asset`, so they are fingerprinted and
immutable, and through `path`, so they carry the base path.
`og:url` and `og:image` are made absolute as origin + base + path.

Each shell's default `title` becomes the app's name, not "Hello".

Two new overridable blocks, `description` and `image`, let a page
replace the description and the card. Their defaults are the
app-wide values. `og:title` follows the page's `title` block. The
partial has to read blocks the page defines, so the shells evaluate the
blocks once and pass the results in, or the partial reads them itself.
Which one is the builder's call, under the constraint that a block
reads nothing from the page's data except what shells already read
(`ui/ui.go:454-461`).

Pages behind sign-in fall back to the app-wide values, so a pasted link
shows the app's name, description and card.

*My call, from the builder check:* a crawler following a protected link
is redirected to `/signin?return_to=…`, and confirmation URLs carry a
live token. So:

- `og:url` is origin + base + path, **never the query string**.
- The sign-in screens (`stage.html` under accounts) write the app-wide
  title, description and card, and point `og:url` at the app's home.
  The per-step `title` block stays the tab title, but `og:title` is
  the app's name. Nothing from `Localized.Return` goes into a tag.

*My call:* the `image` block yields one URL: a local asset name (made
fingerprinted and absolute like the default) or an absolute `https://`
URL used as it is. With an override, the partial writes `og:image` and
`og:image:alt` (from an `image-alt` block, default the app's name) and
leaves out width and height, which it can't know.

### 2. The app's settings

No app-wide name reaches the shells today, and templates can't reach
the origin (pages are built at init, before the origin is known).

- **Name and description** are plain settings in the app's Go code, a
  `ui.Site{Name, Description}` value handed to `ui.Pages` (and to the
  sign-in pages) in the scaffold's `render.go`. A shell reads them
  through a new function bound per `Pages`, whose default (outside
  `Pages`, in the gallery and in old apps) is empty, so the tags are
  left out rather than wrong.
  *My call, from the builder check:* the first draft put them in the
  app's catalog. Generated apps have no app catalog today
  (`render.go.tmpl` configures pages without one), and adding keys to a
  multilingual app's catalogs would fail its `generate --check` in CI
  until someone translated them. A translated description can come
  later as an optional catalog key that wins when present. Not now.
  `new` writes the name, and a description that is a placeholder
  sentence naming the app (copy reviewed by Paul before it ships). The
  sign-in `Brand.Name` reads the same `Site.Name`, so the name is
  written once.
- **Origin** reaches templates through `ui.Localized`, which every page
  already carries (it holds `Base`). It gains an `Origin` field, which
  `ForRequest` fills from a value the app sets once at startup.
  `withRequest` in the scaffold copies it along with the other fields.
  A missing origin means the tags that need an absolute URL (`og:url`,
  `og:image`) are left out, never written relative.
  *My call:* the origin is the one the visitor actually used. On a
  `ServeDirect` request (`basepath/handler.go:45`) that's the instance's
  own host with an empty base, so `og:url` is that host's `/notes`, not
  the product host's `/<slug>/notes`. Multi-instance apps pass
  `instance.ServingOrigin` per request. Configured origin plus request
  base is never mixed across the two.
- `basepathtest.Leaks` learns to scan `content=` on `og:*` metas, so a
  root-relative card URL is caught.

### 3. The drawn mark

A new deterministic generator draws a square mark from the app's
name. It uses the same seeding as `stageArt` (FNV-1a and SplitMix64,
never `math/rand`) but its own shapes, sized for 16 px through 512 px.
Its colours are baked in, because a standalone image gets no page CSS:
the theme's accent on the theme's background, read from the app's
`static/theme.css` (each colour is `light-dark(light, dark)`; use the
light value, and fall back to the shipped theme the app pins when a
hand-edited theme doesn't parse).

From one drawing it writes:

- `static/favicon.svg`. Its own `prefers-color-scheme` media query
  swaps to the dark values.
- `static/favicon.ico` (a 32 px PNG in an ICO wrapper).
- `static/apple-touch-icon.png` (180 px, opaque background).
- `static/icon-192.png` and `static/icon-512.png` for the manifest.
- `static/og.png`, 1200×630: the mark centred on a backdrop drawn from
  the same seed. No lettering (see Open questions).
- `static/site.webmanifest`: name, short name, icons, `theme_color`,
  `background_color`, `display: browser`.

PNG drawing uses only the standard library (`image`, `image/draw`,
`image/png`) with hand-written anti-aliasing. That's enough for
geometry. The code lives in a new internal package, so `ui`'s and
`cmd/rastrillo`'s line budgets don't move.

The sign-in screen's `Brand.Mark` is set to the same SVG, so the
sign-in card shows the app's mark.

### 4. `rastrillo new`

All three shapes (bare with the design system, single, accounts) write
the image files and the `ui.Site` value. The shells already carry the
partial, so `layout.html` and `stage.html` need no edits beyond what
ships in `ui.Layout`.

`bare --design-system=false` has an inline page and no `static/`. It
gets the name as its title, the description, and the drawn mark as an
inline `data:` SVG favicon (`img-src 'self' data:` already allows it).
It gets no card, no manifest and no Open Graph tags.

The scaffold-reading byte caps
(`internal/scaffoldcheck/reading_test.go`) count `layout.html`, so they
grow by the partial's call line, with a recorded reason, following the
`headEarly` precedent. Static images aren't counted.

The image files must not join `VendoredAssets`: they differ per app,
and the pin test would flag them.

### 5. `rastrillo brand`

```
rastrillo brand --logo path/to/logo.png
rastrillo brand --redraw
```

- `--logo` takes the official logo and writes every file in §3 from it,
  each fitted and padded to its size. The SVG favicon is the logo
  itself if it's an SVG; otherwise an SVG that embeds the PNG. The card
  centres the logo on a plain background in the theme's colours.
- `--redraw` draws the mark again from the app's `Site.Name` (read from `render.go`), for a
  rename or a theme change.
- Both rewrite `site.webmanifest` and leave the Go code alone.
- It refuses a raster logo smaller than 512 px on its short side (an
  SVG has no such limit), and says why. An SVG is rasterised with the
  dependency decided below.

### 6. `rastrillo doctor`

- `-fix` inserts the `site-head` call after `<meta name="viewport">` in
  an app's own `layout.html` and `stage.html`. It uses the same
  top-level anchor check as `upgradeLayout`. A layout without that
  anchor gets advice instead of an edit.
- `-fix` writes any missing image file from the drawn mark. It takes the
  name from go.mod.
- *My call, from the builder check:* an existing app copies selected
  `ForRequest` fields into a map (`render.go.tmpl:93`), builds sign-in
  data with a hard-coded brand (`auth.go.tmpl:235`), and its copied
  layout defines `title` as `Hello`. `-fix` updates the **stock** forms
  of these by exact match, the way `upgradeLayout` edits the theme
  link: it adds `Origin` to the copied fields, passes a `ui.Site` built
  from go.mod's name, points `Brand.Name` at it, and replaces a stock
  `Hello` title. Anything customised gets advice naming the line to
  change. The end-to-end test scaffolds an app at the previous release,
  runs `-fix`, and checks its head matches a fresh app's.
- `bare --design-system=false` stays as `new` wrote it. `brand` and
  `doctor` print advice for that shape (where the inline favicon lives)
  and edit nothing. *My call.*
- A check reports, as advice, when an app still uses the drawn mark:
  "uses the drawn mark; if this app is for a real organisation or
  product, ask for its logo and run `rastrillo brand --logo`." The
  check tells a drawn mark from a logo by a marker comment in
  `favicon.svg`.
- A check advises when `Site.Description` is still the placeholder.

### 7. Asking the human

The scaffold's `AGENTS.md` gets a short section saying:

- The app starts with a mark drawn from its name.
- If the app is for a real organisation, product or event, ask your
  human for its logo and description before the app goes public, then
  run `rastrillo brand --logo` and edit `Site.Description` in `render.go`.
- For a prototype or a personal tool, keep the mark and don't ask.

The same goes into the agent skill text that ships with Rastrillo,
where it covers starting an app.

### 8. The harness and tests

- `harness/rig.go` keeps pre-allowing `/favicon.ico` for apps that
  serve none. Its comment, `harness/watch.go`'s and the harness doc
  are reworded. Once a page links a real icon, Chrome stops probing,
  and a missing linked file fails `Screen` loudly. That's wanted.
- `TestTheShellsKeepTheirOverridableBlockNames` gains `description` and
  `image`.
- The gallery's `shellFuncs` and the ui test fixtures get the new
  function's default.
- A browser test on a scaffolded app checks that the favicon,
  touch icon, manifest and card all return 200 with the right type,
  and that `og:url`/`og:image` are absolute under a base path.
- Generator tests pin determinism (same name, same bytes) and check
  that two names give different marks.

### 9. Elsewhere in the repo

- `examples/{blog,notes,tickets}` get their own drawn marks and `ui.Site`
  values.
- The design-system gallery and the tour render the shells; they pick
  up the partial and need settings values.
- Docs: `docs/site/templates.md` and `docs/site/reference/ui.md` (the
  `head` slot, the new blocks, the partial), a new reference page for
  `rastrillo brand`, `harness.md`, and the CHANGELOG.

## Decided by Paul (2026-12-16)

- **SVG logos in `brand`: yes, with a new dependency.** `--logo` accepts
  an SVG on its own and draws every PNG size from it with a pure-Go SVG
  rasteriser (`github.com/srwiley/oksvg` + `rasterx`). Only
  `cmd/rastrillo` (via `brand`, and `doctor -fix` if it ever needs it)
  imports it, never an app at runtime. It's recorded in the CHANGELOG as
  "New dependency: …" per precedent. SVG text and filters aren't
  supported: `brand` checks for `<text>` or `<filter>` and says to
  outline the lettering, or to pass a PNG instead. PNG and JPEG still
  work, at 512 px or more on the short side.
- **Lettering on the card: no, for now.** The card is the mark (or the
  logo) on a backdrop, no text. No font dependency. Chat apps show
  `og:title` beside the image.

## Left to the builder

- The generator's shapes, within: deterministic, legible at 16 px,
  distinct across names, theme colours, no lettering.
- How the partial reads the page's `title`, `description` and `image`
  blocks.
- The name of the function that reads the `ui.Site` values.
- Where the origin is set at startup in the scaffold's `main.go`/`app.go`.
