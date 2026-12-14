//go:build browser

// The twin's fallback in a real browser, under the framework's own
// headers.
//
// pq.mjs does not import the fallback file from its address. It
// fetches the file, holds the bytes to the hash it carries, and runs
// those bytes from a blob: address. Node shows what the module does
// with what it is sent. Only a browser shows the rest: that a module
// runs from such an address, that the page's policy lets it where
// crypto.JSV2CSPAllow says and refuses it elsewhere, and that nothing
// a page does to the file's own address puts other code in its place.
// So each case here is an app served by rastrillo.Handler, with no
// policy set on a response by hand.
//
// The fallback is forced in every case, so that none turns on what
// the browser has of its own. In every case that serves a file that is
// not the fallback, that file would leave a mark if it ran, and the
// mark is looked for.

package crypto_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"testing"

	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/harness"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
)

// twinMount is where these apps serve the twin.
const twinMount = "/crypto/"

// alteredMark is what the altered fallback sets if it is ever run.
const alteredMark = "alteredFallbackRan"

// alteredFallback is the fallback with one statement more. It does all
// the file does, so a page that ran it would work, and only its hash
// tells it from the file.
func alteredFallback(t *testing.T) []byte {
	t.Helper()
	bundle, err := fs.ReadFile(crypto.JSV2(), fallbackFile)
	if err != nil {
		t.Fatal(err)
	}
	return append(bundle, "\nglobalThis."+alteredMark+" = true;\n"...)
}

// fallbackApp is an app that serves the twin through rastrillo.Handler,
// with one page.
type fallbackApp struct {
	// options are the app's: its CSP and CSPAllow. made, if set, gives
	// them, and what the page's head carries, once the origin is known.
	options rastrillo.Options
	made    func(origin string) (rastrillo.Options, string)
	// slug is the app's base path, if it has one.
	slug string
	// instead answers a request for one of the twin's files with other
	// bytes, or with nil to serve the file: asking counts the requests
	// for that file from one.
	instead func(file string, asking int) []byte
	// kept has those other bytes sent as an answer a browser may keep
	// in its HTTP cache for an hour, and give again unasked.
	kept bool
}

// fallbackRig is that app under a browser, with what the browser asked
// it for and what the browser wrote in its console.
type fallbackRig struct {
	*harness.Rig
	// page is the app's page as the browser asks for it, and at is the
	// twin's directory.
	page, at string

	mu      sync.Mutex
	asked   map[string]int
	console []string
}

func (rig *fallbackRig) askedFor(path string) int {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return rig.asked[path]
}

// said is the console's lines that have every one of parts in them.
func (rig *fallbackRig) said(parts ...string) []string {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	var lines []string
	for _, line := range rig.console {
		has := true
		for _, part := range parts {
			has = has && strings.Contains(line, part)
		}
		if has {
			lines = append(lines, line)
		}
	}
	return lines
}

// resolvesFile is served beside the twin, and resolvesScript is what it
// is: a module that says where the browser would send an import, made
// from the twin's own directory, of a name only the page's import map
// gives and of the fallback's address. It imports neither.
const (
	resolvesFile   = "resolves.mjs"
	resolvesScript = `const resolved = (name) => {
	try {
		return import.meta.resolve(name);
	} catch {
		return "";
	}
};
export const named = resolved("map-in-force");
export const fallback = resolved("./vendor/noble-pq-0.7.1.mjs");
`
)

// workerScript is a module worker that uses the twin as usesFallback
// does and posts what came of it.
const workerScript = `import { selectBackends } from "./crypto/pq.mjs";
import * as twin from "./crypto/crypto-v2.mjs";
const forced = twin.withBackends(selectBackends({ native: false }));
const out = { said: await forced.backends() };
try {
	const key = await forced.signKeyFromSeed(new Uint8Array(32));
	const message = Uint8Array.of(1, 2, 3);
	const signature = await forced.signV2(key, "example/grant/v2", message);
	out.used = { loaded: await forced.verifyV2(key.pub, "example/grant/v2",
		message, signature) };
} catch (error) {
	out.used = {
		loaded: false,
		unavailable: error instanceof twin.BackendUnavailable,
		reload: error.reload === true,
		message: String(error.message),
		cause: String(error.cause?.message ?? ""),
	};
}
out.altered = globalThis.` + alteredMark + ` === true;
postMessage(out);
`

func newFallbackRig(t *testing.T, app fallbackApp) *fallbackRig {
	t.Helper()
	rigged := &fallbackRig{
		page: "/", at: twinMount, asked: map[string]int{},
	}
	if app.slug != "" {
		rigged.page = "/" + app.slug + "/"
		rigged.at = "/" + app.slug + twinMount
	}
	altered := alteredFallback(t)
	script := func(content []byte) http.HandlerFunc {
		return func(response http.ResponseWriter, request *http.Request) {
			rigged.mu.Lock()
			rigged.asked[request.URL.Path]++
			rigged.mu.Unlock()
			response.Header().Set("Content-Type", "text/javascript")
			response.Header().Set("Cache-Control", "no-store")
			response.Write(content)
		}
	}
	rigged.Rig = harness.New(t, func(origin string) http.Handler {
		options, head := app.options, ""
		if app.made != nil {
			options, head = app.made(origin)
		}
		files := http.StripPrefix(twinMount,
			http.FileServerFS(crypto.JSV2()))
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+twinMount, func(
			response http.ResponseWriter, request *http.Request,
		) {
			file := strings.TrimPrefix(request.URL.Path, twinMount)
			rigged.mu.Lock()
			rigged.asked[file]++
			asking := rigged.asked[file]
			rigged.mu.Unlock()
			if file == resolvesFile {
				script([]byte(resolvesScript))(response, request)
				return
			}
			if app.instead != nil {
				if content := app.instead(file, asking); content != nil {
					keep := "no-store"
					if app.kept {
						keep = "public, max-age=3600"
					}
					response.Header().Set("Content-Type", "text/javascript")
					response.Header().Set("Cache-Control", keep)
					response.Write(content)
					return
				}
			}
			files.ServeHTTP(response, request)
		})
		// Where an import map in these tests sends the fallback's
		// address, and a worker for the page to start.
		mux.HandleFunc("GET /alt.mjs", script(altered))
		mux.HandleFunc("GET /alt/", script(altered))
		mux.HandleFunc("GET /worker.mjs", script([]byte(workerScript)))
		mux.HandleFunc("GET /{$}", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			response.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(response, "<!doctype html><html><head>"+
				"<title>crypto v2, its fallback</title>%s</head>"+
				"<body><main>ready</main></body></html>", head)
		})
		options.Mux = mux
		if app.slug != "" {
			options.BasePath = basepath.Config{
				Origin: origin, Slug: app.slug,
			}
		}
		handler, closeApp, err := rastrillo.Handler(options)
		if err != nil {
			t.Fatalf("rastrillo.Handler: %v", err)
		}
		t.Cleanup(func() { closeApp() })
		return handler
	})
	harness.Listen(rigged.Rig, rigged.Context(), cdplog.EntryAdded,
		func(event *cdplog.EventEntryAdded) {
			rigged.mu.Lock()
			defer rigged.mu.Unlock()
			rigged.console = append(rigged.console, fmt.Sprintf(
				"%s: %s (%s)", event.Entry.Level, event.Entry.Text,
				event.Entry.URL))
		})
	return rigged
}

// fallbackSeen is what a page made of the twin on its fallback alone:
// what backends() said when it was asked first, as an app would ask to
// learn early, and then what came of using the same twin.
type fallbackSeen struct {
	Agent  string            `json:"agent"`
	Policy string            `json:"policy"`
	Said   map[string]string `json:"said"`
	Used   fallbackAttempt   `json:"used"`
	// Altered is whether code that is not the fallback's ran.
	Altered bool `json:"altered"`
	// Blobs are the blob: addresses the page made, of what type, and
	// whether each was taken back. Early is one taken back in the run
	// of script that made it, before a microtask queued at its making
	// has run: runBytes with no await does that. It is not whether the
	// import had come to an end, which nothing here can see. Chromium
	// has the bytes at once and runs them all the same, so only this
	// shows that much.
	Blobs []struct {
		Type    string `json:"type"`
		Revoked bool   `json:"revoked"`
		Early   bool   `json:"early"`
	} `json:"blobs"`
	// Control is what the case's own check came to, if it has one.
	Control string `json:"control"`
}

// usesFallback is run in the page, with the twin's directory in the
// place of %q and, in the place of %s, what the case does before the
// twin is imported. The twin is kept on the page, so a second run is a
// second call of the same module.
const usesFallback = `(async () => {
	const at = %q;
	const out = { agent: navigator.userAgent, control: "" };
	out.policy = (await fetch(location.href)).headers
		.get("Content-Security-Policy") ?? "";
	if (globalThis.blobs === undefined) {
		globalThis.blobs = [];
		const make = URL.createObjectURL, takeBack = URL.revokeObjectURL;
		URL.createObjectURL = (blob) => {
			const address = make.call(URL, blob);
			const one = { address, type: blob.type, revoked: false,
				early: false, turned: false };
			queueMicrotask(() => {
				one.turned = true;
			});
			globalThis.blobs.push(one);
			return address;
		};
		URL.revokeObjectURL = (address) => {
			for (const one of globalThis.blobs) {
				if (one.address !== address) continue;
				one.revoked = true;
				one.early = !one.turned;
			}
			return takeBack.call(URL, address);
		};
	}
	%s
	const { selectBackends } = await import(at + "pq.mjs");
	const twin = await import(at + "crypto-v2.mjs");
	globalThis.forced ??= twin.withBackends(selectBackends({ native: false }));
	const forced = globalThis.forced;
	const context = "example/grant/v2";
	out.said = await forced.backends();
	try {
		const keypair = await forced.generateV2();
		const sealed = await forced.sealV2(keypair.boxPub, context, null,
			Uint8Array.of(1, 2, 3));
		const opened = await forced.openV2(keypair, context, null, sealed);
		const signature = await forced.signV2(keypair, context, opened);
		out.used = { loaded: opened.join() === "1,2,3" && await forced
			.verifyV2(keypair.signPub, context, opened, signature) };
	} catch (error) {
		out.used = {
			loaded: false,
			unavailable: error instanceof twin.BackendUnavailable,
			reload: error.reload === true,
			message: String(error.message),
			cause: String(error.cause?.message ?? ""),
		};
	}
	out.altered = globalThis.` + alteredMark + ` === true;
	out.blobs = globalThis.blobs
		.map(({ type, revoked, early }) => ({ type, revoked, early }));
	return out;
})()`

// load loads the app's page afresh.
func (rig *fallbackRig) load() {
	rig.Run(chromedp.Navigate(rig.Origin + rig.page))
}

// use uses the twin in the page that is loaded, after first, which is
// JavaScript for the case's own preparation.
func (rig *fallbackRig) use(t *testing.T, first string) fallbackSeen {
	t.Helper()
	seen := harness.Evaluate[fallbackSeen](rig.Rig,
		fmt.Sprintf(usesFallback, rig.at, first), chromedp.EvalAwaitPromise)
	t.Logf("%s", seen.Agent)
	t.Logf("the page's policy: %s", seen.Policy)
	t.Logf("backends(), asked first: %v", seen.Said)
	t.Logf("the twin on its fallback: %+v", seen.Used)
	t.Logf("blob: addresses made: %+v", seen.Blobs)
	for _, line := range rig.said() {
		t.Logf("the console: %s", line)
	}
	if !strings.Contains(seen.Policy, "default-src 'self'") {
		t.Fatalf("the page was served with the policy %q, which is not "+
			"the framework's", seen.Policy)
	}
	if seen.Altered {
		t.Errorf("code that is not the fallback's ran in the page")
	}
	return seen
}

// ran requires that the fallback ran and works: every part that can be
// the fallback's is, and a seal, an open, a signature and a
// verification came out right.
func (seen fallbackSeen) ran(t *testing.T) {
	t.Helper()
	for _, part := range []string{
		"shake256", "sha3_256", "mlkem", "p384Point", "mldsa",
	} {
		if seen.Said[part] != "noble" {
			t.Errorf("backends() said %q of %s, want noble: %v",
				seen.Said[part], part, seen.Said)
		}
	}
	if !seen.Used.Loaded {
		t.Errorf("the twin on its fallback gave %+v, want it working",
			seen.Used)
	}
}

// noFallback requires that the twin had no fallback, said so before it
// was used and when it was, in words that have why in them, and marked
// the failure as one it does not keep.
func (seen fallbackSeen) noFallback(t *testing.T, why string) {
	t.Helper()
	for _, part := range []string{"kem", "mldsa"} {
		if said := seen.Said[part]; !strings.HasPrefix(said,
			"unavailable: ") || !strings.Contains(said, why) {
			t.Errorf("backends() said %q of %s, want unavailable: … %s",
				said, part, why)
		}
	}
	if seen.Used.Loaded || !seen.Used.Unavailable || !seen.Used.Reload ||
		!strings.Contains(seen.Used.Message, why) {
		t.Errorf("the twin on its fallback gave %+v, want "+
			"BackendUnavailable, marked, saying: %s", seen.Used, why)
	}
}

// policyLine is what both Chromiums tried say of something the page's
// policy refused. WebKit says it otherwise, and is not driven here.
const policyLine = "Content Security Policy"

const (
	whyNotTheFile = "is not the file this rastrillo was built with"
	whyRefused    = "has to allow blob: in script-src-elem, which " +
		"crypto.JSV2CSPAllow adds"
)

// TestJSTwinV2FallbackRunsWhereTheAppAllowsIt is the helper used as
// its doc says, and the two policies that show which directive a
// browser holds the import to. The file is asked for once, held to its
// hash, and run from one blob: address, which is then taken back.
func TestJSTwinV2FallbackRunsWhereTheAppAllowsIt(t *testing.T) {
	const elem = "script-src-elem 'self' blob:"
	cases := map[string]struct {
		app  fallbackApp
		want string
	}{
		"the default policy and JSV2CSPAllow": {fallbackApp{
			options: rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(nil)},
		}, elem},
		"under a base path": {fallbackApp{
			options: rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(nil)},
			slug:    "acme",
		}, elem},
		"an app that allows a script host too": {fallbackApp{
			options: rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(
				map[string][]string{
					"script-src": {"https://cdn.example.com"},
				})},
		}, "script-src-elem 'self' https://cdn.example.com blob:"},
		"blob: in script-src-elem, and a script-src without it": {
			fallbackApp{options: rastrillo.Options{
				CSP: "default-src 'self'; script-src 'self'; " + elem,
			}}, "script-src 'self'; " + elem},
	}
	for name, served := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newFallbackRig(t, served.app)
			rig.load()
			seen := rig.use(t, "")
			if !strings.Contains(seen.Policy, served.want) {
				t.Errorf("the policy has no %q", served.want)
			}
			seen.ran(t)
			if got := rig.askedFor(fallbackFile); got != 1 {
				t.Errorf("the app was asked for the fallback %d times", got)
			}
			if len(seen.Blobs) != 1 || !seen.Blobs[0].Revoked ||
				seen.Blobs[0].Early ||
				seen.Blobs[0].Type != "text/javascript" {
				t.Errorf("the page made %+v, want one blob: address of "+
					"JavaScript, taken back, and not in the run of script "+
					"that made it", seen.Blobs)
			}
			if lines := rig.said(policyLine); len(lines) > 0 {
				t.Errorf("the policy refused something: %q", lines)
			}
			again := rig.use(t, "")
			again.ran(t)
			if got := rig.askedFor(fallbackFile); got != 1 {
				t.Errorf("a second use asked for the fallback again: %d "+
					"requests", got)
			}
		})
	}
}

// TestJSTwinV2FallbackThatIsNotTheFileIsNotRun is the check doing its
// work. The server sends other bytes at the fallback's address: the
// file with a statement more, which would work, and leave a mark. The
// twin fetches them, finds the hash is not the file's, and runs
// nothing: no blob: address is made, and there is no mark.
//
// Then the server sends the file itself, and the next call of the same
// twin asks again and works.
func TestJSTwinV2FallbackThatIsNotTheFileIsNotRun(t *testing.T) {
	altered := alteredFallback(t)
	var mended bool
	var mu sync.Mutex
	rig := newFallbackRig(t, fallbackApp{
		options: rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(nil)},
		instead: func(file string, _ int) []byte {
			mu.Lock()
			defer mu.Unlock()
			if file == fallbackFile && !mended {
				return altered
			}
			return nil
		},
	})
	rig.load()
	seen := rig.use(t, "")
	seen.noFallback(t, whyNotTheFile)
	if got := rig.askedFor(fallbackFile); got < 2 {
		t.Errorf("the app was asked for the fallback %d times: once for "+
			"backends() and once for the use after it, at the least", got)
	}
	if len(seen.Blobs) != 0 {
		t.Errorf("the page made %+v for a file it was not to run",
			seen.Blobs)
	}

	mu.Lock()
	mended = true
	mu.Unlock()
	before := rig.askedFor(fallbackFile)
	after := rig.use(t, "")
	after.ran(t)
	if got := rig.askedFor(fallbackFile); got != before+1 {
		t.Errorf("with the file served again, the twin asked %d times "+
			"more, want once", got-before)
	}
}

// primes has the page fetch the fallback's address twice, as any script
// might, so that the browser's HTTP cache has the answer before the
// twin asks.
const primes = `(async () => {
	for (let asking = 0; asking < 2; asking++) {
		await (await fetch(%q)).arrayBuffer();
	}
	return true;
})()`

// TestJSTwinV2FallbackIsAskedForPastTheCache is a server that sent
// other bytes at the fallback's address as an answer the browser may
// keep for an hour, and was then mended. The browser's HTTP cache
// would give every later request the kept answer and never ask the
// server, so the same twin has to get past it: nothing clears the
// cache here, and the page is not loaded again.
//
// In the first case the twin's own request is what left the answer in
// the cache. In the second it was there before the twin asked, and the
// page's own second request, which the server never saw, is what shows
// that this browser keeps such an answer at all. There the twin's first
// request is answered by the cache and refused, and its next goes to
// the server.
func TestJSTwinV2FallbackIsAskedForPastTheCache(t *testing.T) {
	altered := alteredFallback(t)
	served := func(t *testing.T) (rig *fallbackRig, mend func()) {
		var mended bool
		var mu sync.Mutex
		rig = newFallbackRig(t, fallbackApp{
			options: rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(nil)},
			kept:    true,
			instead: func(file string, _ int) []byte {
				mu.Lock()
				defer mu.Unlock()
				if file == fallbackFile && !mended {
					return altered
				}
				return nil
			},
		})
		return rig, func() {
			mu.Lock()
			defer mu.Unlock()
			mended = true
		}
	}

	t.Run("an answer the twin's own request left there", func(t *testing.T) {
		rig, mend := served(t)
		rig.load()
		seen := rig.use(t, "")
		seen.noFallback(t, whyNotTheFile)
		if len(seen.Blobs) != 0 {
			t.Errorf("the page made %+v for a file it was not to run",
				seen.Blobs)
		}
		mend()
		before := rig.askedFor(fallbackFile)
		after := rig.use(t, "")
		after.ran(t)
		if got := rig.askedFor(fallbackFile); got != before+1 {
			t.Errorf("with the file served again, the server was asked %d "+
				"times more, want once", got-before)
		}
	})

	t.Run("an answer that was there before the twin asked", func(
		t *testing.T,
	) {
		rig, mend := served(t)
		rig.load()
		harness.Evaluate[bool](rig.Rig, fmt.Sprintf(primes,
			rig.at+fallbackFile), chromedp.EvalAwaitPromise)
		if got := rig.askedFor(fallbackFile); got != 1 {
			t.Fatalf("the page fetched the address twice and the server "+
				"was asked %d times: this browser does not keep the "+
				"answer, so this shows nothing", got)
		}
		mend()
		seen := rig.use(t, "")
		// backends() chooses the KEM and then the signer. The first has
		// the cache's answer and the second the server's.
		if said := seen.Said["kem"]; !strings.Contains(said, whyNotTheFile) {
			t.Errorf("backends() said %q of kem, want what the cache "+
				"kept refused: %s", said, whyNotTheFile)
		}
		if said := seen.Said["mldsa"]; said != "noble" {
			t.Errorf("backends() said %q of mldsa, want noble, from the "+
				"server", said)
		}
		if !seen.Used.Loaded {
			t.Errorf("the twin on its fallback gave %+v, want it working",
				seen.Used)
		}
		if got := rig.askedFor(fallbackFile); got != 2 {
			t.Errorf("the server was asked for the fallback %d times, "+
				"want twice: the page's first request and the twin's "+
				"second", got)
		}
		if len(seen.Blobs) != 1 || !seen.Blobs[0].Revoked {
			t.Errorf("the page made %+v, want one blob: address, taken "+
				"back", seen.Blobs)
		}
	})
}

// TestJSTwinV2FallbackIsRefusedByAPolicyWithoutBlob is a page whose
// policy does not let the bytes run. The file is fetched and is the
// right one, the browser refuses the blob: address and says so in its
// console, and the twin says that the import failed and what a policy
// has to allow.
//
// The second policy has blob: in script-src and a script-src-elem
// without it. That it too refuses is what shows script-src-elem to be
// the directive a browser asks, and so where JSV2CSPAllow adds to.
func TestJSTwinV2FallbackIsRefusedByAPolicyWithoutBlob(t *testing.T) {
	cases := map[string]rastrillo.Options{
		"the default policy alone": {},
		"blob: in script-src, and a script-src-elem without it": {
			CSP: "default-src 'self'; script-src 'self' blob:; " +
				"script-src-elem 'self'",
		},
	}
	for name, options := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newFallbackRig(t, fallbackApp{options: options})
			rig.load()
			seen := rig.use(t, "")
			seen.noFallback(t, whyRefused)
			if got := rig.askedFor(fallbackFile); got < 2 {
				t.Errorf("the app was asked for the fallback %d times: "+
					"the file was to be fetched and found right", got)
			}
			if len(seen.Blobs) == 0 {
				t.Fatalf("the page made no blob: address to be refused")
			}
			for _, blob := range seen.Blobs {
				if !blob.Revoked || blob.Early {
					t.Errorf("a refused address was not taken back, or was "+
						"in the run of script that made it: %+v", seen.Blobs)
				}
			}
			if lines := rig.said(policyLine, "blob:"); len(lines) == 0 {
				t.Errorf("the console does not say that the policy " +
					"refused a blob: address")
			}
		})
	}
}

// remap is one way for an import map to send the fallback's address to
// other code. imports is what the map has at its top and scoped what it
// has within the scope of the twin's directory, each beyond a name of
// its own that shows the map to be in force. blobs adds the prefix of
// every blob: address this origin can make. to is where the browser
// then sends an import of the fallback's address made from beside the
// twin.
type remap struct {
	imports, scoped map[string]string
	blobs           bool
	to              string
}

// head is the app's options and its page's head with that map in it.
func (way remap) head(origin string) (rastrillo.Options, string) {
	imports := map[string]string{"map-in-force": twinMount + "pq-kat.mjs"}
	for from, to := range way.imports {
		imports[from] = to
	}
	if way.blobs {
		imports["blob:"+origin+"/"] = "/alt/"
	}
	made := map[string]any{"imports": imports}
	if way.scoped != nil {
		made["scopes"] = map[string]any{twinMount: way.scoped}
	}
	importMap, err := json.Marshal(made)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(importMap)
	source := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	return rastrillo.Options{CSPAllow: crypto.JSV2CSPAllow(
			map[string][]string{"script-src-elem": {source}})},
		`<script type="importmap">` + string(importMap) + `</script>`
}

// TestJSTwinV2FallbackIsNotWhatAnImportMapNames holds the twin to
// running the file, in a page whose import map sends the file's
// address to other code. Each way a map can do that is a page of its
// own, since a map with them all would only ever use the first that
// matches. In each the map is in force, and resolves.mjs shows that an
// import of the file's address from beside the twin would go to the
// other code. The twin fetches the file, which no import map touches,
// and runs its bytes from an address no map can name before it exists.
//
// The last case is the prefix of every blob: address. It sends no
// import anywhere, since a map matches such an address only whole, and
// is here so that it is seen not to.
func TestJSTwinV2FallbackIsNotWhatAnImportMapNames(t *testing.T) {
	const (
		file   = twinMount + fallbackFile
		vendor = twinMount + "vendor/"
		inAlt  = "/alt/noble-pq-0.7.1.mjs"
	)
	cases := map[string]remap{
		"by its whole address": {
			imports: map[string]string{file: "/alt.mjs"}, to: "/alt.mjs",
		},
		"by a prefix of its address": {
			imports: map[string]string{vendor: "/alt/"}, to: inAlt,
		},
		"by its whole address, in the twin's scope": {
			scoped: map[string]string{file: "/alt.mjs"}, to: "/alt.mjs",
		},
		"by a prefix of its address, in the twin's scope": {
			scoped: map[string]string{vendor: "/alt/"}, to: inAlt,
		},
		"by the prefix of every blob: address": {blobs: true, to: file},
	}
	for name, way := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newFallbackRig(t, fallbackApp{made: way.head})
			rig.load()
			seen := rig.use(t, `
				const says = await import(at + "`+resolvesFile+`");
				out.control = says.named + " " + says.fallback;`)
			want := rig.Origin + twinMount + "pq-kat.mjs " + rig.Origin + way.to
			if seen.Control != want {
				t.Fatalf("the page's import map sends its own name and the "+
					"fallback's address to %q, want %q: this shows nothing",
					seen.Control, want)
			}
			seen.ran(t)
			if got := rig.askedFor(fallbackFile); got != 1 {
				t.Errorf("the app was asked for the fallback %d times", got)
			}
			for _, elsewhere := range []string{"/alt.mjs", inAlt} {
				if got := rig.askedFor(elsewhere); got != 0 {
					t.Errorf("the browser asked for %s, where a map sends "+
						"the fallback's address", elsewhere)
				}
			}
			if lines := rig.said(policyLine); len(lines) > 0 {
				t.Errorf("the policy refused something: %q", lines)
			}
		})
	}
}

// preloads has the page preload the fallback's address as a module and
// waits for the browser to have it.
const preloads = `
	await new Promise((resolve, reject) => {
		const link = document.createElement("link");
		link.rel = "modulepreload";
		link.href = at + "vendor/noble-pq-0.7.1.mjs";
		link.onload = resolve;
		link.onerror = () => reject(new Error("the preload failed"));
		document.head.append(link);
	});
	out.control = "preloaded";`

// TestJSTwinV2FallbackIsNotWhatWasPreloaded holds the twin to running
// the file, in a page that has already loaded other code as a module
// from the file's address. A browser keeps a module by its address and
// gives an import of that address the module it has, so a twin that
// imported the address would run what was preloaded. This one fetches
// the file afresh and runs its bytes.
//
// The server sends the altered file to the first request, which is the
// preload's, and then the file itself, or the altered file again.
func TestJSTwinV2FallbackIsNotWhatWasPreloaded(t *testing.T) {
	altered := alteredFallback(t)
	for name, sendsAltered := range map[string]func(asking int) bool{
		"and the server then sends the file": func(asking int) bool {
			return asking == 1
		},
		"and the server goes on sending the other": func(int) bool {
			return true
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newFallbackRig(t, fallbackApp{
				options: rastrillo.Options{
					CSPAllow: crypto.JSV2CSPAllow(nil),
				},
				instead: func(file string, asking int) []byte {
					if file == fallbackFile && sendsAltered(asking) {
						return altered
					}
					return nil
				},
			})
			rig.load()
			seen := rig.use(t, preloads)
			if seen.Control != "preloaded" {
				t.Fatalf("the page did not preload the address: %q",
					seen.Control)
			}
			if got := rig.askedFor(fallbackFile); got < 2 {
				t.Errorf("the app was asked for the fallback %d times: "+
					"the twin was to fetch it after the preload", got)
			}
			if sendsAltered(2) {
				seen.noFallback(t, whyNotTheFile)
			} else {
				seen.ran(t)
			}
		})
	}
}

// inWorker starts the module worker and waits for what it posts.
const inWorker = `(async () => {
	const worker = new Worker("/worker.mjs", { type: "module" });
	try {
		return await new Promise((resolve, reject) => {
			worker.onmessage = (event) => resolve(event.data);
			worker.onerror = (event) => reject(new Error(
				"the worker failed: " + event.message));
		});
	} finally {
		worker.terminate();
	}
})()`

// TestJSTwinV2FallbackInAWorker is the twin in a module worker, which
// has no document and is held to the policy its own script was served
// with. That is the app's too, so the fallback runs there with
// JSV2CSPAllow and is refused without it, as in a page.
func TestJSTwinV2FallbackInAWorker(t *testing.T) {
	for name, allow := range map[string]map[string][]string{
		"with JSV2CSPAllow": crypto.JSV2CSPAllow(nil),
		"without it":        nil,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newFallbackRig(t, fallbackApp{
				options: rastrillo.Options{CSPAllow: allow},
			})
			rig.load()
			seen := harness.Evaluate[fallbackSeen](rig.Rig, inWorker,
				chromedp.EvalAwaitPromise)
			t.Logf("backends(), asked first: %v", seen.Said)
			t.Logf("the twin on its fallback: %+v", seen.Used)
			if seen.Altered {
				t.Errorf("code that is not the fallback's ran")
			}
			if allow == nil {
				seen.noFallback(t, whyRefused)
				return
			}
			seen.ran(t)
			if got := rig.askedFor(fallbackFile); got != 1 {
				t.Errorf("the app was asked for the fallback %d times", got)
			}
		})
	}
}
