# Forms

Never bind a request body onto a GORM model. Read each permitted field
by name (`parsed.String("Title")`), write through
`.Select("Title", "Body").Updates(...)` — `Select`'s strings are GORM
field names, the allowlist keeping unexpected fields out of columns.

Validate in the action with `parsed, err :=
visit.ReadForm(form.Field{Name: "title", Required: true},
form.Field{Name: "body", Kind: form.Textarea})`, one declaration per
field (over `form.Parse`). A field that does not parse comes back as
`op.Invalid`, and `visit.RefusedShowing(err, again)` calls your form's
`ShowAgain` with 422 (skill/code.md): render at that status, seeding
values (`parsed.String("title")`; `parsed.Echo()` is the seed-back map
for map-shaped views).

**Money:** `form.Field{Kind: form.Money, Currency: code, LocaleEcho:
true}`, code from the server; read `parsed.Minor`, store the code with it;
seed `form.SeedMoney`, draw `field-money`, show `{{money $L .Amount
.Currency}}`. Input is normalised; `Strict: true` keeps the exact
format. On edit set `Stored`: an unchanged `<Name>.seed` keeps it, so
an ambiguous seed saves. No `Currency`: legacy USD cents (`parsed.Cents`,
`""` = 0, seed `FormatCentsPlain`, show `FormatCents`). A manifest
field of kind `money` does all of this for you (SKILL.md).

**Numbers:** `form.Field{Kind: form.Number, LocaleEcho: true}`; read
`parsed.Number` (a `number.Decimal`, exact, never a float); seed
`form.SeedNumber`, draw `field-number`, show `{{number $L .Value}}`. It
reads as money does: one reading is taken, the page's own group mark
wins, two readings are refused with both named. `Strict`, `Negative`
as for money. On edit set `StoredNumber`: an unchanged seed keeps it.
Errors are `rastrillo.ui.number_*` keys with `ErrorArgs`.

**Dates:** `form.Date` and `DateTime` parse fixed layouts only, in
`Field.Location`; `form.Range(parsed, "starts", "ends")` checks
end-before-start for those two only. `form.Time` reads back as
`parsed.Time(name) (h, m int, ok bool)`, a time of day, which `Range` does
not compare. Three traps: empty, unparseable and undeclared dates
all read back as the zero time — ask `parsed.OK()`, never `IsZero`; their
error values are `rastrillo.ui.*` **keys**, not sentences, so render
`"Error" (T $L (index .Errors "Starts"))`; and `field-daterange`'s two
halves need distinct `Name`s. docs/site/forms.md

**Web addresses:** `form.URL` + `field-url` (scheme optional; errors are
keys too). Link a stored one only through `{{with safeHref .Site}}`,
show it with `displayURL`; never `<input type="url">`.

**Rich text and pictures**

Use `rte-field` with `"L" $L "Base" .Base "Editor" ed`, `Name`, `Label`
and the stored `Value`. `ed := rte.Field{}` stores HTML. For Markdown
without headings use `rte.Field{Format: rte.Markdown, Off:
rte.Heading|rte.Subheading}`. The editor hides those buttons and the
server converts headings to paragraphs. Markdown collapses blank
lines and starts a new line at each newline.

Mount `a := rastrillo.NewAssets(rte.Assets())` with
`mux.Handle("GET /rte/", http.StripPrefix("/rte/", a.Handler()))`.
Use `path` on `"/rte"+a.Path("rte.css")` and
`"/rte"+a.Path("rte-field.js")` in the layout. Load the script with
`type="module"`. Keep `rteEditor` from `ui.Funcs()` in a custom
function map. Manifest `kind = "richtext"` (optional
`format = "markdown"`) generates the text editor and form handling.
You still mount and link the assets.

For text alone use `form.Field{Name: "Body", Kind: form.Textarea,
Normalize: ed.NormalizeFor(visit.Request(), "Body")}`. HTML requires
`Body.rte=1` from the editor or the source switch. Without script the
textarea holds the source. Nonempty HTML opens checked. Pass
`"HTMLSource" false` for a plain draft. Unmarked text stays literal.
For imports use `ed.Normalize`. Convert old plain-text rows once with
`ed.Normalize(html.EscapeString(v))` before switching to HTML.
Show `ed.Render(stored)`, which rebuilds the HTML. Use `ed.Text` for
previews and search.

For pictures, create a multiline field per request and set
`ed.Pictures = &rte.Pictures{Upload: "/pictures", Draft: ref,
RequireAlt: true, Resolve: lookup, Render: draw}`. Reserve a private reference for a
new draft before the first save. Verify the writer and draft on
each request. The picker, paste and drop POST multipart `draft` then
`file` to a same-origin app path. Check the bytes and limits. Return
`rte.Picture` as JSON (`ref`, private `preview` path, `width`, `height`,
suggested `alt`). Paths omit the app prefix.

After `visit.ReadBody()` check `Body.draft` and call
`value, err := ed.Read(visit.Request(), "Body")`. On error preserve
the submitted source and choice. Save `value.Stored` and attach
`value.Pictures` together. Use `ed.Parse` for imports and
`ed.RenderChecked` for previews. `Resolve` must check each reference
against the authorised draft. `Normalize` and `NormalizeFor` panic on
fields with pictures. Keep only the reference and description in the
body. See docs/site/reference/rte.md.

For custom atoms declare `rte.Atom` in `Field.Atoms` and call
`registerAtom` from `rte-field.js` under the same name. Picture and
atom renderers are trusted. Escape user data with `html/template`.

**Uploads:** `visit.ReadForm` caps the whole post at 1 MiB. For a
larger file, cap the body before anything reads it:
`request.Body = http.MaxBytesReader(visit.Response(), request.Body,
limit)`; then stream the part from `request.MultipartReader()` into
`Put` (skill/data.md), and answer 413 past `limit`. Uncapped,
`FormFile` spools a post of any size to disk.

**After a mutation:** `visit.Flash("...")`, then `visit.Redirect(path)`,
a 303. The next page shows it in the layout's notice:
`render.go`'s `renderPage` takes it on a page drawn with 200, as
`Notice`, and `region:notice` in `layout.html` shows it.

**A labelled control is never hand-rolled:** `field-text`,
`field-textarea`, `field-select` (and the date kinds) inside `<form
rst-form>`, closed by `form-foot`. A hand-written `<label>Email
<input></label>` validates fine and renders as ragged inline labels
over an unstyled button — nothing fails, so nothing tells you. A
submit is `rst-btn="primary lg"` (form-foot writes it), never the
toolbar-sized default stretched across the column.

## Public forms

`rastrillo/pow`: sealed single-use challenge, honeypot, proof of work.
Apply `pow.Schema` BEFORE `pow.New` (else `ErrNoSchema`):
`pow.New(Config{InstanceKey, Nonces: pow.SQLNonces(writer), ScriptURL,
WorkerURL})`, the URLs where you mount
`rastrillo.NewAssets(pow.Assets())` (e.g. at `/pow/`): serve the JS from
the module, never vendor it (a copy drifting from the Go verifier fails
silently). The app owns one Guard for every form, `auth` and `password`
included, and sweeps it with `guard.Sweep(now)` from a
`background.Group` loop. Sign-in: `Difficulty: 16` (p95 under 1s at 6x
CPU throttle; default 18), `MinAge: 500ms`. Render `f := g.Form(now,
scope)`: `.Attrs` on the `<form>`, `.Fields` inside, `.Script` once per
page, `"Proof"` to `form-foot` (disabled `data-pow-submit` button,
visually hidden live region, `<noscript>`). Namespace the scope
(`myapp/contact`); it is sealed and compared. **Never cache a page carrying a challenge**
(`no-store`): every visitor gets one token. `NoProof` (token +
honeypot) needs no JavaScript; proof of work does. In a transaction:
`adm := g.Admit(r, pow.Want{Scope: s})` BEFORE `BeginTx` (one writer
connection), validate, `adm.Commit(ctx, tx)` inside (GORM:
`tx.Statement.ConnPool`); `ErrSpent` is a refusal, never a 500.
Redirect-after-POST, or without a transaction: `g.Check(r, want)`, never
inside an open tx. After a refusal render `g.Recovery(now, scope)`
(trapless; sticky via `adm.Recovered()`): it recovers the challenge, not
the visitor's answers (refilling those is the app's risk and needs an
idempotent write). Tests fill a challenge with `powtest.Fill`.
docs/site/reference/pow.md

**`pow` is friction, not a limit**, and `NoProof` costs a script
nothing. A public form whose post stores a row, sends mail or queues
work for a person also takes `rastrillo/ratelimit` budgets before the
write, one per visitor and one per target (team, address or queue):
`limits.Take(ctx, now, Budget{Key: "ip:" + clientip.From(r,
clientip.Hops(hops)), Limit: 5}, Budget{Key: "team:" + id, Limit:
100})`, `hops` being the `TrustedProxyHops` auth gets. Cap a queue in
the insert itself (`INSERT ... SELECT ... WHERE (SELECT count(*) ...)
< cap`). At a limit, or with the queue full, say so where the visitor
sees it and ask them to try later; never answer "sent" for a request
you dropped.
docs/site/reference/pow.md, docs/site/reference/ratelimit.md
