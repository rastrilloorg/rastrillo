# Area A4: rendering and client

What reaches a browser: Rastrillo's own template escaper and compiled
templates, the ui components and their JavaScript, live page updates,
form parsing, uploads and downloads.

Look first at:

- **The escaper's context choice.** `internal/tmplescape/` (forked from
  html/template) and `internal/htmlctx/`: every difference from Go's
  html/template, especially where the fork decides a context the
  compiler later relies on. Then `internal/tmplc/` and
  `internal/tmplgen/`: does the compiled path escape exactly what the
  interpreted path would? Skip `tmpl/internal/corpus/*_gen.go`.
- **The runtime.** `tmpl/tmplrt/`: the escapers (`escape_*.go`),
  `typed.go` and `dynamic.go`; any value that reaches a page unescaped,
  a typed value (`template.HTML`, URL, JS) built from input, a URL
  filter that passes `javascript:` in some spelling.
- **`live` swaps.** `live/`: whose data a fragment renders, whether a
  subscription to a topic checks the reader, stream lifetime and count
  limits, HTML inserted on the client without escaping.
- **Upload sniffing, size and path.** `blobs/`: content type trusted
  from the client, a stored type that makes the browser run a file
  served from the app's origin, size limits before reading, keys or
  paths built from names.
- **ui JavaScript.** `ui/` scripts and templates: `innerHTML` and
  friends, URL handling, anything the Content-Security-Policy
  (`internal/cspallow/`, the root `securityheaders.go`) would not stop.
- **Forms and parsing.** `form/`, `view/`, `currency/`, `number/`,
  `money/`: unbounded input, panics on odd input, URL fields that accept
  dangerous schemes.
- **Downloads.** `table/` (CSV formula injection), `xlsx/`, `pdf/`:
  injection into the file and unbounded reads of uploaded sheets.
