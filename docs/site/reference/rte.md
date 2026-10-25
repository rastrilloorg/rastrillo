# 🤖 rte

`amadan.net/rastrillo/rastrillo/rte`

`rte` is a rich-text editor for form fields. People get a toolbar for headings, lists, bold, italic and links, and your app stores what they write as HTML or Markdown.

The field is a real `<textarea>`. The editor mounts over it when the page's script runs, and the form still works when the script doesn't. The server rewrites every value it receives, whether the editor wrote it or not, so what you store and show is markup this package wrote itself.

Use it through the `rte-field` partial, as this page shows, or declare a manifest field with `kind = "richtext"`, which generates the form handling and the screens for you. See [Manifests](/docs/manifests#rich-text).

## Mounting the assets

Serve the editor's files from `rte.Assets()`, the same way you serve `pow`'s. Don't copy them into your app. The script in the page and the Go code that reads what it posts must be the same version.

```go
rteAssets := rastrillo.NewAssets(rte.Assets())
mux.Handle("GET /rte/", http.StripPrefix("/rte/", rteAssets.Handler()))
```

Then link the stylesheet and the script from your layout. Here `rteAsset` is a template function you add that calls `rteAssets.Path`:

```html
<link rel="stylesheet" href="/rte{{rteAsset "rte.css"}}">
<script type="module" src="/rte{{rteAsset "rte-field.js"}}"></script>
```

Load `rte-field.js` as a module, with `type="module"`. It imports the editor's other files by name, and the handler serves those too. Everything comes from your own origin, so the default Content-Security-Policy allows it. Pages without a rich-text field don't need either line.

## The field

Draw the field with the `rte-field` partial. It takes the same keys as `field-textarea`, plus `Editor`, which is required:

```html
{{define "content"}}{{$L := localizer $}}
<form rst-form method="post" action="/posts">
{{template "rte-field" dict "L" $L "Name" "Body" "Label" "Body" "Value" .Post.Body "Editor" .BodyEditor "Error" (index .Errors "Body")}}
{{template "form-foot" dict "L" $L "Submit" "Save"}}
</form>
{{end}}
```

`Editor` is the field's `rte.Field`, described below. `Value` is the value as you stored it. If `Editor` is missing or isn't an `rte.Field`, the render stops with an error, because a guessed format could misread what is stored.

If you build your own `template.FuncMap` instead of starting from `ui.Funcs`, add `rteEditor` to it. The partial calls it to check `Editor`.

### Field

```go
type Field struct {
	Format Format
	Off    Feature // features this field refuses
	Single bool    // one line of inline content (titles)
	Atoms  []Atom
}

type Format uint8

const (
	HTML Format = iota
	Markdown
)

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
```

A `Field` says what one field allows and how it is stored. The zero `Field` is the full editor, storing HTML.

`Format` is `HTML`, the default, or `Markdown`. Both hold the same document, and `Render` always writes HTML. [Markdown](#markdown) says what Markdown can't keep.

`Off` is the features the field doesn't offer: any of `Heading`, `Subheading`, `Bullets`, `Numbers`, `Bold`, `Italic` and `Link`, joined with `|`. The toolbar leaves out their buttons. When the server reads a value, a heading the field doesn't allow becomes a paragraph, and a mark it doesn't allow keeps its words and loses the mark.

```go
var BioEditor = rte.Field{Format: rte.Markdown, Off: rte.Heading | rte.Subheading}
```

`Off` lists what to leave out rather than what to allow, so a feature added in a later release appears in the fields you already have.

`Single` makes a one-line field, such as a title. It allows bold, italic and links, but no headings or lists, and Enter does nothing in it.

## Reading a form

```go
const EditorMark = ".rte"

func (f Field) NormalizeFor(r *http.Request, name string) func(string) string
func (f Field) Normalize(stored string) string
```

Rewrite every value before you store it. In a form handler, pass the field's `NormalizeFor` to `form.Parse`:

```go
p := form.Parse(r,
	form.Field{Name: "Title", Required: true},
	form.Field{Name: "Body", Kind: form.Textarea, Normalize: BodyEditor.NormalizeFor(r, "Body")},
)
body := p.String("Body")
```

`body` is then ready to store. `form.Parse` checks `Required` against this rewritten value, not the raw post.

`NormalizeFor` reads a value the way it was written. When the editor mounts over a field, it adds a hidden input beside it: `Body.rte` for a field named `Body`. `EditorMark` is that suffix. In an HTML field, a value posted with the mark came from the editor, and is read as HTML. A value posted without it was typed into the plain textarea, with scripts off or before the editor loaded, and is read as plain text. Every character is kept, and each line becomes a paragraph. A Markdown field ignores the mark, because its value is Markdown either way.

So without scripts, people type plain text. In an HTML field the textarea shows the stored words without their markup. Their words are saved, but the formatting is not. In a Markdown field the textarea shows the Markdown itself, which people can read and edit, formatting included. If many of your users browse without scripts, choose Markdown.

For a value that doesn't come from a form, such as an API request or an import, call `Normalize` instead. It reads an HTML field's value as HTML.

The mark only chooses how a value is read. Both readings end in `Normalize`, which drops any markup the field doesn't allow, so a forged mark gets nothing a hand-made HTML post couldn't.

## Showing a value

```go
func (f Field) Render(stored string) template.HTML
func (f Field) Text(stored string) string
```

`Render` turns a stored value into HTML for a page. It rebuilds the markup every time and never returns the stored bytes, so a value that reached your database some other way, such as an old row or a direct write, can't put its own markup on the page.

`Text` is the words without markup, one line per line. Use it for previews, list cells and search.

## Switching a plain-text column

If a column already holds plain text and you make it an HTML field, convert the old values once, before the app reads them. Read as HTML, plain text with a `<` in it can lose the words after it. Escape each value, then normalize it:

```go
stored := BodyEditor.Normalize(html.EscapeString(old))
```

Run it once per database, not on every start. The blog example's `UpgradePlainBodies` records that it has run, in the same transaction as the rewrite, so no value is escaped twice.

## Markdown

The Markdown is a small part of CommonMark: `## ` and `### ` headings, `- ` and `1. ` lists, `**bold**`, `*italic*` and `[words](address)`. Anything else, such as HTML, images, code or tables, is kept as the characters typed.

Three things work differently from HTML:

- A single newline starts a new line. CommonMark would join the two lines into one paragraph.
- Markdown can't store an empty line, so several empty lines in a row become one paragraph break.
- Bold and italic can't start or end with a space, so the space moves outside the mark. Inside a word, a few mixes of bold and italic have no Markdown spelling. If a person makes one, the editor takes the italic off that line straight away, and the bold too if it must, so the screen shows what will be saved. The words are always kept.

## Links

A link can start with `https:`, `http:` or `mailto:`, and is stored exactly as written. Any other address loses its link and keeps its words.

## Atoms

An atom is a piece of your app's own content that the editor moves around whole, such as a mention or a variable. Declare it twice under the same name: once in Go, and once in the browser.

```go
type Atom struct {
	Name  string   // [a-z][a-z0-9-]*
	Block bool     // owns a line; false = flows with words
	Attrs []string // the data-* keys it keeps, without "data-"; [a-z][a-z0-9-]*
	// Render draws the atom on a page: trusted app code, given untrusted
	// attrs. nil draws the stored tag.
	Render func(attrs map[string]string, text string) template.HTML
	// Text is what Field.Text says for the atom. nil = text, its words.
	Text func(attrs map[string]string, text string) string
}

func (f Field) Check() error
```

Add each `Atom` to the field's `Atoms`. `Block` gives it a line of its own; otherwise it sits among the words. `Attrs` lists the data attributes it keeps. A save keeps only the atoms the field declares, with their declared attributes. What happens to any other atom depends on the format. An HTML field keeps its words. A Markdown field keeps its tag as the characters typed, so your pages and `Text` show the tag itself.

Removing a declaration leaves stored values alone until each one is saved again. That save stores the words in an HTML field, or the tag as plain characters in a Markdown field. Declaring the atom again won't turn either back into an atom, though values nobody saved in between come back as atoms. So before you remove a declaration, rewrite the stored values to hold what you want instead.

`Render` draws the atom on a page, and `Text` gives its words to `Field.Text`. Leave either nil for the default: the stored tag, or the atom's words.

`Render` is your code, and is trusted like your templates. Its input is not. The attributes and the text come from stored content, which anyone who can post the form controls, and they arrive unescaped. Build the output with `html/template`, or escape every value yourself.

`Check` reports the first atom declaration the stored form can't carry, such as a badly formed name or a repeated attribute. The partial calls it, and stops the render if it fails.

In the browser, register the atom from a module of your own, linked from the same pages as `rte-field.js`:

```js
import { registerAtom } from "/rte/rte-field.js";

registerAtom("mention", {
  spec: { attrs: { id: {} }, toDOM, parseDOM, text },
  block: false,
});
```

`spec` is the atom's ProseMirror node spec. Its `attrs` must be the keys the Go `Attrs` lists. A field waits for its atoms: until every atom it declares is registered, it stays a plain textarea.

`toDOM` and any node view are your code drawing untrusted values too. Setting attributes and text is safe. Writing `innerHTML` is not.

## Lower-level pieces

```go
func Assets() fs.FS
func Files() fs.FS
func Styles() fs.FS

func (f Field) Allows(name string) bool
func (f Field) OffNames() string
func (f Field) AtomNames() string
func (f Field) FormatName() string
```

`Allows`, `OffNames`, `AtomNames` and `FormatName` are what the partial writes into the page for the script. You won't usually call them.

`Files` is the editor's scripts alone, and `Styles` is its stylesheets one by one, for an app that bundles them itself. Most apps want `Assets`.

## Not supported yet

Pictures and uploads. Rastrillo has no upload field yet, and the default Content-Security-Policy blocks images from other hosts, such as a storage bucket.
