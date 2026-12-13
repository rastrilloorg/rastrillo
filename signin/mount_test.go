package signin

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/passkey"
)

func listed(routes *action.Routes) []string {
	var lines []string
	for _, route := range routes.List() {
		lines = append(lines, route.Method+" "+route.Path+" "+route.Handler)
	}
	slices.Sort(lines)
	return lines
}

var passkeyRoutes = []string{
	"GET /signin/add/passkey showAddPasskey",
	"GET /signin/js/register.mjs passkeyRegisterModule",
	"GET " + PasskeyProbePath + " passkeyProbe",
	"GET /signin/js/signin.mjs passkeyModule",
	"GET /signin/js/webauthn.mjs webauthnModule",
	"POST /passkey/discover/begin passkeySignInBegin",
	"POST /passkey/discover/finish passkeySignInFinish",
	"POST /passkey/register/begin passkeyRegisterBegin",
	"POST /passkey/register/finish passkeyRegisterFinish",
}

var authenticatorRoutes = []string{
	"GET /signin/add/authenticator showAddAuthenticator",
	"POST /signin/add/authenticator addAuthenticator",
	"POST /signin/code signInWithCode",
}

var passphraseRoutes = []string{
	"GET /signin/add/passphrase showAddPassphrase",
	"GET /signin/js/reveal.mjs revealModule",
	"POST /signin/add/passphrase addPassphrase",
	"POST /signin/passphrase signInWithPassphrase",
}

var managementRoutes = []string{
	"GET /account/signin signinOptions",
	"GET /signin/faster showOffer",
	"POST /account/signin/remove removeSigninWay",
	"POST /signin/faster/later laterOffer",
}

// rastrillo routes calls an app's Routes with an empty App, whose
// *Signins is nil: Mount lists every way's routes then, all a full app
// serves, rather than stopping the listing.
func TestANilSigninsMountsEveryWay(t *testing.T) {
	var unbuilt *Signins
	routes := action.NewRecorder()
	unbuilt.Mount(routes)
	want := slices.Concat(passkeyRoutes, authenticatorRoutes,
		passphraseRoutes, managementRoutes)
	slices.Sort(want)
	if got := listed(routes); !slices.Equal(got, want) {
		t.Errorf("routes\n got %q\nwant %q", got, want)
	}
}

func TestMountRegistersEveryRoute(t *testing.T) {
	for _, row := range []struct {
		name string
		ways Ways
		want [][]string
	}{
		{"all ways", Passkey | Authenticator | Passphrase,
			[][]string{passkeyRoutes, authenticatorRoutes,
				passphraseRoutes, managementRoutes}},
		{"passkey only", Passkey,
			[][]string{passkeyRoutes, managementRoutes}},
		{"authenticator only", Authenticator,
			[][]string{authenticatorRoutes, managementRoutes}},
		{"passphrase only", Passphrase,
			[][]string{passphraseRoutes, managementRoutes}},
		{"link only", 0, nil},
	} {
		test := newRig(t, func(config *Config) { config.Ways = row.ways })
		routes := action.NewRecorder()
		test.signins.Mount(routes)
		want := slices.Concat(row.want...)
		slices.Sort(want)
		if got := listed(routes); !slices.Equal(got, want) {
			t.Errorf("%s: routes\n got %q\nwant %q", row.name, got, want)
		}
	}
}

// An app that calls op.Define must mark every Get, Post and Handle for
// rastrillo routes --check, and it cannot mark the ones Mount
// registers, so Mount marks them itself. Each is page-only: an
// operation's mark would name an operation the app never declared,
// which paritytest refuses.
func TestMountMarksEveryRoutePageOnly(t *testing.T) {
	var unbuilt *Signins
	routes := action.NewRecorder()
	unbuilt.Mount(routes)
	for _, route := range routes.List() {
		if route.PageOnly == "" || len(route.Operations) > 0 {
			t.Errorf("%s %s (%s) is marked %q, operations %q; want a "+
				"page-only reason and no operation", route.Method,
				route.Path, route.Handler, route.PageOnly,
				route.Operations)
		}
	}
}

func TestModulesServeAsJavaScript(t *testing.T) {
	test := newRig(t, nil)
	router := chi.NewRouter()
	routes := action.NewRoutes(router, nil)
	test.signins.Mount(routes)
	for _, path := range []string{WebauthnModulePath, PasskeyModulePath,
		RegisterModulePath, RevealModulePath} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response,
			httptest.NewRequest(http.MethodGet, path, nil))
		header := response.Header()
		if response.Code != http.StatusOK ||
			header.Get("Content-Type") != "text/javascript; charset=utf-8" ||
			header.Get("Cache-Control") != "no-cache" ||
			response.Body.Len() == 0 {
			t.Errorf("%s: %d %q %q, %d bytes", path, response.Code,
				header.Get("Content-Type"), header.Get("Cache-Control"),
				response.Body.Len())
		}
		again := httptest.NewRequest(http.MethodGet, path, nil)
		again.Header.Set("If-None-Match", response.Header().Get("ETag"))
		second := httptest.NewRecorder()
		router.ServeHTTP(second, again)
		if second.Code != http.StatusNotModified {
			t.Errorf("%s: revalidation answered %d", path, second.Code)
		}
	}
}

// The card waits for the probe, so a repeat visit must not ask for it
// again: its name carries its bytes' hash, and it is cached for good.
func TestTheProbeIsCachedForGood(t *testing.T) {
	test := newRig(t, nil)
	router := chi.NewRouter()
	test.signins.Mount(action.NewRoutes(router, nil))
	response := httptest.NewRecorder()
	router.ServeHTTP(response,
		httptest.NewRequest(http.MethodGet, PasskeyProbePath, nil))
	header := response.Header()
	if response.Code != http.StatusOK ||
		header.Get("Content-Type") != "text/javascript; charset=utf-8" ||
		header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!bytes.Equal(response.Body.Bytes(), passkey.ProbeJS()) {
		t.Errorf("%s: %d %q %q", PasskeyProbePath, response.Code,
			header.Get("Content-Type"), header.Get("Cache-Control"))
	}
	if !strings.Contains(PasskeyProbePath, "."+hash(passkey.ProbeJS())+".") {
		t.Errorf("%s does not carry its bytes' hash", PasskeyProbePath)
	}
}

// A signed-out post to a page that needs a session is sent to sign in,
// and reading its return_to for the way back must not read all of a
// huge body: a multipart one would spill to disk before anyone is known.
func TestASignedOutPostReadsASmallBodyAtMost(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	test := newRig(t, nil)
	router := chi.NewRouter()
	test.signins.Mount(action.NewRoutes(router, nil))
	for _, path := range []string{OfferLaterPath, OptionsRemovePath,
		AddPassphrasePath} {
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		_ = writer.WriteField("return_to", "/notes")
		part, _ := writer.CreateFormFile("junk", "junk.bin")
		_, _ = part.Write(bytes.Repeat([]byte{'z'}, 2<<20))
		_ = writer.Close()
		body := &countingBody{reader: &form}
		request := httptest.NewRequest(http.MethodPost, testOrigin+path, body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		request.Header.Set("Origin", testOrigin)
		router.ServeHTTP(httptest.NewRecorder(), request)
		if request.MultipartForm != nil {
			_ = request.MultipartForm.RemoveAll()
		}
		if body.read > 1<<20 {
			t.Errorf("POST %s signed out read %d bytes, want at most 1 MiB",
				path, body.read)
		}
	}
}
