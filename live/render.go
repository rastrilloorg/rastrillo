package live

import (
	"bytes"
	"net/http"
	"sync"

	"golang.org/x/net/html"

	"amadan.net/rastrillo/rastrillo/internal/onscreen"
)

// Render answers a request for a page whose templates are t, run from
// entry ("layout"), as the whole page or as the regions a fragment
// request names that the whole page shows, in the render order the
// package doc gives. status is the response's status, 0 meaning 200;
// a fragment answer keeps it.
//
// data builds the page data. Render calls it once, with whether this
// render shows the notice and so may take the flash, and never touches
// the flash itself. It is not called at all when the answer is a
// navigation (Elsewhere, or a GET for regions the page lacks), so the
// flash survives for the page navigated to.
//
// Everything is rendered into a buffer first. An error from data or
// from a template is returned with nothing written, so the caller can
// send its 500. An error writing the buffer to w can come after the
// status and headers are committed, when a 500 is too late.
// ui.Pages.Render is the same for an app built on ui.Pages.
//
// A whole page, one that starts with a doctype, is sent with its first
// eight images loaded eagerly, so the reader does not see them blank
// and reappear; they are fetched even when far down the page, and the
// load event waits for them (internal/onscreen says why). A fragment
// is sent as rendered.
func Render(
	w http.ResponseWriter, r *http.Request, status int, t Templates,
	entry string, data func(takeFlash bool) (any, error),
) error {
	if Elsewhere(w, r) {
		return nil
	}
	// Every page carries the notice region, so any of them may answer
	// as a fragment, and a cache must never hand one out for the other.
	NoStore(w)
	names, frag := Wanted(r)
	if frag && !Has(t, names) {
		if navigable(r) {
			return Respond(w, r, nil, nil)
		}
		// A form whose error render is another page (a 422 that
		// renders "new" for a form on the list): the whole page, with
		// its status, which live.js shows as the browser would. An
		// empty notice in its place would show nothing happening.
		frag = false
	}
	// Decided only now: a request that ended in a navigation above
	// leaves the flash for the page it lands on, and a stream refetch
	// that does not show the notice must not eat a message.
	d, err := data(!frag || TakesFlash(r))
	if err != nil {
		return err
	}
	if frag {
		// statusWriter holds the status until the first body byte, by
		// which time Respond has set Rastrillo-Regions.
		return writeShownRegions(&statusWriter{ResponseWriter: w,
			status: status}, r, t, entry, names, d)
	}
	b := pageBuffers.Get().(*bytes.Buffer)
	defer func() {
		if b.Cap() <= maxPooledBuffer {
			b.Reset()
			pageBuffers.Put(b)
		}
	}()
	b.Reset()
	// Buffered because html/template writes as it executes: a failure
	// halfway would leave half a page on the wire under a 200.
	if err := t.ExecuteTemplate(b, entry, d); err != nil {
		return err
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	if status != 0 {
		w.WriteHeader(status)
	}
	return onscreen.WritePage(w, b.Bytes())
}

// pageBuffers holds Render's whole-page buffers between requests.
var pageBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// maxPooledBuffer keeps one unusually large page from pinning its
// buffer in the pool for the life of the process.
const maxPooledBuffer = 1 << 20

// statusWriter writes status, when it is not 0, just before the first
// body byte, unless something wrote a status first (Respond's 204).
type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	s.wrote = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote && s.status != 0 {
		s.WriteHeader(s.status)
	}
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

// writeShownRegions answers a fragment request from the page itself:
// it runs entry once and sends each region asked for as the element the
// page rendered with that id, the id live.js swaps by. Run alone, a
// region would skip a check the page wraps around it, as in
// {{if .Admin}}{{template "region:audit" .}}{{end}}; taken from the
// page, it is sent only when the page showed it, and a region the page
// skipped never runs. A form (any method but GET or HEAD) whose regions
// the page all hides gets the whole page with its status, as when the
// page lacks them.
func writeShownRegions(
	response http.ResponseWriter, request *http.Request,
	templates Templates, entry string, names []string, data any,
) error {
	var page bytes.Buffer
	if err := templates.ExecuteTemplate(&page, entry, data); err != nil {
		return err
	}
	document, err := html.Parse(bytes.NewReader(page.Bytes()))
	if err != nil {
		// x/net/html refuses a page nested deeper than 512 elements,
		// which a browser still shows. A GET navigates, which live.js
		// follows as a reload, and a form gets the whole page, which
		// live.js shows as the browser would.
		if navigable(request) {
			navigate(response, request)
			return nil
		}
		return writeWhole(response, page.Bytes())
	}
	body, rendered, err := regionsOf(document, templates, names)
	if err != nil {
		return err
	}
	if len(rendered) == 0 && !navigable(request) {
		return writeWhole(response, page.Bytes())
	}
	return Respond(response, request, rendered, body)
}

// writeWhole answers with the whole page, its status and no
// Rastrillo-Regions, which live.js shows as the browser would.
func writeWhole(response http.ResponseWriter, page []byte) error {
	if response.Header().Get("Content-Type") == "" {
		response.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	if len(page) == 0 {
		// statusWriter sends a held status on the first Write, and an
		// empty answer to a form must still carry its 422.
		_, err := response.Write(page)
		return err
	}
	return onscreen.WritePage(response, page)
}

// regionsOf cuts out of document each of names that templates defines
// as a region: the first element whose id is that name.
func regionsOf(
	document *html.Node, templates Templates, names []string,
) ([]byte, []string, error) {
	var body bytes.Buffer
	var rendered []string
	for _, name := range names {
		if !defines(templates, "region:"+name) {
			continue
		}
		element := elementByID(document, name)
		if element == nil {
			continue
		}
		if err := html.Render(&body, element); err != nil {
			return nil, nil, err
		}
		rendered = append(rendered, name)
	}
	return body.Bytes(), rendered, nil
}

func elementByID(document *html.Node, id string) *html.Node {
	for node := range document.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		for _, attribute := range node.Attr {
			if attribute.Namespace == "" && attribute.Key == "id" &&
				attribute.Val == id {
				return node
			}
		}
	}
	return nil
}
