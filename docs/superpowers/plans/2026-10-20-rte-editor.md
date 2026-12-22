# Rich-text editor (`rte`) Implementation Plan

## 2026-12-19 · Completing the approved field for #707

This is the active plan. The October tasks below record how the first
version was built. Paul approved pictures on 18 December. Follow the
dated section of the [design](../specs/2026-10-19-rte-editor-design.md)
for the storage, form and upload contracts. Work on `rte-editor`.
Record before and after runs for each new behaviour in separate
worktrees, including any stubs needed to run the old code.

1. **709. Bring the merge through the gate.** Use the merged main at
   b91724a6 and the current typed chromedp API. Check Fiesta 2 hooks and
   icons, discovery through `ui.Pages`, generated examples and the
   compiled corpus in shadow mode. Exercise a real Go module zip under
   an application prefix. Keep the 43 gate roles in step.
2. **710. Record the amendment.** Describe the unsaved draft, private
   upload, stored block, history, accessibility, CSP and source fallback.
   Keep the October decisions available as history.
3. **711. Implement pictures.** Extend `rte.Field` with an optional
   request-scoped adapter. Reuse the block atom spelling in both codecs.
   Check declarations, references, descriptions, metadata and rendering
   in Go. Wire the partial and field module to the picker, clipboard,
   drop and pending helpers. Test the same multipart endpoint through
   the three entry points. Cover a new draft and an existing draft,
   insertion between and within lines, a missed drop, URL-only HTML,
   slow and failed responses, retry, deletion, undo and redo. Drive
   movement and removal from the keyboard and on a narrow screen.
4. **712. Preserve what the writer typed.** Submit escaped source and
   the actual format choice without JavaScript. Test delayed scripts,
   refused mounts, teardown, repeated mounts, reset, browser history and
   a form that starts with plain text. Exercise save and preview under
   a strict same-origin CSP, including a prefixed upload and preview.
   Regenerate the compiled templates and run their shadow checks.
5. **713. Document adoption.** Update `docs/site/reference/rte.md`,
   the skill within its byte budget, related form instructions, the blog
   example and the unreleased change log. Explain which steps belong
   to the app and how to upgrade saved HTML and plain drafts.
6. **714. Review the English in place.** Give Luna screenshots of
   working screens and rendered instructions. Apply the chosen wording
   verbatim, then draft the other eleven locales. Verify locale coverage
   and the controls on phone and desktop.
7. **715. Leave a reviewable branch.** Run `make ci` on the final
   commit, repeat the archive check and push. Leave the branch
   description, task status, test transcripts and handoff for Claude.
   Per the handover, Claude arranges the cross-provider review of
   Astra’s changes. Stop there. No merge, tag or release.


---

## October build record


> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship Tito Go's ProseMirror editor as Rastrillo's `rte` package: a `rte-field` form partial over a real textarea, stored as normalised HTML (default) or Markdown, configurable per field, extensible with app atoms, and used by `examples/blog`.

**Architecture:** `rte/` is titogo's `internal/rte` copied as a directory, plus Go codecs (`doc.go`, `html.go`, `markdown.go`) that own every write and every render, matching JS codecs (`rte-html.js`, `rte-markdown.js`) held to the same fixtures, and an entry module (`rte-field.js`) that mounts editors over `ui`'s `rte-field` partial. Assets are served from the module behind `rastrillo.NewAssets`, as `pow` is. `form.Field` gains a `Normalize` hook; the manifest gains `kind = "richtext"`.

**Tech Stack:** Go 1.25, `golang.org/x/net/html` (new), vendored ProseMirror (esbuild bundle, pinned), chromedp v0.14.2 browser tests, Node via `nodetest`.

**Spec:** `docs/superpowers/specs/2026-10-19-rte-editor-design.md`

**Source of the copy:** `git -C /home/paulca/github.com/tito/titogo show origin/main:internal/rte/<path>` (read origin/main; the working tree is stale). Run git with the sandbox off on this machine.

## Global Constraints

- `rte` non-test Go imports: standard library and `golang.org/x/net/html` only. JS in `rte/static` imports only `./` paths inside `rte/static`.
- No path component under `rte/` is named `vendor` (Go's module zip, `x/mod/zip` `isVendoredPackage`, drops files nested under a `vendor/` directory, so the bundle would not ship to apps).
- No build step, no import maps; modules import each other by relative name.
- Default CSP stays `default-src 'self'; style-src 'self' 'unsafe-hashes' 'sha256-yJxAE4rjdcckohdlnvecSporPcqS9xOaA4hJxi87LMc='; img-src 'self' data:; …` (`serve.go:465`). Nothing in this plan widens it.
- No `style` attributes and no inline scripts in any markup Rastrillo renders. Partials emit no `<script>`, `<link `, `http://`, `https://` (`TestRenderedPartialsAreSelfContained`, `ui/ui_test.go:1286`).
- New `rst-*` markup attributes need a `[rst-x]` selector in `tokens.css`; avoid that by using `data-rst-rte*` attributes for every editor hook.
- Every user-facing string goes through the `copy-review` skill before it is written into a file; English is the key; then all eleven locales (ga, zh-Hans, es, hi, pt-PT, bn, ru, ja, yue, vi, ar). No em dashes in copy.
- Browser tests: `//go:build browser`; Chrome via `harness.ChromePath(t)`; absent Chrome fails unless `RASTRILLO_BROWSER_OPTIONAL` is set.
- Node tests: `nodetest.Run(t, nodetest.Cmd{Args: []string{"x_node.mjs"}, Stdin: …})`.
- Link addresses kept: `https:`, `http:`, `mailto:`, unchanged. Anything else loses the link and keeps its words.
- Comments say why, naming the failure prevented. Commits: imperative subject, body says why, ending `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Gate: `make ci`. While iterating run only the package touched (`go test ./rte/ -run X`, `go test -tags browser ./rte/ -run X`).

## Review Focus

1. **Stored values written before the switch** (plain text with newlines in an existing blog post) must render as the same paragraphs, not one run-on line. Pinned in Task 3 (`bare text` fixtures) and Task 9 (blog test).
2. **A hostile POST that never touched the editor** (`<script>`, `onclick=`, `javascript:` links, `style=`, `<iframe>`, entity-encoded `javascript&colon;`) must come back clean from `Normalize` and `Render`. Pinned in Task 3 fixtures and `FuzzNormalizeHTML`.
3. **Editing and saving with no changes** must store byte-identical text (no drift on reload: whitespace, list grouping, mark order, numbering). Pinned by the idempotence fuzz targets (Tasks 3, 5) and the round-trip browser test (Task 7).
4. **A field with headings turned off receiving a heading** (pasted, or POSTed) must keep the words as a paragraph, never drop them. Pinned in Task 3 `lowering` fixtures.
5. **Markdown punctuation typed as plain text** (`2 * 3 * 4`, `snake_case_name`, `[not a link]`, `# not a heading` mid-line, `1990. A year`) must survive as the same characters after a save. Pinned in Task 5 fixtures.

---

## File map

```
rte/                                  (new package, from titogo internal/rte)
  rte.go                              Files(), Styles(), Assets()
  field.go                            Field, Format, Feature, Atom; Normalize/Render/Text
  doc.go                              Go document model + lowering
  html.go                             parseHTML / writeHTML
  markdown.go                         parseMarkdown / writeMarkdown
  styles/rastrillo.css                --rte-* mapped onto tokens.css properties
  static/prosemirror/                 (was static/vendor/prosemirror/)
  static/rte-html.js                  HTML codec (JS)
  static/rte-markdown.js              Markdown codec (JS)
  static/rte-field.js                 entry: mounts [data-rst-rte] fields, atom registry
  build/prosemirror-entry.js          (was vendor/prosemirror-entry.js)
  vendor-prosemirror.sh               paths updated
  testdata/codec/html.json            shared HTML fixtures
  testdata/codec/markdown.json        shared Markdown fixtures
  testdata/field.html, field-page.js  CSP-clean page for rte-field tests
  *_test.go, *_node.mjs               titogo's, plus new ones below
  UPSTREAM.md                         rewritten as DOWNSTREAM notes for titogo
ui/partials/rte-field.html            the partial
icons.go                              7 Lucide icons
form/fields.go                        Field.Normalize
manifest.go, internal/generate/*      RichText kind
examples/blog/…                       first consumer
internal/designsystem/…               gallery sample
docs/site/reference/rte.md, nav.json, templates.md, form.md, rastrillo.md
SKILL.md, skillmd_test.go, CHANGELOG.md, Makefile, .amadan/ci.d/50-suite@35
locales/*.toml                        rastrillo.ui.rte_* keys
```

---

### Task 1: Copy `internal/rte` and pass its offline tests

**Files:**
- Create: `rte/` from titogo `internal/rte` (every file in `git ls-tree -r origin/main internal/rte`)
- Move inside the copy: `static/vendor/prosemirror/*` → `static/prosemirror/*`; `vendor/prosemirror-entry.js` → `build/prosemirror-entry.js`
- Modify: `go.mod`/`go.sum` (only if Task 3 lands first; not here)

**Interfaces:**
- Produces: `rte.Files() fs.FS`, `rte.Styles() fs.FS` (titogo's, unchanged); JS modules at `rte/static/*.js` importing `./prosemirror/prosemirror.js`.

- [ ] **Step 1: Copy the tree** with `git archive origin/main internal/rte | tar -x --strip-components=1 -C rte/` from the titogo checkout (sandbox off). Then do the two moves above with `git mv` after the first `git add`, so history shows the rename.
- [ ] **Step 2: Rewrite import specifiers** `./vendor/prosemirror/prosemirror.js` → `./prosemirror/prosemirror.js` in every `rte/static/*.js`, `rte/*.mjs`, `rte/testdata/*`. Rewrite paths in `vendor-prosemirror.sh` (output dir, entry path, and the header line `GENERATED by internal/rte/vendor-prosemirror.sh` → `GENERATED by rte/vendor-prosemirror.sh`) and in `vendor_test.go`'s `want` and message.
- [ ] **Step 3: Regenerate the bundle** with `rte/vendor-prosemirror.sh` (needs network on a cold cache: registry.npmjs.org, proxy.golang.org). Expected diff in `prosemirror.js`: line 1 only. Run `rte/vendor-prosemirror.sh --check`; expected exit 0.
- [ ] **Step 4: Swap the Node runner.** In the five `*_node_test.go`, replace titogo's `nodetest.Run(t, ".", "x_node.mjs", stdin)` with `nodetest.Run(t, nodetest.Cmd{Args: []string{"x_node.mjs"}, Stdin: stdin})` importing `amadan.net/rastrillo/rastrillo/nodetest`.
- [ ] **Step 5: Update the boundary fence** (`boundary_test.go`): `testTooling` gets `amadan.net/rastrillo/rastrillo/nodetest` and `amadan.net/rastrillo/rastrillo/harness` in place of titogo's nodetest; add a non-test allowlist `golang.org/x/net/html`; reword "standard library only" messages. Add `TestNoVendorDirectory`: walk the package dir, fail on any directory named `vendor`, message naming the module-zip rule.
- [ ] **Step 6: Run** `go test ./rte/ -count=1`. Expected: PASS for `TestRTEImportsNothingFromTheApp`, `TestImportSpecifiers`, `TestVendoredProseMirrorMatchesItsManifest`, `TestNoVendorDirectory`, `TestPasteNode`, `TestSchemaNode`, `TestClipboardNode`, `TestDropNode`, `TestPendingNode`. Browser files will fail to build until Task 2; if so, add `//go:build browser` to `browser_test.go`, `editor_ui_test.go`, `editor_atoms_ui_test.go` now.
- [ ] **Step 7: Gitleaks.** Run `make gitleaks`. If the bundle trips a rule, add `[[allowlists]] paths = ['''^rte/static/prosemirror/prosemirror\.js$''']` to `.gitleaks.toml` with a comment naming the generated bundle.
- [ ] **Step 8: Rewrite `rte/UPSTREAM.md`** as the record of this copy: the base titogo commit, every deliberate difference (directory rename, header line, Node runner, browser gating, boundary allowlist, and later tasks' additions), so titogo can adopt `rastrillo/rte` later. Correct the false `data-rte-t-*` claim.
- [ ] **Step 9: Commit** `Copy Tito Go's rte package as rte/` (body: why the vendor directory moved).

### Task 2: Browser tests under Rastrillo's gating, and the gate wiring

**Files:**
- Modify: `rte/browser_test.go` (`:77-79`, `:113-117`, `:121-157` in titogo numbering), `rte/editor_ui_test.go`, `rte/editor_atoms_ui_test.go`
- Modify: `Makefile:67` (`BROWSER_PKGS`), add target `rte-vendor-check`, add `rte-vendor` to `SUITE`
- Rename: `.amadan/ci.d/50-suite@33` → `50-suite@35` (keep mode 100755)

**Interfaces:**
- Consumes: Task 1's package.
- Produces: `newRTEBrowser(t)` and `serveTestPage(t)` helpers (titogo's names) that Tasks 7 and 8 reuse.

- [ ] **Step 1: Gate.** All three files start `//go:build browser`. Delete the `testing.Short()` skip and the `TITO_TEST_REQUIRE_BROWSER` branch; replace `rteBrowserPath` with `harness.ChromePath(t)`. Keep titogo's own launcher (3 attempts, 60s WS read timeout): `harness.New` is not used because its watchers fail on the deliberate 500 and `console.error` these tests provoke.
- [ ] **Step 2: Compile against chromedp v0.14.2 / cdproto 20250724.** Run `go vet -tags browser ./rte/`. Fix any call that only exists in chromedp v0.16 inside the test files. Do not bump chromedp.
- [ ] **Step 3: Run** `go test -tags browser ./rte/ -count=1`. Expected: PASS `TestEditorUI`, `TestEditorAtomsUI`.
- [ ] **Step 4: Wire the gate.** `BROWSER_PKGS` gets `rte`. New target:

```make
# The bundle is generated; rebuilding it from the pinned tarballs and
# comparing is the only way to know nobody edited it by hand.
rte-vendor-check:
	./rte/vendor-prosemirror.sh --check
```

  `SUITE` gets `rte-vendor`, mapped to that target the way other SUITE roles map (read `hack/suite.sh`). Rename the ci.d step to `@35` (`make suite-roles | wc -w` must print 35).
- [ ] **Step 5: Run** `go test ./ -run TestAmadanSuiteShardsMatchRoles -count=1`. Expected: PASS.
- [ ] **Step 6: Commit** `Run rte's browser tests under Rastrillo's gating, and check the bundle in the gate`. If CI later cannot reach registry.npmjs.org, open a discussion on the branch; do not drop the check silently.

### Task 3: Go document model and the HTML codec

**Files:**
- Create: `rte/field.go`, `rte/doc.go`, `rte/html.go`, `rte/testdata/codec/html.json`, `rte/html_test.go`, `rte/field_test.go`
- Modify: `go.mod`, `go.sum` (`golang.org/x/net`); `examples/*/go.mod|go.sum` via `go mod tidy` in each

**Interfaces:**
- Produces (exported):

```go
type Format uint8
const (HTML Format = iota; Markdown)

type Feature uint16
const (
	Heading Feature = 1 << iota
	Subheading
	Bullets
	Numbers
	Bold
	Italic
	Link
)

// Field: the zero value is the full editor storing HTML.
type Field struct {
	Format Format
	Off    Feature // features this field refuses
	Single bool    // one line of inline content (titles)
	Atoms  []Atom  // Task 8
}

func (f Field) Normalize(stored string) string
func (f Field) Render(stored string) template.HTML
func (f Field) Text(stored string) string    // lines joined by "\n", atoms by their Text
func (f Field) FormatName() string           // "html" | "markdown"
func (f Field) Allows(name string) bool      // "heading","subheading","bullets","numbers","bold","italic","link"
```

- Produces (unexported, used by Tasks 5 and 8):

```go
type lineKind uint8 // kParagraph, kHeading, kSubheading, kBullet, kNumber, kAtom
type run  struct { text string; bold, italic bool; href string; atom *atomNode }
type line struct { kind lineKind; runs []run; atom *atomNode }
type atomNode struct { name string; attrs map[string]string; text string }
func lower(doc []line, f Field) []line
func parseHTML(s string, f Field) []line
func writeHTML(doc []line) string
func linkOK(href string) bool
```

Rules the code must implement (from the spec, pinned here):

- **Writer shape:** one block per line separated by `\n`: `<p>…</p>`, `<h2>…</h2>` (heading), `<h3>…</h3>` (subheading), `<ul>\n<li>…</li>\n</ul>`, `<ol>\n<li>…</li>\n</ol>`. Consecutive same-kind list lines group into one list. Marks nest `<a href>` outside `<strong>` outside `<em>`, and adjacent runs with equal marks merge. Text escapes `& < >`; attribute values also `"`. An empty line is `<p></p>`. A document that is one empty paragraph writes `""`. Single fields write runs with no block wrapper.
- **Reader (absolute, not the paste mapper):** `h1`,`h2` → heading; `h3`–`h6` → subheading; `p`, `div` → paragraph; `li` inside `ul`/`ol` → bullet/number (nested lists flatten to their item lines); `strong`,`b` → bold; `em`,`i` → italic; `a` with `linkOK(href)` → link, else its words; `br` ends the line and starts another of the same kind; `script`, `style`, `template`, `iframe`, `object`, `noscript`, `head` subtrees dropped whole; any other element contributes its text. Every attribute except `href` on `a` (and atom attrs, Task 8) is dropped.
- **Bare top-level text** (outside any block): split on `\n`; each non-blank piece is a paragraph; blank pieces are dropped; whitespace-only text between blocks is ignored. This is what makes a plain-text value, and a scriptless person typing lines, come back as lines.
- **linkOK:** after trimming and lowercasing the scheme, `https:`, `http:`, `mailto:` only; addresses with control characters are refused. Kept as written otherwise.
- **lower:** a refused heading/subheading becomes a paragraph; refused bullets/numbers become paragraphs; refused marks are removed, words kept. `Single`: all lines join into one line with a space.
- **Render:** `writeHTML(lower(parse(stored), f))` as `template.HTML`; never the stored bytes.

- [ ] **Step 1: Write the fixtures** `rte/testdata/codec/html.json`: `[{"name","in","out","off":["heading",…],"single":false}]`. At least: each block kind round-trip; list grouping; mark order (`<em><strong><a href=…>x</a></strong></em>` → `<a href=…><strong><em>x</em></strong></a>`); `<b>`/`<i>`/`<h1>`/`<h5>` folding; `<br>` splitting in a `p` and in an `li`; empty line kept; empty document → `""`; bare text `"one\ntwo\n\nthree"` → `<p>one</p>\n<p>two</p>\n<p>three</p>`; hostile: `<script>alert(1)</script>x` → `<p>x</p>`, `<p onclick="x" style="y">a</p>` → `<p>a</p>`, `<a href="javascript:alert(1)">a</a>`, `<a href="JaVaScRiPt:…">`, `<a href="java&#x09;script:…">`, `<a href="data:text/html,…">` → words only; `<iframe>`; `http://` kept; `mailto:` kept; lowering: `off:["heading"]` turns `<h2>T</h2>` into `<p>T</p>`, `off:["link"]` keeps words; single: `<p>a</p><p>b</p>` → `a b`.
- [ ] **Step 2: Write the tests.** `TestHTMLFixtures` (for each fixture, `Field{Off: parseOff(fx.Off), Single: fx.Single}.Normalize(fx.In) == fx.Out`, and `Normalize(fx.Out) == fx.Out`); `TestRenderNeverEmitsStoredBytes` (Render of a hostile value contains no `<script`, `on`-attribute, `style=`, `javascript:`); `TestTextJoinsLines`; `TestAllowsNames` (every feature name, unknown name false); `FuzzNormalizeHTML` (idempotent; output parses with x/net/html to only `p h2 h3 ul ol li strong em a` elements and only `href` attributes).
- [ ] **Step 3: Run** `go test ./rte/ -run 'HTML|Render|Text|Allows' -count=1`. Expected: FAIL, `undefined: Field`.
- [ ] **Step 4: Implement** `field.go`, `doc.go`, `html.go` to the rules above. `go get golang.org/x/net@latest`, then `go mod tidy` in the root and in each `examples/*`.
- [ ] **Step 5: Run** the same command, then `go test ./rte/ -run FuzzNormalizeHTML -fuzz FuzzNormalizeHTML -fuzztime 60s`. Expected: PASS, no new corpus failures (commit any failing input found as a fixture after fixing).
- [ ] **Step 6: Commit** `rte: a Go document model and the HTML codec that owns every write`.

### Task 4: The HTML codec in JS, held to the same fixtures

**Files:**
- Create: `rte/static/rte-html.js`, `rte/testdata/codec_page.html`, `rte/testdata/codec_page.js`, `rte/codec_ui_test.go` (`//go:build browser`)

**Interfaces:**
- Consumes: `rte/testdata/codec/html.json` (Task 3), `makeSchema` from `rte-schema.js`.
- Produces: `export const htmlCodec = { toDoc(schema, stored), toStored(doc), partsToSlice(schema, parts) }` and `export function linkOK(href) → boolean` matching Go's `linkOK`.

- [ ] **Step 1: Write the test** `TestHTMLCodecParityUI`: serve `rte.Files()` at `/static/` and `testdata/` at `/testdata/`, open `codec_page.html` (no inline script or style; logic in `codec_page.js`), which for each fixture builds `makeSchema({single})`, runs `htmlCodec.toStored(htmlCodec.toDoc(schema, in))` with the fixture's `off` applied by the same lowering, and reports results; assert each equals `out`. The browser's `DOMParser` and `x/net/html` both implement the HTML5 tree builder, which is why this runs in a browser, not Node.
- [ ] **Step 2: Run** `go test -tags browser ./rte/ -run TestHTMLCodecParityUI -count=1`. Expected: FAIL (module not found).
- [ ] **Step 3: Implement** `rte-html.js`: parse with `DOMParser`, apply the Task 3 reader rules (including bare text), build the doc with the schema; `toStored` implements the writer rules; `partsToSlice` as titogo's `test-codec.js` does for runs. Lowering by `off` lives in the codec (`htmlCodec.withOff(off)` returning a codec) so the editor and the parity page share it.
- [ ] **Step 4: Run** again. Expected: PASS.
- [ ] **Step 5: Commit** `rte: the HTML codec in JS, held byte for byte to the Go fixtures`.

### Task 5: The Markdown codec, Go and JS

**Files:**
- Create: `rte/markdown.go`, `rte/markdown_test.go`, `rte/testdata/codec/markdown.json`, `rte/static/rte-markdown.js`, `rte/markdown_node.mjs`, `rte/markdown_node_test.go`

**Interfaces:**
- Consumes: Task 3 model, `lower`, `linkOK`.
- Produces: `parseMarkdown(s string, f Field) []line`, `writeMarkdown(doc []line) string`; `Field{Format: Markdown}` routes `Normalize`/`Render`/`Text` through them (Render still writes HTML). JS: `export const markdownCodec` with the same shape as `htmlCodec`, `withOff`.

Rules (pinned):

- **Writer:** heading `## `, subheading `### `, bullet `- `, number `N. ` numbered from 1 within each list, paragraph plain. Blank line between blocks; no blank line between items of one list. Bold `**x**`, italic `*x*`, both `***x***`, link `[words](addr)`, or `[words](<addr>)` when addr contains space, `(` or `)`. A marked run's leading and trailing spaces are written outside its delimiters (`Hello** world**` is not emphasis in Markdown; it is written `Hello **world**`). Escape with `\` in text: `\ * _ [ ] < >` and `` ` ``; at line start also `#`, `-`, `+`, and a digit run followed by `.` or `)` (escape the `.`/`)`). Empty lines: none (runs of empty lines collapse; documented loss).
- **Reader:** line-based. `# `/`## ` → heading, `### `…`###### ` → subheading, `- `/`* `/`+ ` → bullet, `\d{1,9}[.)] ` → number, anything else paragraph text. A single newline inside a paragraph starts a new paragraph line (not CommonMark's join; spec's call). Blank lines separate. Inline: `**`/`__` bold, `*`/`_` italic, where an opener is followed by non-space and a closer preceded by non-space, `_` never intraword; `[words](addr)` and `[words](<addr>)` with `linkOK`; backslash escapes any ASCII punctuation. Anything unmatched is literal text. HTML in Markdown is literal text (except the atom tag, Task 8).

- [ ] **Step 1: Fixtures** `markdown.json` (same shape as HTML's): every block kind; numbering restarts per list; mark combinations; link with spaces; escapes round-trip; a bold run with a leading space (`<p>Hello<strong> world</strong></p>` as a doc → `Hello **world**`); literal-survival cases from Review Focus 5 (`2 * 3 * 4`, `snake_case_name`, `[not a link]`, `a # b`, `1990. A year` at line start); single newline → two paragraphs; three blank lines → one break; `<script>x</script>` → literal `\<script\>x\</script\>`; `[a](javascript:alert(1))` → `a`; lowering with `off`.
- [ ] **Step 2: Tests.** Go: `TestMarkdownFixtures` (Normalize, and idempotent), `TestMarkdownRendersHTML` (Render of `**a**` is `<p><strong>a</strong></p>`), `FuzzNormalizeMarkdown` (idempotent; Text of the result equals Text of a second normalisation). Node: `TestMarkdownCodecParityNode` runs `markdown_node.mjs` with the fixtures on stdin; the script applies `markdownCodec.withOff(off)` round-trips and exits non-zero listing mismatches.
- [ ] **Step 3: Run** `go test ./rte/ -run 'Markdown' -count=1`. Expected: FAIL (undefined `parseMarkdown`).
- [ ] **Step 4: Implement** `markdown.go` and `rte-markdown.js` (no dependency in either).
- [ ] **Step 5: Run** the tests, then `-fuzz FuzzNormalizeMarkdown -fuzztime 60s`. Expected: PASS.
- [ ] **Step 6: Commit** `rte: Markdown as the optional stored format, the same in Go and JS`.

### Task 6: Icons, words, and the `rte-field` partial

**Files:**
- Modify: `icons.go` (add Lucide `bold`, `italic`, `link`, `heading-2`, `heading-3`, `list`, `list-ordered`, each with its `(Lucide: <slug>)` comment), `icons_test.go` if it lists slugs
- Create: `ui/partials/rte-field.html`
- Modify: `ui/ui_test.go` (`allPartials()` fixture; `TestAllPartialsAreDefined` list and count 41 → 42), `docs/site/templates.md:110-122` partial block
- Modify: `locales/*.toml` (12 files)
- Create: `ui/rtefield_test.go`

**Interfaces:**
- Consumes: `rte.Field` methods `FormatName`, `Allows` (Task 3) through the template data; `{{icon}}` from `ui/funcs.go:148`.
- Produces: partial `rte-field` with keys `L`, `Name`, `Label`, `Value`, `Editor` (an `rte.Field`, required), `Rows`, `Required`, `Hint`, `Error`. Markup contract for `rte-field.js` (Task 7):
  - `<textarea rst-textarea data-rst-rte data-rst-rte-format="html|markdown" data-rst-rte-off="heading numbers" data-rst-rte-atoms="" data-rst-rte-link-label=… data-rst-rte-link-hint=… data-rst-rte-link-add=… data-rst-rte-link-cancel=… data-rst-rte-link-remove=… data-rst-rte-link-invalid=…>`
  - before it, `<div role="toolbar" data-rst-rte-toolbar="{{.Name}}" aria-label=… hidden inert>` holding `<button type="button" data-cmd="bold|italic|link|heading|subheading|insertUnorderedList|insertOrderedList" aria-label=… title=…>{{icon …}}</button>` for each allowed feature, in that order, `aria-pressed="false"` on bold and italic;
  - `<div data-rst-rte-popover="{{.Name}}" data-rte-owned hidden></div>` for the link popover.

- [ ] **Step 1: Copy review.** Run the `copy-review` skill with these drafts (keys `rastrillo.ui.rte_*`): `toolbar` "Formatting"; `bold` "Bold"; `italic` "Italic"; `link` "Link"; `heading` "Heading"; `subheading` "Subheading"; `bullets` "Bulleted list"; `numbers` "Numbered list"; `link_label` "Link address"; `link_hint` "Paste or type a web or email address"; `link_add` "Add link"; `link_cancel` "Cancel"; `link_remove` "Remove link"; `link_invalid` "Start the address with https://, http:// or mailto:". Apply the approved English verbatim.
- [ ] **Step 2: Write the tests** in `ui/rtefield_test.go`: `TestRTEFieldFullToolbar` (zero `rte.Field`: seven `data-cmd` buttons in order, `data-rst-rte-format="html"`, `hidden` and `inert` on the toolbar, textarea `name`/`id` = Name, Value escaped inside the textarea); `TestRTEFieldRespectsOff` (`Off: rte.Heading|rte.Numbers`: no `heading`/`insertOrderedList` buttons, `data-rst-rte-off` lists them); `TestRTEFieldMarkdown`; `TestRTEFieldErrorAndHint` (aria-describedby and aria-invalid exactly as `field-textarea`); `TestRTEFieldWordsTranslate` (Spanish `L` gives Spanish aria-labels). Add the fixture to `allPartials()` so the smoke and self-contained tests cover it.
- [ ] **Step 3: Run** `go test ./ui/ -run 'RTEField|AllPartials|SelfContained|Smoke' -count=1`. Expected: FAIL (no template `rte-field`).
- [ ] **Step 4: Implement** the icons, the partial (wrapper repeated from `field-textarea`, not composed, as that file says), and the 14 keys in `locales/en.toml`; translate into the other eleven (no em dashes).
- [ ] **Step 5: Run** the step 3 command plus `go test ./ -run 'TestBaseCatalogsShareOneKeySet|Icon' -count=1` and `go test ./internal/docsite/ -run Partials -count=1`. Expected: PASS.
- [ ] **Step 6: Commit** `ui: an rte-field partial, the editor's toolbar icons and words`.

### Task 7: `rte-field.js`, `rte.Assets()`, and a field that works under the real CSP

**Files:**
- Create: `rte/static/rte-field.js`, `rte/styles/rastrillo.css`, `rte/testdata/field.html`, `rte/testdata/field-page.js`, `ui/rte_browser_test.go` (`//go:build browser`, `package ui_test`)
- Modify: `rte/rte.go`

**Interfaces:**
- Consumes: Task 6 markup contract; `htmlCodec`, `markdownCodec` (`withOff`); titogo's `mountAll`, `makeSchema`, `plainParts`, `pasteParts`.
- Produces:
  - Go: `func Assets() fs.FS` — every file of `Files()` plus `rte.css`, the concatenation of `Styles()`'s `prosemirror.css`, `editor.css`, `popover.css`, then `rastrillo.css`, built once.
  - JS (`rte-field.js`): `export function registerAtom(name, {inline?: spec, block?: spec, nodeView?, plugins?})` (Task 8 fills it in; here it stores into a Map); on `DOMContentLoaded` it calls `mountAll("textarea[data-rst-rte]", optionsFor)`. Mounting waits for `DOMContentLoaded` because every deferred and module script runs before it, so an app's atom module registers before any editor mounts.
  - App wiring (documented in Task 10): `a := rastrillo.NewAssets(rte.Assets()); mux.Handle("GET /rte/", http.StripPrefix("/rte/", a.Handler()))`; layout `<link rel="stylesheet" href="/rte/{{rteAsset "rte.css"}}">` and `<script type="module" src="/rte/{{rteAsset "rte-field.js"}}"></script>`.

- [ ] **Step 1: Write the test** `TestRTEFieldUnderDefaultCSP` in `ui/rte_browser_test.go` using `harness.New` (its watchers turn any CSP violation or console error into a failure) with a handler built by `rastrillo.Handler(rastrillo.Options{Mux: mux})` (default CSP), serving `/rte/` from `rte.Assets()` and a page rendering `rte-field` twice (one HTML, one `Markdown` with `Off: rte.Heading`) inside a form posting to a handler that records `form.Parse` output. Drive with real input: type "Hello", Mod-b, type " world", Enter, click the bullets button, type "item", submit. Assert the HTML field stores `<p>Hello<strong> world</strong></p>\n<ul>\n<li>item</li>\n</ul>` and the Markdown field, given the same keystrokes, stores `Hello **world**\n\n- item`. Second test `TestRTEFieldRoundTripIsStable`: load a stored value from `html.json` fixtures, submit without typing, assert byte-identical. Third `TestRTEFieldWithoutScript`: JS disabled (`emulation.SetScriptExecutionDisabled`), type `one\ntwo` into the textarea, submit, assert `<p>one</p>\n<p>two</p>`.
- [ ] **Step 2: Run** `go test -tags browser ./ui/ -run TestRTEField -count=1`. Expected: FAIL (`rte.Assets` undefined).
- [ ] **Step 3: Implement** `Assets()` as a small unexported `fs.FS` that serves `Files()` and overlays the one built `rte.css` (not `testing/fstest`, which has no place in a shipped binary), `rastrillo.css` (map each `--rte-*` from titogo's `editor.css`/`popover.css` onto the matching `tokens.css` custom property; read `ui/tokens.css` for names), and `rte-field.js` (find toolbar by `data-rst-rte-toolbar`, popover by `data-rst-rte-popover`, words from the `data-rst-rte-link-*` attributes, codec by format, `off` from `data-rst-rte-off`, `links.validate = linkOK`, paste through `pasteParts`/`plainParts` with `link: linkOK`). Set `field.dataset.placeholder` from the textarea's `placeholder`.
- [ ] **Step 4: Wire the server side.** Add `Normalize func(string) string` to `form.Field` (`form/fields.go:50-91`), applied in the `Text` and `Textarea` cases before storing and echoing, and before the Required check. Test `TestParseAppliesNormalize` in `form/fields_test.go` (Normalize returning `""` for a whitespace-only body makes a Required field fail). The browser test's handler uses `form.Field{Name: "body", Kind: form.Textarea, Normalize: editor.Normalize}`.
- [ ] **Step 5: Run** steps 2 and `go test ./form/ -run Normalize -count=1`. Expected: PASS.
- [ ] **Step 6: Commit** `rte: mount editors over rte-field, serve the package's assets, and normalise through form`.

### Task 8: Atoms, the extension point

**Files:**
- Modify: `rte/field.go`, `rte/html.go`, `rte/markdown.go`, `rte/static/rte-field.js`, `rte/static/rte-html.js`, `rte/static/rte-markdown.js`, `ui/partials/rte-field.html` (`data-rst-rte-atoms`)
- Create: `rte/atom_test.go`, `rte/testdata/codec/atoms.json`, `ui/rte_atom_browser_test.go`, `rte/testdata/test-atom.js`

**Interfaces:**
- Produces:

```go
type Atom struct {
	Name   string   // [a-z][a-z0-9-]*
	Block  bool     // owns a line; false = flows with words
	Attrs  []string // the data-* keys it keeps, without "data-"
	Render func(attrs map[string]string, text string) template.HTML // trusted app code; attrs are untrusted
	Text   func(attrs map[string]string, text string) string        // nil = text
}
func (f Field) AtomNames() string // space-separated, for data-rst-rte-atoms
```

- Stored form, both formats: inline `<span data-rst-atom="name" data-k="v">text</span>`; block `<div data-rst-atom="name" data-k="v">text</div>` alone on its line. Markdown keeps exactly that tag shape (the one HTML its reader recognises). Only declared atoms and declared attrs survive; an undeclared atom becomes its text. Attr values are text, escaped on write.
- JS: `registerAtom(name, {spec, nodeView?, plugins?})`, `spec` as `makeSchema`'s atom spec (`attrs`, `toDOM`, `parseDOM`, `text`, `draggable?`). The codecs read and write the same tag shape.

- [ ] **Step 1: Tests.** `atoms.json` fixtures (declared inline atom round-trips in both formats; undeclared → text; undeclared attr dropped; attr with `"` and `<` escaped; block atom alone on a line; block atom inside a `p` becomes text). `TestAtomFixtures` (Go, both formats). `TestAtomRenderGetsUntrustedAttrs` (Render receives the attr value unescaped and the test's renderer, built with `html/template`, escapes it). Extend `TestHTMLCodecParityUI` and `TestMarkdownCodecParityNode` to run `atoms.json` with a test atom registered. `TestRTEFieldAtom` (browser): `test-atom.js` registers inline atom `tag` with a button that inserts it; insert, submit, assert stored `<span data-rst-atom="tag" data-id="7">seven</span>` inside the paragraph; Render uses the Go renderer.
- [ ] **Step 2: Run** `go test ./rte/ -run Atom -count=1`. Expected: FAIL (undefined `Atom`).
- [ ] **Step 3: Implement.** The fuzz invariant from Task 3 becomes "no tag outside the writer's set when `Atoms` is empty"; update its comment.
- [ ] **Step 4: Run** all rte tests and the atom browser test. Expected: PASS.
- [ ] **Step 5: Commit** `rte: app atoms, declared once in Go and once in JS`.

### Task 9: The `richtext` manifest kind and `examples/blog`

**Files:**
- Modify: `manifest.go:34-38` (const `RichText Kind = "richtext"`), `:235,:240,:245` (accept it), column field `Format string` (TOML `format`, only `"markdown"` or empty, only with richtext)
- Modify: `internal/generate/templates.go:157-168` (`fieldPartial` → `rte-field`), `:173-182` (`fieldMono` false), `:393-405` (`formField` passes `Editor`); `internal/generate/actions.go:1375` (`parseCall`: `Kind: form.Textarea, Normalize: <editor>.Normalize`); `internal/generate/store.go:181-185` (`TEXT NOT NULL DEFAULT ''`), `:330` (richtext not searched: stored markup would match tag names)
- Modify: golden strings in `internal/generate/templates_test.go`, `store_test.go`, `actions_test.go`, `internal/manifest/manifest_test.go`
- Modify: `examples/blog/manifest/posts.toml`, `examples/blog/templates/posts/form.html` (lines 27 and 44), `examples/blog/internal/blog/templates/layout.html`, `examples/blog/cmd/blog/main.go:89`, `examples/blog/internal/blog/view.go` (funcs `rteAsset`), `examples/blog/actions/posts/[id]/index.GET.go:40-46`, `examples/blog/internal/blog/view.go:320-325,505-517`, `examples/blog/internal/blog/templates/pages/post.html`, `examples/blog/internal/blogtest/*`

**Interfaces:**
- Consumes: `rte.Field`, `form.Field.Normalize`, `rte-field` partial.
- Produces: for each richtext column, the generator emits one package-level `var <Resource><Field>Editor = rte.Field{Format: …}` in the generated Go, used by both `parseCall` and the data the form template receives under `Editor`. One value, no second spelling of the config.

- [ ] **Step 1: Tests.** Generator: `TestRichTextColumnGeneratesEditor` (manifest with `kind = "richtext", format = "markdown"` emits the var with `Format: rte.Markdown`, `parseCall` with `Normalize`, template call `rte-field` with `"Editor"`); `TestRichTextIsNotSearched`; manifest: `format` on a non-richtext column is an error naming the column. Blog (`internal/blogtest`): `TestPostBodyIsNormalisedOnSave` (POST `<p onclick=x>Hi</p><script>x</script>` → stored `<p>Hi</p>`); `TestOldPlainTextPostsRenderAsParagraphs` (a row stored as `"one\n\ntwo"` renders `<p>one</p>` and `<p>two</p>`); `TestPostPageRendersFormatting` (`<p><strong>b</strong></p>` renders a `strong`).
- [ ] **Step 2: Run** `go test ./internal/generate/ ./internal/manifest/ -run RichText -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** the kind and generator changes. Then `make generate-check` will show the blog's regenerated `gen/` diff.
- [ ] **Step 4: Switch the blog.** `Body` → `kind = "richtext"`; regenerate; hand-edit the ejected `form.html` to call `rte-field` with the generated editor; mount `/rte/`, link `rte.css` and `rte-field.js` in the layout; the post page renders the generated editor var's `Render(post.Body)` in place of `Paragraphs` (delete `Paragraphs` if nothing else uses it).
- [ ] **Step 5: Run** `go test ./internal/generate/ ./internal/manifest/ -count=1`, `make generate-check`, `make example-blog`. Expected: PASS.
- [ ] **Step 6: Commit** `A richtext manifest kind, and the blog's posts written in the editor`.

### Task 10: Gallery, reference docs, SKILL.md, changelog

**Files:**
- Modify: `internal/designsystem/samples.go` (entry next to `field-textarea`, `:563-581` shape), `page.go:1700-1779` (`previewScripts` entry gains `module bool`; `previewDocStyled` emits `<script type="module" src>` for it), `hashed.go:30-60` (`galleryAssets`: write `rte.Assets()` unhashed under `rte/<first 12 hex of the tree's sha256>/` so relative imports resolve and a new release still busts caches), `designsystem_test.go:716` (add `rte-field.js` to the outer-page ban list), `prose.go`, `sampleprose.go`
- Create: `docs/site/reference/rte.md`; Modify: `docs/site/nav.json`, `internal/docsite/symbols_test.go:27-73` (`"rte": "reference/rte"`), `docs/site/reference/form.md` (`Normalize`), `docs/site/reference/rastrillo.md:359` (`RichText`), manifest docs (grep `docs/site` for `kind = "textarea"`)
- Modify: `SKILL.md`, `skillmd_test.go:181` (raise `skillBudget` with the reason in the comment above it), `CHANGELOG.md` (`## Unreleased`)

**Interfaces:**
- Consumes: everything above.

- [ ] **Step 1: Copy review** for the gallery blurb and state notes and every new docs paragraph aimed at app developers (reference page intro, SKILL.md lines, changelog entry). Drafts tell the reader what to do: e.g. blurb "Use for long text people format: posts, pages, descriptions. Set `Editor` to choose what the field allows and how it is stored." Apply approved English, then add the eleven translations to `prose.go` (or English in `proseDrafts` until approved).
- [ ] **Step 2: Gallery.** Two states, "Bare" (zero Field) and "Markdown, no headings" (`Format: rte.Markdown, Off: rte.Heading|rte.Subheading`). Run `go test ./internal/designsystem/ -count=1` and `go test -tags browser ./internal/designsystem/ -run 'Enhanced|Preview' -count=1`. Expected: PASS, pages under 128 KiB.
- [ ] **Step 3: Reference page** `rte.md`: mounting the assets, the partial call, `Field`/`Format`/`Feature`, `Normalize`/`Render`/`Text`, the Markdown losses (empty lines collapse; single newline is a new line), atoms with the trust rule, the CSP note (pictures are not supported yet). Run `go test ./internal/docsite/ -count=1`. Expected: PASS (every exported symbol named).
- [ ] **Step 4: SKILL.md.** Add the smallest accurate block: when to use `rte-field`, the three wiring lines, `form.Field{Normalize: editor.Normalize}`, `kind = "richtext"`. Raise `skillBudget` to the new size with a comment naming this feature. Run `go test ./ -run SkillMD -count=1`. Expected: PASS.
- [ ] **Step 5: Changelog** entry under `## Unreleased`: `### Added: a rich-text editor field, \`rte-field\`, storing HTML or Markdown; mount \`rte.Assets()\` to use it`.
- [ ] **Step 6: Commit** `Document rte, and show rte-field in the gallery`.

### Task 11: Gate, cross-provider review, and evidence

- [ ] **Step 1: Run** `make ci`. Expected: exit 0. Then `make budget` output shows no `rte` size failure (only `.go` counts; record an exception in `.rastrillo/budgets.txt` with a reason only if `rte` passes 5,000 source or 8,000 test lines).
- [ ] **Step 2: Before/after evidence** (CONTRIBUTING.md 3): in a separate worktree at `main`, add stubs for `rte.Field` and friends so the new tests compile, run `go test ./rte/ ./form/ ./ui/ -run '<new test names>'`, and post commit, command and the `--- FAIL` output, then the passing run on the branch tip, in a discussion on the branch.
- [ ] **Step 3: Astra review** (CONTRIBUTING.md 2) from a checkout of the tip: `codex exec -m gpt-6-astra -c model_reasoning_effort=high -s read-only` with the full `git diff main...` and the branch description, asking what is wrong. Post the prompt and the whole reply in a discussion; under it, each finding and what was done (fixed with commit, or left with reason). Re-review commits pushed after it.
- [ ] **Step 4: Branch description** names the model (Claude Opus 5.5) and its reasoning setting, summarises the change, and links the spec and plan.
- [ ] **Step 5: Land** with `amadan branch merge rastrillo/rastrillo rte-editor -squash -expect <full sha> -message "<subject>\n\n<why>"`, then `make mirror`.
