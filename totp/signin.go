package totp

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
	"amadan.net/rastrillo/rastrillo/secondfactor"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// SignIn is POST /totp/signin: verify the form's "code" against the
// pending half-session's subject and complete it through the Gate —
// the real session is the first factor's method plus "+totp". Each
// code is one of the half-session's five guesses (Gate.Guess) and one
// of the subject's own budget, which every half-session shares, so
// opening a fresh one never buys more guesses. Misses redirect to the
// Gate's confirm page with ?totp=failed, ?totp=exhausted once the
// half-session's five are spent, or ?totp=wait when the subject's
// budget has no guess left; which digits were wrong is never said.
func (handlers *Handlers) SignIn(
	response http.ResponseWriter, request *http.Request,
) {
	if handlers.pathRouted(response, request) {
		return
	}
	lookagain.Quiet(request) // the half-session is what counts here
	pending, ok := handlers.halfSession(response, request)
	if !ok {
		return
	}
	gate := handlers.cfg.Gate
	matched, err := gate.Guess(response, pending, func() (bool, error) {
		step, err := handlers.guess(pending.Subject,
			pending.Subject, request.PostFormValue("code"))
		return step >= 0, err
	})
	if refused := refusal(matched, err); refused != "" {
		handlers.cfg.Logger.Warn("rastrillo/totp: sign-in code refused")
		http.Redirect(response, request,
			gate.ConfirmPath()+"?totp="+refused, http.StatusSeeOther)
		return
	}
	if err != nil {
		handlers.fail(response, "verify", err)
		return
	}
	handlers.complete(response, request, pending)
}

// refusal is the confirm page's answer to a guess that signed nobody
// in, and "" for a right one or an error only the operator can fix.
func refusal(matched bool, err error) string {
	switch {
	case errors.Is(err, secondfactor.ErrExhausted):
		return "exhausted"
	case errors.Is(err, ErrSlowed):
		return "wait"
	case err == nil && !matched:
		return "failed"
	}
	return ""
}

// halfSession is the pending half-session SignIn redeems, answering
// for itself when there is none to redeem.
func (handlers *Handlers) halfSession(
	response http.ResponseWriter, request *http.Request,
) (secondfactor.Pending, bool) {
	if request.Method != http.MethodPost {
		http.Error(response, "method not allowed",
			http.StatusMethodNotAllowed)
		return secondfactor.Pending{}, false
	}
	if handlers.cfg.Gate == nil {
		http.Error(response, "signed out", http.StatusForbidden)
		return secondfactor.Pending{}, false
	}
	pending, ok := handlers.cfg.Gate.Pending(request)
	if !ok {
		http.Error(response, "signed out", http.StatusForbidden)
	}
	return pending, ok
}

// complete mints the session a right code earned.
func (handlers *Handlers) complete(
	response http.ResponseWriter, request *http.Request,
	pending secondfactor.Pending,
) {
	err := handlers.cfg.Gate.Complete(response, request, pending, Method)
	if errors.Is(err, secondfactor.ErrConsumed) {
		http.Redirect(response, request,
			handlers.cfg.Gate.ConfirmPath()+"?totp=failed",
			http.StatusSeeOther)
		return
	}
	if err != nil {
		handlers.fail(response, "mint session", err)
		return
	}
	http.Redirect(response, request, pending.ReturnTo, http.StatusSeeOther)
}

// StepUp is POST /totp/stepup: verify the form's "code" for the
// caller — whose session may be stale; that is the point — and rotate
// the session fresh, Method "totp", AuthTime now, which is what
// satisfies sessions.RequireFresh again. Success redirects to the
// form's same-site return_to (else "/"); a miss, or a guess the
// subject's budget had no room for, to StepUpFailedPath with return_to
// carried along.
func (handlers *Handlers) StepUp(
	response http.ResponseWriter, request *http.Request,
) {
	if handlers.pathRouted(response, request) {
		return
	}
	session, ok := handlers.stepUpSession(response, request)
	if !ok {
		return
	}
	request = handlers.cfg.Sessions.WithSession(request, session)
	code := request.PostFormValue("code")
	refusal := lookagain.After(request)
	if status, text := lookagain.Answer(refusal); status != 0 {
		http.Error(response, text, status)
		return
	}
	step, err := handlers.guess(session.Subject, session.Subject, code)
	if err != nil && !errors.Is(err, ErrSlowed) {
		handlers.fail(response, "verify", err)
		return
	}
	if step < 0 {
		handlers.cfg.Logger.Warn("rastrillo/totp: step-up code refused")
		http.Redirect(response, request, handlers.stepUpFailed(request),
			http.StatusSeeOther)
		return
	}
	err = handlers.cfg.Sessions.SignIn(response, request, sessions.Session{
		Subject: session.Subject, Method: Method, AuthTime: time.Now()})
	if err != nil {
		handlers.fail(response, "rotate session", err)
		return
	}
	http.Redirect(response, request, sessions.SafeReturn(request, "/"),
		http.StatusSeeOther)
}

// stepUpSession is the caller's session, stale or not, answering for
// itself when there is none.
func (handlers *Handlers) stepUpSession(
	response http.ResponseWriter, request *http.Request,
) (sessions.Session, bool) {
	if request.Method != http.MethodPost {
		http.Error(response, "method not allowed",
			http.StatusMethodNotAllowed)
		return sessions.Session{}, false
	}
	session, ok := sessions.Current(request)
	if !ok {
		session, ok = handlers.cfg.Sessions.From(request)
	}
	if !ok {
		http.Error(response, "signed out", http.StatusForbidden)
	}
	return session, ok
}

// stepUpFailed is StepUpFailedPath with the form's return_to.
func (handlers *Handlers) stepUpFailed(request *http.Request) string {
	failed := handlers.cfg.StepUpFailedPath
	if to := sessions.SafeReturn(request, ""); to != "" {
		failed += "&return_to=" + url.QueryEscape(to)
	}
	return failed
}
