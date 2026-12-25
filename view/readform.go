package view

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/formbody"
)

// maxFormBytes caps a form post at 1 MiB, so one request cannot make the
// server hold an unbounded body in memory.
const maxFormBytes = 1 << 20

// ReadForm caps the body at 1 MiB and parses it, as a URL-encoded form or
// as multipart/form-data, or answers and returns false: 403 when the
// person's session ended while the body arrived, as sessions.Require answers
// a signed-out post, 500 when that could not be looked up, and 400 for a
// form that is broken, too large or did not arrive whole. Call it before any
// database work.
func ReadForm(response http.ResponseWriter, request *http.Request) bool {
	return readForm(response, request, maxFormBytes)
}

// RequireForm is ReadForm in front of a handler, for one that reads its
// fields with r.FormValue or r.PostFormValue. Those drop the error of a form
// that did not arrive whole, so the handler would go on with blank fields.
// Behind RequireForm it does not run.
//
// Mount it on routes that take a form, after whatever decides who may post
// and after any smaller limit: it reads the whole body, and holds up to
// limit bytes in memory. A body that is not a form is a 400. A request
// without one goes through, and so does a GET. A route that streams an
// upload, or signs people in, does its own reading.
func RequireForm(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			if formbody.IsOther(request) {
				refuseForm(response, formbody.ErrIncomplete)
				return
			}
			if readForm(response, request, limit) {
				next.ServeHTTP(response, request)
			}
		})
	}
}

func readForm(
	response http.ResponseWriter, request *http.Request, limit int64,
) bool {
	err := formbody.Read(response, request, limit)
	if err != nil {
		refuseForm(response, err)
	}
	return err == nil
}

func refuseForm(response http.ResponseWriter, err error) {
	status, text := formbody.Answer(err)
	http.Error(response, text, status)
}
