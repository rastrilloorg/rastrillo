package sessions

import (
	"strings"
	"time"
)

// Fresh reports whether sess's credential was verified within maxAge of
// now, by its AuthTime. A zero AuthTime, or oidc's markedUnknown, means
// the way in did not know when the person last proved themselves (a
// Keymail server or an OpenID provider that reports no auth_time, say),
// and a time ahead of now is a clock nobody can trust, so none of these
// is fresh. Nor is a session whose newest proof is a passkey used
// without user verification (presenceOnly): it found somebody present,
// which proves possession of the key, not the person, so it satisfies
// no step-up. The row's creation time is never used: a
// refresh or a copy moves it without any proof. Exposed for handlers
// that step up conditionally rather than per-route.
func Fresh(sess Session, maxAge time.Duration, now time.Time) bool {
	if presenceOnly(sess.Method) || !sess.AuthTime.After(markedUnknown) {
		return false
	}
	age := now.Sub(sess.AuthTime)
	return age >= 0 && age <= maxAge
}

// markedUnknown is the latest instant a way in records to mean "proved,
// but when is unknown": oidc's provider sent no auth_time, and it
// records one second into 1970, so Signed mode's auth_time stays
// nonzero. No real sign-in is that old, and the zero time is earlier.
var markedUnknown = time.Unix(1, 0)

// ReauthByLink reports whether sess can only step up by an emailed
// link: a Keymail sign-in whose server reported no auth_time, or a
// presence-only passkey. Signing in the same way again would bring no
// time or no person again, so they would be sent straight back. Every
// other way records a time, or, like an OpenID provider asked to
// prompt=login, can be made to.
func ReauthByLink(sess Session) bool {
	return sess.Method == keymailMethod && sess.AuthTime.IsZero() ||
		presenceOnly(sess.Method)
}

// presenceOnly is whether a session's newest proof is a passkey that
// verified nobody: alone, or finishing at the secondfactor Gate a
// Keymail or OpenID sign-in, whose proof time is the provider's and
// which the Gate's own AuthTime replaces with the touch's. After a link
// or a password, proved here moments before, the session stays fresh.
func presenceOnly(method string) bool {
	first, last, held := strings.Cut(method, "+")
	if !held {
		return method == presenceOnlyMethod
	}
	return last == presenceOnlyMethod && (first == keymailMethod ||
		strings.HasPrefix(first, "oidc-"))
}

// keymailMethod is the Method auth records for a Keymail sign-in.
const keymailMethod = "keymail"

// presenceOnlyMethod is passkey.MethodUnverified, which sessions cannot
// import: a passkey that found somebody present but verified nobody.
const presenceOnlyMethod = "passkey-nouv"

// StepUp is the query a freshness gate adds to the sign-in URL it sends
// sess to, a valid session proved too long ago: reauth=1, so the page
// says "confirm it's you", and force=1 too, which asks for an emailed
// link, where ReauthByLink says no other way can prove a time.
func StepUp(sess Session) string {
	if ReauthByLink(sess) {
		return "reauth=1&force=1"
	}
	return "reauth=1"
}
