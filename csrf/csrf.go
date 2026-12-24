package csrf

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/apporigin"
)

// SameOrigin reports whether a state-changing request came from this
// app's own pages. Baked into the package rather than left to each app
// because hand-rolled same-origin checks are where consumers actually
// shipped bugs (vitogo's refused every write, twice, before being
// fixed).
//
// The check, in order of evidence quality:
//
//  1. Sec-Fetch-Site, when the browser sent it: "same-origin" passes,
//     "none" passes (a user-typed address bar navigation), anything
//     else fails.
//  2. Origin header: must equal the origin parameter exactly.
//  3. Referer: its origin must equal the origin parameter.
//  4. None of the three present: refuse. Every current browser sends
//     Sec-Fetch-Site or Origin on form POSTs; a request with neither is
//     not a browser form submission, and this is a browser-form
//     endpoint.
func SameOrigin(r *http.Request, origin string) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
		// fall through to Origin/Referer
	default:
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		return o == origin
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		return u.Scheme+"://"+u.Host == origin
	}
	return false
}

// Option configures Protect.
type Option func(*options)

type options struct {
	exempt map[string]bool
}

// Exempt names paths that Protect lets through without browser
// evidence. It is for a path a machine reaches, such as a payment
// provider's webhook or a carlos schedule tick: those POSTs come from a
// server, which sends no Sec-Fetch-Site, Origin or Referer, so Protect
// would refuse every one.
//
// An exempt path is not checked by this middleware at all.
// Its handler must check its own credential (a webhook
// signature, carlos.Tick) before it does anything, and refuse the
// request when the check fails. A handler that skips the check is open
// to any site on the internet.
//
// A path matches only when it equals the request's exactly: "/hook" does
// not exempt "/hook/", "/HOOK" or "/hook/x". Exempting by prefix would
// quietly cover routes added later under it. Write the path as it reads,
// "/café"; the request has to send it as a URL does, "/caf%C3%A9". No
// other spelling is exempt, such as "/%68ook" for "/hook". Exempt panics
// on a path that is empty or does not start with "/", because such a path
// can never match and the mistake should stop the app at boot, not leave
// the webhook answering 403 in production.
func Exempt(paths ...string) Option {
	for _, p := range paths {
		if !strings.HasPrefix(p, "/") {
			panic(fmt.Sprintf("csrf.Exempt: path %q must start with \"/\"", p))
		}
	}
	return func(o *options) {
		for _, p := range paths {
			o.exempt[wireSpelling(p)] = true
		}
	}
}

// punctuation puts back what a path may carry as it is, but url.URL
// encodes when it is given only the path as it reads.
var punctuation = strings.NewReplacer(
	"%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*")

// wireSpelling is path as a request sends it: encoded where a URL has to
// be, and nowhere else.
func wireSpelling(path string) string {
	return punctuation.Replace((&url.URL{Path: path}).EscapedPath())
}

// exempts reports whether the request's path is an exempt one in its one
// spelling, because chi routes on the path as it was sent and may give
// another spelling to another handler. A RawPath that EscapedPath does
// not agree with is no encoding of Path, but chi would route on it.
func (settings options) exempts(request *http.Request) bool {
	sent, raw := request.URL.EscapedPath(), request.URL.RawPath
	return settings.exempt[sent] && (raw == "" || raw == sent)
}

// Protect refuses state-changing cross-origin requests: GET, HEAD and
// OPTIONS pass untouched, and every other method must carry browser
// evidence of same-origin submission (see SameOrigin). The safe methods
// are the ones listed, because a handler mounted for every method would
// otherwise take one nobody thought to list. This
// is the family's CSRF defense — origin-checking, not tokens: every
// current browser sends Sec-Fetch-Site or Origin on form POSTs, there
// is no token to mint, store, or forget to check, and it covers
// generated and hand-written handlers alike when mounted app-wide.
//
// Options name paths to leave unchecked; see Exempt.
func Protect(origin string, opts ...Option) func(http.Handler) http.Handler {
	// Built once here, not per request, so a bad option fails at boot
	// and the request path does one map lookup.
	o := options{exempt: map[string]bool{}}
	for _, opt := range opts {
		opt(&o)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if !o.exempts(r) && !SameOrigin(r, origin) {
					http.Error(w, "cross-origin form submission refused", http.StatusForbidden)
					return
				}
			}
			apporigin.Remember(r, origin)
			next.ServeHTTP(w, r)
		})
	}
}
