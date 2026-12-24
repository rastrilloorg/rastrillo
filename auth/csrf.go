package auth

import (
	"net/http"

	"amadan.net/rastrillo/rastrillo/csrf"
	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// maxFormBytes bounds every form auth reads. An address, a token, a
// return_to and a proof come to a few KiB, and each of these forms is
// posted before anyone is known, so an unbounded body would let a
// stranger make the server read, and spill to disk, all they send.
const maxFormBytes = 64 << 10

// sameOrigin is a pointer to the CSRF package's SameOrigin check,
// delegating the full implementation and its proven test coverage
// to the csrf package.
func (a *Auth) sameOrigin(r *http.Request) bool {
	return csrf.SameOrigin(r, a.cfg.Origin)
}

// acceptsForm is the door every form auth handles meets first: a post
// from another origin is refused with 403, and the body of any other is
// bounded before anything parses it. These forms sign people in or out, so
// a session that ends meanwhile is no reason to refuse one. False means it
// has answered.
func (auth *Auth) acceptsForm(
	response http.ResponseWriter, request *http.Request,
) bool {
	if !auth.sameOrigin(request) {
		http.Error(response, "cross-origin form submission refused",
			http.StatusForbidden)
		return false
	}
	lookagain.Quiet(request)
	request.Body = http.MaxBytesReader(response, request.Body,
		maxFormBytes)
	return true
}
