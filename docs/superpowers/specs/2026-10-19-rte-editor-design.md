# Rich-text editor (`rte`) — design

Approved on 2026-12-18 for branch `rte-editor`. See the [picture and
source editing amendment](#2026-12-19--pictures-and-lossless-source-editing-707)
for the changes to the October design.

## Intent

Rastrillo apps need long-form text fields, such as a blog post body, that
people can format: headings, lists, bold, italic and links. Today the only
choice is a plain `<textarea>`.

Tito Go already has a rich-text editor that Paul is happy with: ProseMirror,
vendored, under a thin layer of modules (`internal/rte` in titogo). It was built
to move here. Its `UPSTREAM.md` says it "is meant to become `rastrillo/rte`" and
lists the four changes the copy needs. Paul's brief: bring it across as it is,
as a solid start, and make it configurable and extensible in Rastrillo.

The first user is an app developer building something like a post editor. The
end user is the person typing into it.

## Goals

1. **A core package `rte`** holding Tito Go's `internal/rte` (the vendored
   ProseMirror bundle, its modules, styles and tests), copied as a directory
   with only the changes `UPSTREAM.md` lists.
2. **A stored format chosen per field: HTML by default, Markdown as an
   option** (Paul's call). The server owns both formats. Every write is parsed
   and rebuilt, and every render is drawn from the parsed document, never from
   the stored bytes.
3. **A form field** that an app drops in like `field-textarea`. It is a real
   `<textarea>` that the editor enhances, so the form still works with script
   off.
4. **Per-field configuration** of what the field allows: which line kinds
   (heading, subheading, bullets, numbers) and which marks (bold, italic, link).
   The toolbar shows only what is allowed, and the server strips anything else.
   One Go value describes this and drives both the field and the server.
5. **An extension point for atoms.** These are pieces of content an app owns
   and the editor moves around whole, such as Tito's variable chips and button
   blocks. The JS side already supports them (`makeSchema({inlineAtoms,
   blockAtoms})`, `mountEditor({nodeViews, plugins, …})`). Rastrillo has to
   expose that without the app editing the package, and give the Go codecs a
   matching hook so atoms survive the save.
6. **A manifest kind `richtext`** so generated apps get the field, with
   `examples/blog`'s post `Body` switched over as the first real consumer.
7. A gallery entry, a reference page, and SKILL.md lines, as every core
   package has.

## Non-goals (this version)

- **Pictures and uploads.** Rastrillo has no upload field (blobs has `Put` and
  `PresignPut`, but nothing a form uses), and the default CSP (`img-src 'self' data:`) blocks presigned S3 URLs. `rte-upload.js`,
  `rte-pending.js` and the file half of `rte-drop.js` come across unused but
  tested, ready for a later picture feature.
- **Tito Go adopting `rastrillo/rte`** in place of its own `internal/rte`. That
  is the natural follow-up and the reason to keep the copy faithful, but it is
  Tito Go's branch to make.
- **Tito's figh codec, variable chooser, conditions, button rows and photo
  grid.** These are Tito's adapter (`internal/instance/message-*.js`), not
  `rte`. They are examples of atoms, not features to port.
- **Tables, images inline, nested lists, code blocks, colours, fonts.** The
  line-kind set is closed by design (`rte-schema.js`): one kind per line, no
  nesting. Widening it is a separate decision.
- **Collaborative editing, autosave, drafts.** Tito's autosave belongs to its
  adapter.

## Anti-goals

- **Raw HTML from the browser reaching storage or a page.** The editor makes
  the screen honest, but it is not a fence. A scriptless or hostile POST must be
  normalised the same way. A render must never emit stored bytes it did not
  just rebuild.
- **A field that only works with script on.** PRODUCT.md and DESIGN.md treat
  that as a defect.
- **Drifting from Tito Go's copy** in ways that make the later swap a
  rewrite. Changes to the shared modules should be ones Tito Go would take
  back.
- **A Markdown option that silently changes text.** A scriptless person typing
  Markdown, or a stored value written by another tool, must come back as the
  same words. Unsupported syntax stays as literal text and is never dropped.

## Constraints from Rastrillo

- **No build step, no import maps.** The modules import each other by relative
  name. Serve them from the module the way `pow` does: `rte.Assets()` is an
  `fs.FS` mounted behind `rastrillo.NewAssets`. Only entry points get hashed
  URLs, and relative imports are served unhashed with `no-cache`
  (`pow/assets.go`). Serving from the module, not vendoring into the app, also
  keeps the JS codecs and the Go codecs the same version, which is the same
  reason pow does it.
- **CSP:** `default-src 'self'`, no inline scripts, no `style` attributes in
  markup (`serve.go:451`). ProseMirror styles nodes through the CSSOM, which
  the CSP permits. Confirm this in the browser tests under Rastrillo's real
  header, not Tito's.
- **Markup uses `rst-` attributes, not classes** (`markupspelling_test.go`).
  `UPSTREAM.md` change 2 covers the attribute spelling. The editor's own
  class names (`rte-editor`, ProseMirror's `ProseMirror`) are generated by JS,
  not template markup. Check whether the spelling test reaches them, and settle
  it there.
- **First vendored third-party JS in Rastrillo.** Record the same narrow
  "generated vendor bundle" exception Tito Go's AGENTS.md has: pinned
  versions with sha512 in `manifest.txt`, a reproducible
  `vendor-prosemirror.sh`, and a `--check` in the gate.
- **Gate:** reference page and symbol coverage (`internal/docsite`), browser
  tests under `-tags browser` / `RASTRILLO_BROWSER_OPTIONAL` and in
  `BROWSER_PKGS`, `TestMain` with `budget.Main`, `SUITE` and `@N` kept in step,
  `GORM_FREE`, the SKILL.md byte ceiling, and a Node runner for the `*_node.mjs`
  tests (copy titogo's `nodetest.Run` without its resolve hook, or use
  Rastrillo's `nodetest` package if it fits).
- **Words:** `rte` owns none. It takes every string as a mount option
  (`words`, `links.words`); titogo's `UPSTREAM.md` is wrong that it reads
  `data-rte-t-*` attributes. Rastrillo's `rte-field.js` reads them from
  `data-rst-rte-*` attributes the partial renders and passes them in. New framework strings (toolbar labels, link popover) are
  `rastrillo.ui.*` keys in all eleven locales, through copy review first.
- **Gallery:** the outer gallery pages must not load enhancement scripts
  (`designsystem_test.go:716`), but each control's preview document loads
  its own (`:1207`), and each page has a 128 KiB budget. The editor is
  shown enhanced in its preview, as the other enhanced controls are.

## How it fits together

### Package layout

```
rte/
  rte.go            Files()/Styles() as today, plus Assets(): Files() plus a
                    built rte.css (Styles() and the token mapping), to mount
  config.go         Field: what one field allows (Go, drives partial + server)
  doc.go            the document model in Go: lines of runs, atoms
  html.go           HTML codec: Parse (normalise) and Write
  markdown.go       Markdown codec: Parse (normalise) and Write
  render.go         template.HTML from a stored value, via Parse then Write
  static/           titogo's static/, with vendor/prosemirror/ renamed to
                    prosemirror/ (Go's module zip drops files in a nested
                    vendor/ directory, so the bundle would not ship), plus:
    rte-html.js       the HTML codec (toDoc/toStored/partsToSlice)
    rte-markdown.js   the Markdown codec
    rte-field.js      entry point: finds [data-rst-rte] textareas and mounts them
  styles/           titogo's styles/, re-pointed at Rastrillo tokens
```

ui gets an `rte-field` partial, registered through `ui.Templates()` /
`ui.Funcs()` (`UPSTREAM.md` change 3).

**The editor's mark.** When `rte-field.js` mounts over a field named `Body`
it adds a hidden input `Body.rte` (`rte.EditorMark`; a dot cannot appear in a
manifest field name, so it never collides, as `Price.locale` does not), and
removes it again if the editor is torn down. The mark says only how the
server reads the value: `rte.Field.NormalizeFor(r, name)`, which is what a
form handler passes as `form.Field.Normalize`, reads a marked HTML field's
value as HTML and an unmarked one as plain text (escaped, then each line a
paragraph). Both readings end in `Normalize`, so a forged mark gets nothing
a hand-made HTML POST would not. A Markdown field ignores the mark. A value
that arrives without a form (an API, an import) goes through `Normalize`,
which reads an HTML field's value as HTML.

### The document model

There is one model, the one `rte-schema.js` already enforces. It is a flat list
of lines. Each line is a paragraph, heading, subheading, bullet item or
numbered item, or a block atom. ProseMirror holds consecutive items of one
list kind inside a `bullet_list`/`ordered_list` node (`rte-schema.js:62`); the
Go model stays flat and groups runs of same-kind items into one list when it
writes, as the JS codec must too. A text line holds runs of text carrying zero or
more of link, bold and italic, in that fixed nesting order, plus inline atoms.
A single-line field holds one line of runs.

Go mirrors it as plain structs. Both codecs read into it and write from it, so
"normalise" means parse and then write. Anything outside the field's
configuration is lowered on the way in: a heading in a field without headings
becomes a paragraph, and a disallowed mark keeps its words and loses the mark.

### Stored formats

**HTML (default).** The exact shapes the writer produces: `<p>`, `<h2>`,
`<h3>`, `<ul><li>`, `<ol><li>`, `<strong>`, `<em>`, `<a href>`. Links are
limited to `https:`, `http:` and `mailto:`, kept exactly as written; an
address outside those loses the link and keeps its words. (My call: titogo
allows only https and mailto and its paste path rewrites http to https, but a
general-purpose blog legitimately links to http sites, and silently changing
a destination is worse than keeping it. Rastrillo's codecs pass `link` an
allowlist that keeps http rather than reusing titogo's rewrite.) Each line
is a `<p>`, and an empty line is an empty `<p></p>`, so empty lines survive.

The storage reader is **not** `rte-paste.js`. Paste mapping is relative (the
shallowest heading in a fragment becomes a heading) and collapses blank
lines (`rte-paste.js:376`, `:433`), which would change a document on reload.
Storage reading is absolute and matches the schema's own `parseDOM`
(`rte-schema.js:61`): `<h1>`/`<h2>` are headings, `<h3>`–`<h6>`
subheadings, `<b>` bold, `<i>` italic. `<script>`, `<style>`, `<template>`,
`<iframe>`, `<noscript>` and `<head>` subtrees are dropped whole: the first
three as paste does (`rte-paste.js:53`), iframe and noscript because a
scripting browser parses their contents as raw markup text rather than words,
and head because it is metadata. Every other unrecognised element keeps its
text, `<object>` included, since its fallback content is real content. Every
attribute the writer does not write is dropped. Paste keeps its own path and
fixtures.

**Markdown (option).** CommonMark spelling of the same model: `## ` /
`### ` headings, `- ` and `1. ` lists, `**bold**`, `*italic*`,
`[words](address)`, with backslash escapes for literal punctuation. The writer
puts a blank line between paragraphs and headings and none between items of
one list. The reader recognises exactly that subset, and treats a single
newline inside a paragraph as a new line rather than joining it (a
deliberate step away from CommonMark, my call: a person typing in a
scriptless textarea means the line they started). Markdown has no spelling
for an empty paragraph, so runs of empty lines collapse to one paragraph
break; that loss is the cost of choosing Markdown, and the docs say so. Everything else, such as HTML blocks, images,
code spans, tables and nested lists, is literal text, escaped on the way out so
it reads back as the same characters.

**Parity.** Each format has a JS codec (for the editor) and a Go codec (for
the server). As in titogo (`TestMessageFormatParityNode`), a Node test runs the
same fixtures through both and requires byte-identical output. The fixtures
include pasted documents, scriptless input and hostile input.

The Markdown reader is hand-written for the subset, in both languages, rather
than built on goldmark or markdown-it. Two reasons: a full CommonMark library
accepts far more than the model can hold, and the two sides must agree
exactly. This is my call, and the builder should push back if the subset's
emphasis rules prove harder than they look. The HTML reader in Go needs a real
HTML tokenizer, `golang.org/x/net/html`, a new but standard-adjacent dependency.

### The Go API (shape, names are the builder's)

```go
// what a field allows, and how it is stored
f := rte.Field{}                                    // the full editor, HTML
f := rte.Field{Format: rte.Markdown, Off: rte.Heading | rte.Subheading | rte.Numbers}

stored, err := f.Normalize(r.PostFormValue("body"))  // on every write
html := f.Render(stored)                              // template.HTML, for display
text := f.Text(stored)                                 // plain text, for previews and search
```

`form.Parse` gets a way to run `Normalize` on a field. That might be a new
`form.Kind`, `RichText`, carrying an `rte.Field`, or a hook on `Textarea`. The
builder decides which fits `form`'s closed switch better.

### The page side

```
{{template "rte-field" (dict "L" $L "Name" "Body" "Label" "Body" "Value" .Body "Editor" .BodyEditor)}}
```

This renders a `<textarea>` carrying `data-rst-rte`, the format, the allowed
kinds and marks, and the translated words as `data-rst-rte-*` (data
attributes, as `select.js`'s `data-rst-select-filter`, so `tokens.css` needs
no new selectors and apps need not re-vendor it). Next to it is the
toolbar markup with `hidden` and `inert`, which the script reveals. The app
mounts the assets once and links `rte-field.js` as a module, as it does
`pow.js`.

Without the script, the textarea is the field, and people type plain text
into it, never markup. In an HTML field the textarea holds the stored
value's words (`Editor.Text`), and the stored HTML rides in
`data-rst-rte-value` for the editor to read when it mounts. A post without
the editor's mark is read as plain text (see "The editor's mark" above), so
every character typed is kept: "x<y" or "use <b> for bold" mean those
characters. The words survive a scriptless edit; their formatting does not,
because plain text has none. In a Markdown field the textarea holds the
Markdown, which people read and type as it is, so a scriptless edit keeps
the formatting too. This is the one place the Markdown option is clearly
better for people, and the docs say so.

A consequence for an app switching an existing plain-text column to an HTML
field: the old values are plain text, and read as HTML a `<` in them would
lose words. Escape them and normalise them once, before first use
(`examples/blog`'s `UpgradePlainBodies`).

### Extending it (atoms)

The app declares an atom once, on both sides, under one name:

- **JS:** a module the app serves registers its atom specs (`toDOM`,
  `parseDOM`, `text`) and any node views and plugins. `rte-field.js` picks
  them up by name from the textarea's `data-rst-rte-atoms` attribute. The registry
  is the builder's design. The constraint is that nothing in `rte/static`
  changes to add an atom.
- **Go:** `rte.Atom{Name, Inline bool, Attrs []string, Render func(attrs)
  template.HTML, Text func(attrs) string}` registered on the `rte.Field`.

**Trust.** `Render` is app code, trusted like the app's templates, and may
emit markup outside the writer's set. Its *input* is not: the attrs come from
stored content, so `Render` must build its output with `html/template` (or
escape every attr), and the docs say so. The render invariant below is about
markup derived from stored content, with registered atom renderers the one
named exception.

**Stored form.** In HTML, an atom is
`<span rst-atom="name" data-k="v">text</span>` for inline atoms, or the same
on a `<div>` for block atoms. In Markdown it needs a spelling. An HTML-ish
`<rst-atom …>` tag is my default, and the builder can choose another. An atom
the field does not declare is kept as its text.

This version ships the extension point, with one test atom in each language
proving it end to end. It does not ship any real atoms.

## Configuration and extension: what is in, what waits

| | This version | Later |
|---|---|---|
| Allowed line kinds and marks per field | yes, Go value drives toolbar + server | |
| Stored format per field | HTML or Markdown | others via the same codec interface |
| App atoms | extension point + one test atom | real atoms (mentions, embeds) |
| Single-line rich field (titles) | yes, `single` already exists | |
| Pictures, uploads, drag-in files | no | picture feature on top of blobs |
| Toolbar order and custom buttons | no, fixed order | if asked for |

## Testing

- **Carried across from titogo:** the boundary fence (adjusted so `rte`
  imports only the standard library and `x/net/html`), the vendor manifest
  check, and the Node tests (paste, schema, clipboard, drop, pending). The
  browser tests (`TestEditorUI`, `TestEditorAtomsUI`) run against
  `testdata/page.html` and the test codec.
- **New:**
  - Go codec tests: round-trips, normalising hostile HTML (scripts, event
    attributes, `javascript:` links, `style`), configuration lowering, and
    Markdown literal-text preservation.
  - The JS/Go parity test for each format.
  - A browser test that mounts `rte-field.js` under Rastrillo's real CSP and
    submits a form in both formats.
  - The scriptless submit path.
- **Fuzzing:** `Normalize` is idempotent (`Normalize(Normalize(x)) ==
  Normalize(x)`), and `Render` never emits a tag or attribute outside the
  writer's set when no atoms are registered. Both are good fuzz targets.

## Decided

- Bring Tito Go's editor across as it is, as a core package. (Paul)
- HTML stored by default, Markdown optional. (Paul)
- Configurable and extensible, with this version a solid start rather than
  the full set. (Paul)
- Pictures and uploads are out of this version. (my call: no upload support
  in Rastrillo yet, and the CSP blocks S3 images)
- Core package rather than an addon. (my call: it fills a gap in `form`'s
  textarea and owns no tables, which is the core test in
  `docs/site/writing-addons.md`)
- Served from the module, as pow is. (my call: no import maps, and the JS and
  Go codecs must be the same version)
- Hand-written Markdown subset in both languages. (my call, above)
- `examples/blog` is the first consumer, through a `richtext` manifest kind.
  (my call: a new manifest kind proves the path a generated app takes.) The
  blog's form is already ejected (`examples/blog/templates/posts/form.html`)
  and its reading page renders plain text (`actions/posts/[id]/index.GET.go:45`),
  so both are updated by hand alongside the generator change.
- `http:` links are kept, unchanged. (my call, above)
- Stored HTML is read by its own absolute mapping, not the paste mapper.
  (my call, above)
- Markdown: a single newline is a new line; empty lines collapse. HTML keeps
  empty lines. (my call, above)
- Atom renderers are trusted app code; their attrs are not. (my call, above)

## Left to the builder

- Exact Go names and the `form` integration (a new Kind or a hook).
- The JS atom registry's shape.
- The Markdown spelling of atoms.
- How the gallery shows the field without loading its script.
- The Node runner: titogo's copy or Rastrillo's own.
- How `rte` styles map onto Rastrillo's tokens (titogo maps its tokens onto
  `--rte-*` variables; do the same).

## 2026-12-19 · Pictures and lossless source editing (#707)

Paul approved the design on 18 December with pictures in scope. This
amendment supersedes October’s exclusion of pictures and uploads and
the description of a scriptless edit losing its formatting. It also
supersedes the rule that only a running editor can mark HTML. The rest
of the October decisions stand. See
[https://amadan.net/rastrillo/rastrillo/-/discussion/707](https://amadan.net/rastrillo/rastrillo/-/discussion/707).

### What the app owns

An ordinary `rte.Field` has no picture button, upload endpoint, preview
requests or picture schema. Set `Field.Pictures` on a multiline field
to opt in. The value is request-specific. It supplies the app’s upload
path, a draft reference, a policy for requiring descriptions, a lookup
that checks each reference and a renderer. A single-line field cannot
hold a block. An app atom named `picture` can still be used on a field
without the built-in picture feature.

The app issues a draft reference before drawing the form. It can name
a private reservation for the signed-in writer of a new message or an
existing draft and revision. No campaign row or preliminary save is
required. The form returns that reference as `body.draft` for a field
named `body`. The app must verify it against the current writer and
draft on upload, preview and save. Knowing a reference confers no rights.

One request per file goes to the app’s local path. Use a same-origin
multipart POST, with `draft` first so the app can refuse it before
reading the `file` part. Include same-origin credentials, refuse
redirects and allow cancellation. A successful response is JSON in
the shape of `rte.Picture`.

```json
{"ref":"p_42","preview":"/private/pictures/p_42","width":800,"height":600,"alt":"Boats at the pier"}
```

`ref` is an opaque identifier, one to 256 ASCII letters, digits,
underscores or hyphens. The two paths are absolute within the app,
before its base path. Use ordinary path segments, with no authority,
query, fragment, backslash, escapes or traversal. The field receives
`Base` from the page. A form under `/team` posts to `/team` plus the
upload path and loads the authenticated preview under `/team` too.
The width and height are positive intrinsic pixel dimensions. `alt`
is a suggestion that the writer can replace or clear.

The app authenticates the requests, checks permissions and the
draft revision, limits and decodes each file, handles storage and
reclaims abandoned uploads. Only the app can make a reservation
permanent or a picture public. For correomona this keeps the upload
line, catalogue, campaign transaction and private previews together.
The app still owns native file submission without script, audience
checks, mail rendering, the text alternative and the approval digest.

### What survives a save

The existing block atom spelling works in both HTML and Markdown.
Only the opaque reference and the writer’s description survive.

```html
<div data-rst-atom="picture" data-ref="p_42">Boats at the pier</div>
```

A preview path, dimensions, file, pending ID, signed URL or access
token has no place in that value. The server rebuilds it from the
document model. `Field.Read` checks a form submission and `Field.Parse`
checks a stored or imported value. Both return the canonical spelling
and the resolved pictures in reading order, including repeated uses.
Resolve each distinct reference against the app’s authorised catalogue
and require its identity to match. Use the submitted description for
each occurrence, even if the upload suggested something different.

Treat a bad reference, a failed lookup or a missing required description
as a refusal of the whole value. Keep the submitted source for correction.
`RenderChecked` rechecks the references before invoking trusted app
renderers, which must escape descriptions as they would any user text.
The string-only convenience methods fail closed. Use the methods that
return errors for saving a draft and showing a preview. An unavailable
picture in an edit has a removable placeholder and cannot be submitted
as if it had loaded.

### Editing and history

Choosing a file, pasting image files and dropping files share one
insertion path. Insert at the caret, splitting text or a list item when
necessary, or at the indicated gap between blocks. Insert a batch as
one edit. A missed drop must never replace a page of unsaved words.
Do not dereference a pasted or dragged image URL, even in clipboard
HTML that resembles the editor’s own. Only local files enter the upload
queue. The normal text paste path still handles words and formatting.

Put every placeholder in the document immediately and label it with
the file being uploaded. Queue the work in document order, with one
request in flight at a time to fit correomona’s one turn per writer.
Find a placeholder by its pending ID when its response arrives. Typing
and moving pictures while a request runs cannot move the caret back
or send a response to a neighbour. Settle outside the undo history.
Removing or undoing an unfinished insertion cancels its request or
removes its queue entry. Remember cancellation for redo. A completed
insertion can be redone without making another request.

Keep a failed placeholder, its file and the writer’s description for
retry. Announce progress and failures. Give each picture a labelled
description field, move controls and a remove button. All work with a
keyboard or touch. Keep focus useful when a control moves or vanishes.
Never overwrite a description the writer has already edited. A pending
or failed file blocks save and preview, as does a blank description
when the app requires one. The server enforces the description rule
independently. The native form also carries an incomplete state while
uploads are outstanding so a direct form submission can be refused.

### The successful control

The textarea contains escaped source, with one source switch on HTML
fields. A saved HTML value opens checked. New text starts unchecked.
An app can pass the previous choice explicitly when returning a form.
With no script or a failed mount, the source stays editable and the
switch itself sends `body.rte=1` only for intentional HTML. In plain
mode angle brackets remain literal. Markdown has no HTML marker.

Mount from the current controls, including edits made while scripts or
an atom module were loading. Do not copy a server snapshot back over
the textarea. Hide the switch on success and update it together with
the field when the editor serialises HTML. Preserve the controls on
teardown. Use the browser’s reset values on an uncancelled reset.
Repeated mounts and history restores must respect newer typing and
keep a single editor and marker per field. No local storage is needed.

Serve the module and stylesheet locally. No inline scripts, HTML style
attributes, remote images, data URLs or blob URLs are necessary for the
feature. Exercise the mounted field with a same-origin policy for
scripts, styles, connections and images and no unsafe exemptions.
