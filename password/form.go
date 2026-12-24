package password

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// maxFormBytes bounds the sign-in and sign-up forms: an email, a
// password, a return_to and a proof come to a few KiB, and anyone may
// post one.
const maxFormBytes = 64 << 10

// readForm bounds request's body and parses it. Whatever reads the
// body next, FormValue's multipart parse included, stops at the bound.
//
// Signing in and up need no session, so one that ends meanwhile is no
// reason to refuse.
func readForm(response http.ResponseWriter, request *http.Request) error {
	lookagain.Quiet(request)
	request.Body = http.MaxBytesReader(response, request.Body,
		maxFormBytes)
	return request.ParseForm()
}
