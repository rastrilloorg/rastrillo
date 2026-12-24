package view

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// maxFormBytes caps a form post at 1 MiB, so one request cannot make the
// server hold an unbounded body in memory.
const maxFormBytes = 1 << 20

// ReadForm caps the body at 1 MiB and parses it, or answers and returns
// false: 403 when the person's session ended while the body arrived, as
// sessions.Require answers a signed-out post, and 400 for a broken body.
// Call it before any database work.
func ReadForm(response http.ResponseWriter, request *http.Request) bool {
	request.Body = http.MaxBytesReader(response, request.Body, maxFormBytes)
	err := request.ParseForm()
	// Asked beside the parse: middleware may have parsed the form already,
	// and a second parse says nothing of how the first one went.
	if ended := sessions.StillSignedIn(request); ended != nil {
		http.Error(response, ended.Error(), http.StatusForbidden)
		return false
	}
	if err != nil {
		http.Error(response, "Bad request.", http.StatusBadRequest)
	}
	return err == nil
}
