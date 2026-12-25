// Package formbody reads a posted form whole or not at all. net/http says
// that a form broke off only in the error of the first ParseForm, which
// r.FormValue and r.PostFormValue drop. Every field then reads as blank,
// and a handler that goes on would write the blanks.
package formbody

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// ErrIncomplete is a form that broke off, was malformed or was too large.
// Its text is what the person is shown.
//
//lint:ignore ST1005 A person reads it, so it is a sentence.
var ErrIncomplete = errors.New("Bad request.")

// Answer is the status and the text for an error of Read or Parse.
func Answer(err error) (status int, text string) {
	if status, text = lookagain.Answer(err); status != 0 {
		return status, text
	}
	return http.StatusBadRequest, ErrIncomplete.Error()
}

// Read is Parse of a body that may hold at most limit bytes. It refuses a
// malformed query too, unless middleware has parsed the form already.
func Read(
	response http.ResponseWriter, request *http.Request, limit int64,
) error {
	fresh := request.Form == nil
	if request.Body != nil && !isWhole(request) {
		// Outermost, or ParseForm stops at 10 MB whatever the limit is.
		request.Body = http.MaxBytesReader(response, request.Body, limit)
	}
	err := read(request, limit)
	if err == nil && fresh && request.URL != nil {
		_, err = url.ParseQuery(request.URL.RawQuery)
	}
	return settle(request, err)
}

// Parse parses the form in request, and returns an error unless all of it
// arrived and the session it came with, if any, is still good. At most
// memory bytes of its files are held, and the rest go to disk.
//
// A form that middleware has parsed already keeps that parse. One that broke
// off under it is still refused, but not one that was malformed: what the
// middleware dropped is gone.
func Parse(request *http.Request, memory int64) error {
	// Only here, because ParseForm has to find a caller's MaxBytesReader
	// outermost, or it stops at 10 MB whatever the caller allows.
	if isMultipart(request) && !isWhole(request) {
		request.Body = &kept{ReadCloser: request.Body}
	}
	return settle(request, read(request, memory))
}

func read(request *http.Request, memory int64) error {
	parsed := request.PostForm != nil && !isWhole(request)
	err := parse(request, memory)
	if err == nil && IsForm(request) {
		err = finish(request, parsed)
	}
	return err
}

// settle turns err into what the person is told, and has the body say the
// same to whoever parses the form again.
func settle(request *http.Request, err error) error {
	// Asked whatever the parse says, for an error that hides this one.
	if refusal := lookagain.After(request); refusal != nil {
		err = refusal
	} else if status, _ := lookagain.Answer(err); err != nil && status == 0 {
		err = ErrIncomplete
	}
	if !IsForm(request) {
		return err
	}
	says := err
	if err == nil {
		says = io.EOF
	}
	request.Body = &kept{request.Body, says}
	return err
}

// parse goes by the body alone. ParseForm has one error for the body and the
// query, and a broken query loses no field of the form.
func parse(request *http.Request, memory int64) error {
	if !hasBody(request) {
		_ = request.ParseForm() // Fails for a nil body, which lacks nothing.
		return nil
	}
	if isMultipart(request) {
		return parseMultipart(request, memory)
	}
	if request.PostForm != nil {
		return request.ParseForm()
	}
	alone := *request
	alone.URL = nil
	err := alone.ParseForm()
	request.PostForm = alone.PostForm
	_ = request.ParseForm() // Adds the query to the fields.
	return err
}

// parseMultipart asks for the multipart parse by name, because ParseForm
// leaves a multipart body unread and marks the form as parsed, which would
// turn every field of a valid upload into nothing and let a broken one
// through. It refuses a body that was handed to MultipartReader: its fields
// are gone.
func parseMultipart(request *http.Request, memory int64) error {
	if request.MultipartForm == nil {
		request.Body = withPartAfter(request)
	}
	_ = request.ParseForm() // Reads the query, the only thing it can fail on.
	return request.ParseMultipartForm(memory)
}

// finish reads to the end of the body, where a session is looked up again
// and a connection says once more that it failed. A multipart reader stops
// at the last boundary, before either.
func finish(request *http.Request, parsed bool) error {
	// net/http drops every field of a URL-encoded form that it could not
	// read to the end, and after that a body may say no more than that it
	// has ended. So a form with a body and no field was not read whole.
	if parsed && !isMultipart(request) && len(request.PostForm) == 0 {
		return ErrIncomplete
	}
	_, err := io.Copy(io.Discard, request.Body)
	if parsed && isClosed(err) {
		return nil // By who parsed it, so there is nothing to ask.
	}
	return err
}

// kept is a body that repeats its first error. Some report one only once and
// then say that they have ended, as if the form were whole. With io.EOF it is
// the body of a form that was found whole here.
type kept struct {
	io.ReadCloser
	err error
}

func (body *kept) Read(into []byte) (int, error) {
	if body.err != nil {
		return 0, body.err
	}
	count, err := body.ReadCloser.Read(into)
	body.err = err
	return count, err
}

// isWhole goes by a body that settle left. One that was only read to its
// end is under another by the time anybody asks.
func isWhole(request *http.Request) bool {
	body, ok := request.Body.(*kept)
	return ok && body.err == io.EOF
}

// isClosed is whether err says that the server's body was closed. HTTP/2
// has an error of its own for it, which net/http does not export.
func isClosed(err error) bool {
	return errors.Is(err, http.ErrBodyReadAfterClose) ||
		err != nil && err.Error() == "body closed by handler"
}

// IsForm is whether request has a form that net/http would read. It reads a
// multipart one whatever the method.
func IsForm(request *http.Request) bool {
	switch request.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		return isMultipart(request) || hasBody(request) &&
			kind(request) == "application/x-www-form-urlencoded"
	}
	return isMultipart(request)
}

// IsOther is whether request sends a body in which net/http finds no fields,
// and says nothing of it. Nobody looks for any behind a GET.
func IsOther(request *http.Request) bool {
	reads := request.Method == http.MethodGet ||
		request.Method == http.MethodHead
	return hasBody(request) && !reads && !IsForm(request)
}

func hasBody(request *http.Request) bool {
	empty := request.Body == nil || request.Body == http.NoBody
	return !empty && request.ContentLength != 0
}

// isMultipart reads the type alone, so ParseMultipartForm refuses a post
// naming conflicting boundaries, which Go 1.27.5's ParseForm reads as no
// form.
func isMultipart(request *http.Request) bool {
	return hasBody(request) && kind(request) == "multipart/form-data"
}

func kind(request *http.Request) string {
	kind, _, _ := strings.Cut(request.Header.Get("Content-Type"), ";")
	return strings.ToLower(strings.TrimSpace(kind))
}
