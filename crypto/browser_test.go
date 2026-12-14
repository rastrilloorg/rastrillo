//go:build browser

// The JS twin of v2 in a real browser.
//
// Node shows that the twin agrees with the vectors. It cannot show
// what a browser's own ML-KEM-1024 and ML-DSA-65 do, or that the
// twin's files load from the paths JSV2 gives them: Node's WebCrypto is
// OpenSSL's, and a browser's is not. So this runs the same checks the
// Node tests run, v2-vectors.mjs, in Chromium, once with whatever the
// browser has natively and once with the fallback alone. Nor can Node
// show what a browser does when the fallback file does not arrive:
// that is here too. What it does with the file under the framework's
// own headers, and with a file that is not the fallback, is in
// fallback_browser_test.go.
//
// Run it with:
//
//	go test -tags browser ./crypto/

package crypto_test

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/harness"
)

// twinRig serves what an app serves, JSV2 under one path, and beside
// it the twin's test support and the vectors, with one blank page to
// run them from.
func twinRig(t *testing.T) *harness.Rig {
	t.Helper()
	return twinRigBehind(t, func(app http.Handler) http.Handler {
		return app
	})
}

// twinRigBehind is twinRig with something in front of the app, for a
// test that needs a file to fail.
func twinRigBehind(
	t *testing.T, front func(app http.Handler) http.Handler,
) *harness.Rig {
	t.Helper()
	file := func(path, contentType string) http.HandlerFunc {
		return func(response http.ResponseWriter, _ *http.Request) {
			content, err := os.ReadFile(path)
			if err != nil {
				http.Error(response, err.Error(), http.StatusNotFound)
				return
			}
			response.Header().Set("Content-Type", contentType)
			response.Write(content)
		}
	}
	return harness.New(t, func(string) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("GET /crypto/", http.StripPrefix("/crypto/",
			http.FileServerFS(crypto.JSV2())))
		mux.Handle("GET /crypto/v2-vectors.mjs", file(
			filepath.Join("js", "v2-vectors.mjs"), "text/javascript"))
		mux.Handle("GET /golden-v2.json", file(
			filepath.Join("testdata", "golden-v2.json"), "application/json"))
		mux.HandleFunc("GET /{$}", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			response.Header().Set("Content-Type", "text/html; charset=utf-8")
			response.Write([]byte(
				"<!doctype html><title>crypto v2</title><main>ready</main>"))
		})
		return front(mux)
	})
}

// twinRun is what one backend made of the vectors.
type twinRun struct {
	Using    map[string]string `json:"using"`
	Failures []string          `json:"failures"`
	Warnings []string          `json:"warnings"`
}

type twinResult struct {
	Agent    string             `json:"agent"`
	Native   map[string]bool    `json:"native"`
	Runs     map[string]twinRun `json:"runs"`
	Standard map[string]string  `json:"standard"`
}

// runTwin runs every section of the vectors in the page on both
// backends. The fixtures come from the fallback file's SHAKE256, since
// this browser may have none; the vectors' own hashes of the large
// values hold it to OpenSSL's.
const runTwin = `(async () => {
	const { selectBackends } = await import("/crypto/pq.mjs");
	const { newRun, runSections } = await import("/crypto/v2-vectors.mjs");
	const standard = await import("/crypto/crypto-v2.mjs");
	const noble = await import("/crypto/vendor/noble-pq-0.7.1.mjs");
	const golden = await (await fetch("/golden-v2.json")).json();
	const shake256 = async (data, length) =>
		noble.shake256(data, { dkLen: length });
	const has = (operation, algorithm) =>
		typeof SubtleCrypto.supports === "function" &&
		SubtleCrypto.supports(operation, algorithm) === true;
	const result = {
		agent: navigator.userAgent,
		native: {
			mlkem: has("decapsulateBits", "ML-KEM-1024"),
			mldsa: has("sign", "ML-DSA-65"),
			kem: has("decapsulateBits", "MLKEM1024-P384"),
		},
		runs: {},
		standard: await standard.backends(),
	};
	for (const [name, options] of
		[["native", {}], ["fallback", { native: false }]]) {
		const warnings = [];
		const warn = (said) => warnings.push(said);
		const run = await newRun({
			golden, shake256, pq: selectBackends({ ...options, warn }),
		});
		result.runs[name] = {
			using: run.using, warnings, failures: await runSections(run),
		};
	}
	return result;
})()`

func TestJSTwinV2PassesTheVectorsInTheBrowser(t *testing.T) {
	rig := twinRig(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/"))
	result := harness.Evaluate[twinResult](rig, runTwin,
		chromedp.EvalAwaitPromise)
	t.Logf("%s", result.Agent)
	for _, name := range []string{"native", "fallback"} {
		run, ok := result.Runs[name]
		if !ok {
			t.Fatalf("the page did not run the %s backends", name)
		}
		t.Logf("%s backends: %v", name, run.Using)
		for _, failure := range run.Failures {
			t.Errorf("%s: %s", name, failure)
		}
		// A native primitive that fails its known answers is a
		// browser on another draft, which somebody has to hear of.
		for _, warning := range run.Warnings {
			t.Errorf("%s: the twin warned: %s", name, warning)
		}
	}
	fallback := result.Runs["fallback"].Using
	for _, part := range []string{"mlkem", "mldsa", "shake256", "sha3_256",
		"p384Point"} {
		if fallback[part] != "noble" {
			t.Errorf("the fallback alone used %q for %s", fallback[part],
				part)
		}
	}
	// The native path: what this browser has, the twin must be using.
	native := result.Runs["native"].Using
	for part, has := range map[string]bool{
		"mlkem": result.Native["mlkem"] && !result.Native["kem"],
		"mldsa": result.Native["mldsa"],
	} {
		switch {
		case has && native[part] != "native":
			t.Errorf("this browser has %s natively, and the twin used %q",
				part, native[part])
		case !has:
			t.Logf("this browser has no native %s: the fallback's ran "+
				"twice, and the native path for it did not", part)
		}
	}
	if result.Native["kem"] && native["kem"] != "native" {
		t.Errorf("this browser has MLKEM1024-P384 natively, and the "+
			"twin used a %q KEM", native["kem"])
	}
	if fmt.Sprint(result.Standard) != fmt.Sprint(native) {
		t.Errorf("the module's own backends are %v, and a fresh choice "+
			"gave %v", result.Standard, native)
	}
}

// fallbackFile is where a page finds the twin's fallback, under the
// path twinRig serves JSV2 at.
const fallbackFile = "vendor/noble-pq-0.7.1.mjs"

// fallbackAttempt is what came of one use of the twin on its fallback.
type fallbackAttempt struct {
	Loaded      bool   `json:"loaded"`
	Unavailable bool   `json:"unavailable"`
	Reload      bool   `json:"reload"`
	Message     string `json:"message"`
	Cause       string `json:"cause"`
}

// useFallback makes a keypair, seals and opens, with the fallback
// alone, through pq.mjs's own fetch of the file. The twin is kept on
// the page, so a second run is a second call of the same module.
const useFallback = `(async () => {
	const { selectBackends } = await import("/crypto/pq.mjs");
	const { BackendUnavailable, withBackends } =
		await import("/crypto/crypto-v2.mjs");
	globalThis.twin ??= withBackends(selectBackends({ native: false }));
	const context = "example/grant/v2";
	try {
		const keypair = await globalThis.twin.generateV2();
		const sealed = await globalThis.twin.sealV2(keypair.boxPub, context,
			null, Uint8Array.of(1, 2, 3));
		const opened = await globalThis.twin.openV2(keypair, context, null,
			sealed);
		return { loaded: opened.join() === "1,2,3" };
	} catch (error) {
		return {
			loaded: false,
			unavailable: error instanceof BackendUnavailable,
			reload: error.reload === true,
			message: String(error.message),
			cause: String(error.cause?.message ?? ""),
		};
	}
})()`

// TestJSTwinV2SaysWhenItsFallbackDidNotLoad holds a real fetch to
// what the twin says of a fallback file that did not arrive: the call
// throws BackendUnavailable with reload set, and the next call asks
// the server for the file again and works.
//
// When the twin imported the file from its address this was the
// browser's to say, and Chromium 151 kept a failed import for the life
// of the page. The twin now fetches the file, and the module map, which
// kept that import, has no part in a fetch. The browser's HTTP cache
// has: an answer it kept would be given again. A failed connection, as
// here, leaves it nothing to keep, and
// TestJSTwinV2FallbackIsAskedForPastTheCache is the case where it has.
func TestJSTwinV2SaysWhenItsFallbackDidNotLoad(t *testing.T) {
	if _, err := fs.Stat(crypto.JSV2(), fallbackFile); err != nil {
		t.Fatalf("JSV2 has no %s: %v", fallbackFile, err)
	}
	var asked atomic.Int32
	rig := twinRigBehind(t, func(app http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			if request.URL.Path == "/crypto/"+fallbackFile &&
				asked.Add(1) == 1 {
				http.Error(response, "not now",
					http.StatusServiceUnavailable)
				return
			}
			app.ServeHTTP(response, request)
		})
	})
	use := func() fallbackAttempt {
		t.Helper()
		return harness.Evaluate[fallbackAttempt](rig, useFallback,
			chromedp.EvalAwaitPromise)
	}
	rig.Run(chromedp.Navigate(rig.Origin + "/"))
	t.Logf("%s", harness.Evaluate[string](rig, `navigator.userAgent`))

	first := use()
	if first.Loaded || !first.Unavailable || !first.Reload {
		t.Fatalf("with the fallback file answering 503, the twin gave "+
			"%+v, want BackendUnavailable with reload set", first)
	}
	if got := asked.Load(); got != 1 {
		t.Fatalf("the server was asked for the fallback %d times", got)
	}
	t.Logf("the first call: %s (cause: %s)", first.Message, first.Cause)

	second := use()
	if got := asked.Load(); !second.Loaded || got != 2 {
		t.Fatalf("the next call gave %+v after %d requests, want the "+
			"fallback asked for a second time, and working", second, got)
	}
}
