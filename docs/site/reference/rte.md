# 🤖 rte

`amadan.net/rastrillo/rastrillo/rte`

Use `rte-field` for text people format, such as a post or a newsletter. Writers can add headings, lists, bold, italic and links. Your app stores HTML or Markdown. To let writers [add pictures](#pictures), connect the field to your app’s upload handler.

For a generated text editor, set `kind = "richtext"` in the [manifest](/docs/manifests#rich-text) and mount the assets below. For pictures, build a field for each request so you can check who owns each draft.

## Mounting the assets

Serve the files from the same module as the Go code that reads the form. Mount the whole directory so the browser can load the modules that the entry script imports.

```go
editorAssets := rastrillo.NewAssets(rte.Assets())
mux.Handle("GET /rte/", http.StripPrefix("/rte/", editorAssets.Handler()))
editorAsset := func(name string) string {
	return "/rte" + editorAssets.Path(name)
}
```

Add `"editorAsset": editorAsset` to `ui.PagesConfig.Funcs`. On pages with the field, add these lines to the layout. Use `path` so the files also load when you serve the app under a prefix such as `/team`.

```html
<link rel="stylesheet" href="{{path $ (editorAsset "rte.css")}}">
<script type="module" src="{{path $ (editorAsset "rte-field.js")}}"></script>
```

The editor works with a Content Security Policy that allows scripts, styles, connections and images from `'self'`. It needs no inline scripts or styles. The browser loads the upload modules only for fields with pictures enabled.

## The field

Pass the stored value and an `rte.Field` as `Editor`. Start with `rte.Field{}` for HTML. Use the same configuration to read the form and render the result.

```html
{{define "content"}}{{$L := localizer $}}
<form rst-form method="post" action="{{path $ "/posts"}}">
  {{template "rte-field" dict "L" $L "Base" .Base
    "Name" "body" "Label" "Body" "Value" .Body
    "Editor" .BodyEditor "Error" (index .Errors "body")}}
  {{template "form-foot" dict "L" $L "Submit" "Save"}}
</form>
{{end}}
```

`ui.Pages` and `ui.Funcs` supply `rteEditor`, which checks the field before rendering it. A missing or invalid `Editor` stops the render. If you assemble your own function map, include the helpers from `ui.Funcs()`.

### Field

```go
type Field struct {
	Format   Format
	Off      Feature
	Single   bool
	Atoms    []Atom
	Pictures *Pictures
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

Choose `HTML` or [`Markdown`](#markdown) for storage. Both render as HTML. To leave features out of the toolbar and the stored value, combine their names with `|` in `Off`. For example, this biography field turns headings into paragraphs.

```go
var BioEditor = rte.Field{Format: rte.Markdown, Off: rte.Heading | rte.Subheading}
```

Set `Single` for a title. Writers can use bold, italic and links. Enter does nothing. Headings, lists and picture blocks need a multiline field.

## Reading a form

For a field without pictures, pass `NormalizeFor` to `visit.ReadForm` or `form.Parse`. Here `editor` is the `rte.Field` you passed to the partial. The server rewrites the input before it checks `Required`. A body with no visible text or atoms counts as empty.

```go
request := visit.Request()
parsed, err := visit.ReadForm(form.Field{
	Name: "body", Kind: form.Textarea, Required: true,
	Normalize: editor.NormalizeFor(request, "body"),
})
if err != nil {
	return err
}
body := parsed.String("body")
```

`Normalize` and `NormalizeFor` panic whenever `Pictures` is set, even for empty input. Their string result cannot report a failed picture check. Use [`Field.Read`](#pictures) for requests and `Field.Parse` for stored values.

```go
const EditorMark = ".rte"

func (f Field) NormalizeFor(r *http.Request, name string) func(string) string
func (f Field) Normalize(stored string) string
```

For an import without pictures, call `Normalize` on a value already in the field’s format. When you [switch a plain-text column](#switching-a-plain-text-column) to HTML, escape its values first.

### Without JavaScript

The textarea contains the original source. Opening the form and saving without the editor preserves formatting and picture references. For HTML fields, **Use HTML source** starts on for an existing value and off for an empty one. Pass `"HTMLSource" false` to display a plain-text draft, or pass the writer’s last choice when showing a form again.

The checked switch sends `body.rte=1`. The server treats an unmarked value as plain text, so `x<y` stays literal. The mark only selects the input format. The server still checks the content. Markdown needs no switch or mark.

The editor reads the current controls when the scripts arrive and hides the switch. It leaves the controls unchanged until it writes an edit. If you replace part of the page, call `mount()` from `rte-field.js` after inserting the new fields. Calling it again leaves mounted fields alone.

## Pictures

Set `Field.Pictures` on a multiline field. This adds the built-in `picture` block, so you can skip `registerAtom`. Leave `Pictures` nil to keep an existing field or an app-defined atom named `picture` unchanged.

For a new message, reserve a private draft reference before drawing the form. The writer can upload a picture before the first save. For an existing draft, check the writer’s access and the draft revision. Bind `resolve` to that writer and draft. Keep this configuration out of shared package variables.

```go
func messageEditor(draft string,
	resolve func(string) (rte.Picture, error),
	render func(rte.Picture) template.HTML,
) rte.Field {
	return rte.Field{Pictures: &rte.Pictures{
		Upload:     "/drafts/pictures",
		Draft:      draft,
		RequireAlt: true,
		Resolve:    resolve,
		Render:     render,
	}}
}
```

Pass `"Base" .Base` to the partial. Give `Upload` and `Preview` paths starting with `/` inside your app, before the base prefix. For instance, under `/team` the editor posts to `/team/drafts/pictures`. Use ordinary path segments with letters, digits, `-`, `_`, `.` or `~`. Leave out query strings, fragments, escapes and traversal segments.

### Accept a file

**Add picture**, dropping files and pasting image files all use the same endpoint. Expect a same-origin multipart POST per file, with the writer’s session. The first part is `draft` and the second is `file`.

1. Authenticate the writer and check the draft reference. Apply your usual request and upload limits before reading the file. For a large upload, cap the body with `http.MaxBytesReader` and stream the parts with `request.MultipartReader()`.
2. Check the file contents and dimensions. Keep the picture private to the draft and serve its preview through an authenticated route.
3. Return a successful response with `rte.Picture` as JSON. The editor refuses redirects. Use a failure status when the writer needs to retry.

```json
{"ref":"p_42","preview":"/private/pictures/p_42","width":800,"height":600,"alt":"Boats at the pier"}
```

Use an opaque `ref` of 1 to 256 ASCII letters, digits, underscores or hyphens. Return positive pixel dimensions. Supply `alt` as a single line of text, or send an empty string. Writers can change this suggestion. Set `RequireAlt` to require a description for each use.

The editor inserts placeholders at the caret or between blocks and uploads files one at a time in document order. Writers can keep typing. A missed drop leaves the draft open. If the clipboard contains words and a picture, the editor pastes the words and ignores the picture. Pasting an image URL never downloads the image.

Use **Move up**, **Move down** or **Remove picture** with the keyboard or a pointer. Removing a pending picture cancels the upload.

**Try again** resends a failed upload and keeps the description. If only the picture preview fails, **Try again** reloads the preview. The writer can keep editing and submit the form. `Field.Read` checks the picture on the server.

Pending and failed uploads block save and preview. Add `formnovalidate` to a discard button to skip the editor’s checks and discard the draft.

For uploads without JavaScript, provide your own file input and handle it in your app.

### Save and preview

Read the form body with `visit.ReadBody()` or `visit.ReadForm` first. Check `body.draft` against the current writer and draft. Build the editor with the verified reference. Then use `editor.Read(visit.Request(), "body")` for both actions.

```go
type Value struct {
	Stored   string
	Pictures []Picture
}

func (f Field) Read(r *http.Request, name string) (Value, error)
func (f Field) Parse(stored string) (Value, error)
func (f Field) RenderChecked(stored string) (template.HTML, error)
```

`Resolve` receives each distinct reference. Look it up within the authorised draft. Return the matching `Picture` with its private preview path and dimensions, or an error. A reference alone proves no right to use a picture.

Save `Value.Stored` and attach `Value.Pictures` in the same transaction. The slice follows reading order and includes each use with its own description. Reclaim abandoned uploads when their reservations expire. Both HTML and Markdown store the same block.

```html
<div data-rst-atom="picture" data-ref="p_42">Boats at the pier</div>
```

Use `Field.Parse` for stored values and imports. If a form check fails, let the writer correct the original input. For example, when your page data is a map, keep the source and choice together.

```go
data["Body"] = request.PostFormValue("body")
data["HTMLSource"] = request.PostFormValue("body"+rte.EditorMark) == "1"
```

Pass `"HTMLSource" .HTMLSource` to the partial on that form. Use `errors.Is` to distinguish these errors.

| Error | What to check |
| --- | --- |
| `ErrUpload` | A direct submission included `body.rte.incomplete=1`. Ask the writer to finish or remove unfinished pictures. |
| `ErrPicture` | Check the draft, reference, permissions and preview metadata. Give each picture its own block outside lists and other blocks, including nested blocks. |
| `ErrDescription` | Check that the description is on one line and contains text when required. |

For a preview, call `editor.RenderChecked(value.Stored)`. It checks every picture before calling `Render`. Your renderer returns trusted `template.HTML`. Use `html/template` to escape `.Alt` and to insert the authorised image address, including the app prefix where needed. Choose a delivery address appropriate to the reader. A private editor preview usually needs a session.

`Render` and `Text` return an empty string on a picture error. Use `RenderChecked` when a picture error should stop a preview or send. If you send email, include link destinations in your app’s plain-text version. `Text` includes only the link labels.

## Showing a value

```go
func (f Field) Render(stored string) template.HTML
func (f Field) Text(stored string) string
```

`Render` rebuilds the HTML from the document each time. Use it even for values you already normalised before saving.

`Text` gives you the words without markup, one line per line. It includes picture descriptions. Use it for previews, list cells and search.

## Switching a plain-text column

If the column already holds HTML in the editor’s format, keep it as it is. To switch plain text to HTML, convert the old values once, before the app reads them. Escape the text first so a `<` can’t turn words into a tag.

```go
stored := BodyEditor.Normalize(html.EscapeString(old))
```

The blog example’s `UpgradePlainBodies` records the conversion in the same transaction as the rewrite, so no value is escaped twice.

## Markdown

The editor understands `## ` and `### ` headings, `- ` and `1. ` lists, `**bold**`, `*italic*` and `[words](address)`. It also recognises declared atoms, including the picture block when enabled. Other HTML, Markdown image syntax, code and tables stay literal.

- A single newline starts a new line. CommonMark would join the two lines into one paragraph.
- Markdown can't store an empty line, so several empty lines in a row become one paragraph break.
- Bold and italic can't start or end with a space, so the space moves outside the mark. Inside a word, a few mixes of bold and italic have no Markdown spelling. If a person makes one, the editor takes the italic off that line straight away, and the bold too if it must, so the screen shows what will be saved. The words are always kept.

## Links

A link can start with `https:`, `http:` or `mailto:`, and is stored exactly as written. Any other address loses its link and keeps its words.

## Atoms

An atom is a piece of your app's own content that the editor moves around whole, such as a mention or a variable. Use the same name in Go and in the browser.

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

Add each `Atom` to the field's `Atoms`. Set `Block` to give it a line of its own. Otherwise it sits among the words. `Attrs` lists the data attributes it keeps. A save keeps only the atoms the field declares, with their declared attributes. What happens to any other atom depends on the format. An HTML field keeps its words. A Markdown field keeps its tag as the characters typed, so your pages and `Text` show the tag itself.

Removing a declaration leaves stored values alone until each one is saved again. That save stores the words in an HTML field, or the tag as plain characters in a Markdown field. Declaring the atom again won't turn either back into an atom, though values nobody saved in between come back as atoms. So before you remove a declaration, rewrite the stored values to hold what you want instead.

`Render` draws the atom on a page, and `Text` gives its words to `Field.Text`. With nil callbacks, you get the stored tag and the atom’s words.

`Render` is your code, and is trusted like your templates. Its input is not. The attributes and the text come from stored content, which anyone who can post the form controls, and they arrive unescaped. Build the output with `html/template`, or escape every value yourself.

`Check` reports the first atom declaration the stored form can't carry, such as a badly formed name or a repeated attribute. The partial calls it, and stops the render if it fails.

Register the atom in a module on the same pages as `rte-field.js`. Here the app runs at the root. Under a prefix, use the module’s prefixed URL or a relative import.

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
func (f Field) PicturePreviews(stored string) string
```

The partial uses `Allows`, `OffNames`, `AtomNames` and `FormatName` to configure the browser. `Field.PicturePreviews` supplies JSON for the saved references the writer can still see. An unavailable picture stays in the source so the writer can remove it.

`Files` is the editor's scripts alone, and `Styles` is its stylesheets one by one, for an app that bundles them itself. Most apps want `Assets`.
