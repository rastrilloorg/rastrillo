package crypto

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
)

// fallbackSource is the hash of the vendored file as a policy writes
// it. It is typed here, so that what the helper works out is held to
// something else. js/vendor/RECORD.md has the same hash in hex, and
//
//	openssl dgst -sha256 -binary crypto/js/vendor/noble-pq-0.7.1.mjs |
//		base64
//
// gives it again.
const fallbackSource = "'sha256-GT6c3u4jKzDdePrWVoLGElPiwQKZSDBpoiJIR6ieL4I='"

// TestJSV2CSPAllowAddsOneSourceToOneDirective holds the helper to the
// one thing the twin needs: the file's hash in script-src-elem. It adds
// nothing else, keeps what the app allows, and changes no map it is
// given.
func TestJSV2CSPAllowAddsOneSourceToOneDirective(t *testing.T) {
	alone := map[string][]string{"script-src-elem": {fallbackSource}}
	if got := JSV2CSPAllow(nil); !maps.EqualFunc(got, alone, slices.Equal) {
		t.Fatalf("JSV2CSPAllow(nil) is %q, want %q", got, alone)
	}
	// The app's list is the start of a longer one, which an append to it
	// would write into.
	elem := []string{"https://elem.example.com", "https://beyond.example.com"}
	own := map[string][]string{
		"img-src":         {"https://logos.example.com"},
		"script-src":      {"https://cdn.example.com"},
		"script-src-elem": elem[:1],
	}
	kept := maps.Clone(own)
	allow := JSV2CSPAllow(own)
	if elem[1] != "https://beyond.example.com" {
		t.Errorf("JSV2CSPAllow wrote %q past the end of the app's list",
			elem[1])
	}
	if !maps.EqualFunc(own, kept, slices.Equal) {
		t.Errorf("JSV2CSPAllow changed the map it was given: %q", own)
	}
	want := map[string][]string{
		"img-src":         {"https://logos.example.com"},
		"script-src":      {"https://cdn.example.com"},
		"script-src-elem": {"https://elem.example.com", fallbackSource},
	}
	if !maps.EqualFunc(allow, want, slices.Equal) {
		t.Errorf("JSV2CSPAllow gave %q, want %q", allow, want)
	}
	if again := JSV2CSPAllow(allow); !maps.EqualFunc(again, want,
		slices.Equal) {
		t.Errorf("JSV2CSPAllow added the source twice: %q", again)
	}
}

// policyServedV2 is the Content-Security-Policy rastrillo.Handler puts
// on a response for an app with these options.
func policyServedV2(t *testing.T, options rastrillo.Options) string {
	t.Helper()
	options.Mux = http.NewServeMux()
	handler, closeApp, err := rastrillo.Handler(options)
	if err != nil {
		t.Fatalf("rastrillo.Handler: %v", err)
	}
	t.Cleanup(func() { closeApp() })
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/crypto/pq.mjs", nil))
	return recorder.Header().Get("Content-Security-Policy")
}

// TestJSV2CSPAllowReachesTheHeader holds the policy an app serves to
// what the helper's doc says it is: the framework's, with the file's
// hash where a browser looks for a script element and nowhere else. In
// particular blob: is in none of them.
func TestJSV2CSPAllowReachesTheHeader(t *testing.T) {
	for name, served := range map[string]struct {
		options rastrillo.Options
		want    string
	}{
		"the default policy": {
			rastrillo.Options{CSPAllow: JSV2CSPAllow(nil)},
			rastrillo.DefaultCSP + "; script-src-elem 'self' " + fallbackSource,
		},
		"an app that allows a script host": {
			rastrillo.Options{CSPAllow: JSV2CSPAllow(map[string][]string{
				"script-src": {"https://cdn.example.com"},
			})},
			rastrillo.DefaultCSP +
				"; script-src 'self' https://cdn.example.com" +
				"; script-src-elem 'self' https://cdn.example.com " +
				fallbackSource,
		},
		"an app with a script-src-elem of its own": {
			rastrillo.Options{
				CSP: "default-src 'none'; script-src 'self'; " +
					"script-src-elem 'self' https://cdn.example.com",
				CSPAllow: JSV2CSPAllow(nil),
			},
			"default-src 'none'; script-src 'self'; " +
				"script-src-elem 'self' https://cdn.example.com " +
				fallbackSource,
		},
		"an app with a script-src and no script-src-elem": {
			rastrillo.Options{
				CSP:      "default-src 'none'; script-src 'self' 'unsafe-eval'",
				CSPAllow: JSV2CSPAllow(nil),
			},
			"default-src 'none'; script-src 'self' 'unsafe-eval'; " +
				"script-src-elem 'self' 'unsafe-eval' " + fallbackSource,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := policyServedV2(t, served.options); got != served.want {
				t.Errorf("the policy served is\n%s\nwant\n%s", got,
					served.want)
			}
		})
	}
}
