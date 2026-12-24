package view

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// maxFormBytes caps a form post at 1 MiB, so one request cannot make the
// server hold an unbounded body in memory.
const maxFormBytes = 1 << 20

// ReadForm caps the body at 1 MiB and parses it as a URL-encoded form, or
// answers and returns false: 403 when the person's session ended while the
// body arrived, as sessions.Require answers a signed-out post, 500 when
// that could not be looked up, and 400 for a broken body. Call it before
// any database work.
func ReadForm(response http.ResponseWriter, request *http.Request) bool {
	request.Body = http.MaxBytesReader(response, request.Body, maxFormBytes)
	err := request.ParseForm()
	// Asked beside the parse: middleware may have parsed the form already,
	// and a second parse says nothing of how the first one went.
	refusal := lookagain.After(request)
	if status, text := lookagain.Answer(refusal); status != 0 {
		http.Error(response, text, status)
		return false
	}
	if err != nil {
		http.Error(response, "Bad request.", http.StatusBadRequest)
	}
	return err == nil
}
