package passkey

import (
	"errors"
	"net/http"

	"amadan.net/rastrillo/rastrillo/secondfactor"
)

// ── the sign-in half: completing secondfactor's half-session ────────

// errSameFactor is the refusal for a passkey offered to confirm a
// sign-in a passkey opened.
var errSameFactor = errors.New(
	"a passkey cannot complete a sign-in started with a passkey")

// pending resolves the request's half-session through the Gate; with
// no Gate configured nothing can ever be pending.
func (handlers *Handlers) pending(
	request *http.Request,
) (secondfactor.Pending, bool) {
	if handlers.cfg.Gate == nil {
		return secondfactor.Pending{}, false
	}
	return handlers.cfg.Gate.Pending(request)
}

// heldByPasskey reports whether a passkey opened the half-session. The
// discover flow holds a presence-only assertion for the account's
// OTHER factor, and a second assertion, from the same key or another,
// proves the same thing again: possession of a key.
func heldByPasskey(pending secondfactor.Pending) bool {
	return pending.Method == Method || pending.Method == MethodUnverified
}

// SignInBegin is POST /passkey/signin/begin: mint an assertion
// challenge for the pending half-session's subject — the Gate flow's
// counterpart of StepUpBegin, keyed on the pending cookie instead of a
// session (there is no session yet; that is the point).
func (handlers *Handlers) SignInBegin(
	response http.ResponseWriter, request *http.Request,
) {
	if handlers.pathRouted(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed,
			map[string]string{"error": "method not allowed"})
		return
	}
	pending, ok := handlers.pending(request)
	if !ok {
		handlers.refuse(response)
		return
	}
	if heldByPasskey(pending) {
		handlers.badRequest(response, request, errSameFactor)
		return
	}
	handlers.begin(response, pending.Subject, "signin")
}

// SignInFinish is POST /passkey/signin/finish: verify the assertion
// against the pending subject's enrolled credentials, then complete
// the half-session through the Gate — single use, so a raced second
// finish loses — which mints the real session: the ORIGINAL
// first-factor method plus "+passkey", AuthTime now. The JSON answer
// carries "to" — the return_to the Gate stored — for the confirm
// page's JS to navigate.
func (handlers *Handlers) SignInFinish(
	response http.ResponseWriter, request *http.Request,
) {
	if handlers.pathRouted(response, request) {
		return
	}
	pending, ok := handlers.pending(request)
	if !ok {
		handlers.refuse(response)
		return
	}
	if heldByPasskey(pending) {
		handlers.badRequest(response, request, errSameFactor)
		return
	}
	_, assertion, ok := handlers.assert(response, sessionless(request),
		pending.Subject, "signin")
	if !ok {
		return
	}
	// Complete the half-session last, on success only — and refuse if
	// a raced (or replayed) finish already did.
	err := handlers.cfg.Gate.Complete(response, request, pending,
		methodFor(assertion))
	if errors.Is(err, secondfactor.ErrConsumed) {
		handlers.badRequest(response, request, err)
		return
	}
	if err != nil {
		handlers.fail(response, "mint session", err)
		return
	}
	writeJSON(response, http.StatusOK,
		map[string]any{"ok": true, "to": pending.ReturnTo})
}
