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

// TestJSV2CSPAllowAddsOneSourceToOneDirective holds the helper to the
// one thing the twin needs: blob: in script-src-elem. It adds nothing
// else, keeps what the app allows, and changes no map it is given.
func TestJSV2CSPAllowAddsOneSourceToOneDirective(t *testing.T) {
	alone := map[string][]string{"script-src-elem": {"blob:"}}
	if got := JSV2CSPAllow(nil); !maps.EqualFunc(got, alone, slices.Equal) {
		t.Fatalf("JSV2CSPAllow(nil) is %q, want %q", got, alone)
	}
	own := map[string][]string{
		"img-src":         {"https://logos.example.com"},
		"script-src":      {"https://cdn.example.com"},
		"script-src-elem": {"https://elem.example.com"},
	}
	kept := maps.Clone(own)
	allow := JSV2CSPAllow(own)
	if !maps.EqualFunc(own, kept, slices.Equal) {
		t.Errorf("JSV2CSPAllow changed the map it was given: %q", own)
	}
	want := map[string][]string{
		"img-src":         {"https://logos.example.com"},
		"script-src":      {"https://cdn.example.com"},
		"script-src-elem": {"https://elem.example.com", "blob:"},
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
// what the helper's doc says it is: the framework's, with blob: where
// a browser looks for an import() and nowhere else. In particular no
// script-src is written, which a worker would fall back to.
func TestJSV2CSPAllowReachesTheHeader(t *testing.T) {
	for name, served := range map[string]struct {
		options rastrillo.Options
		want    string
	}{
		"the default policy": {
			rastrillo.Options{CSPAllow: JSV2CSPAllow(nil)},
			rastrillo.DefaultCSP + "; script-src-elem 'self' blob:",
		},
		"an app that allows a script host": {
			rastrillo.Options{CSPAllow: JSV2CSPAllow(map[string][]string{
				"script-src": {"https://cdn.example.com"},
			})},
			rastrillo.DefaultCSP +
				"; script-src 'self' https://cdn.example.com" +
				"; script-src-elem 'self' https://cdn.example.com blob:",
		},
		"an app with a script-src-elem of its own": {
			rastrillo.Options{
				CSP: "default-src 'none'; script-src 'self'; " +
					"script-src-elem 'self' https://cdn.example.com",
				CSPAllow: JSV2CSPAllow(nil),
			},
			"default-src 'none'; script-src 'self'; " +
				"script-src-elem 'self' https://cdn.example.com blob:",
		},
		"an app with a script-src and no script-src-elem": {
			rastrillo.Options{
				CSP:      "default-src 'none'; script-src 'self' 'unsafe-eval'",
				CSPAllow: JSV2CSPAllow(nil),
			},
			"default-src 'none'; script-src 'self' 'unsafe-eval'; " +
				"script-src-elem 'self' 'unsafe-eval' blob:",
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
