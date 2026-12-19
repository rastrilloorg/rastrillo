//go:build browser

// The gate the whole scheme rests on.
//
// A Go-only test proves the verifier and nothing else. The failure it
// cannot see is the one that actually happens: the browser and the
// server building a different preimage from the same inputs — a stray
// Unicode case fold, a different separator, a counter formatted another
// way — so every honest visitor's solution is rejected as too short,
// with no error they can read and nothing in the logs to explain it.
// The only way to know the two agree is to run the shipped module in a
// real browser and check its answer here.
//
// This is also the test that makes shipping both halves from one module
// worth something. Vendored into an app, these files could drift from
// the verifier they are checked against and nothing would notice.
//
// Run it with:
//
//	go test -tags browser ./pow/

package pow_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/harness"
	"amadan.net/rastrillo/rastrillo/pow"
	"amadan.net/rastrillo/rastrillo/ui"
)

// powRig serves the package's own browser assets and one blank page to
// run them from — nothing else, because nothing else is under test.
func powRig(t *testing.T) *harness.Rig {
	t.Helper()
	return harness.New(t, func(string) http.Handler {
		assets := rastrillo.NewAssets(pow.Assets())
		mux := http.NewServeMux()
		mux.Handle("GET /pow/", http.StripPrefix("/pow/", assets.Handler()))
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte("<!doctype html><title>pow</title><main>ready</main>"))
		})
		return mux
	})
}

// browserSolve runs the shipped solver in the page and returns its
// counter.
const browserSolve = `(async () => {
	const m = await import("/pow/powcore.js");
	return m.solve(%q, %q, %d, null);
})()`

// browserDifficulty is low deliberately: the property under test is
// agreement, not cost. A realistic 18 bits would make this take as long
// as a real submission for no extra information.
const browserDifficulty = 12

const testNonce = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"

func TestBrowserSolutionSatisfiesGoVerifier(t *testing.T) {
	rig := powRig(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/"))

	// Mixed case and surrounding space, because the normaliser is
	// exactly where the two sides disagree if they are going to.
	const binding = "  Alice@Example.COM "

	counter := harness.Evaluate[string](rig,
		fmt.Sprintf(browserSolve, testNonce, binding, browserDifficulty),
		chromedp.EvalAwaitPromise)

	if counter == "" {
		t.Fatal("the browser returned no counter")
	}
	if !pow.Verify(testNonce, binding, counter, browserDifficulty) {
		t.Fatalf("the browser solved %q for %q but Go rejects it: the two sides "+
			"are building different preimages", counter, binding)
	}
}

func TestBrowserSolutionDoesNotTransfer(t *testing.T) {
	// The binding is inside the hash, and this is what that buys. If it
	// were ever dropped — or built differently on the two sides — one
	// solve would buy every address in a list.
	rig := powRig(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/"))

	counter := harness.Evaluate[string](rig,
		fmt.Sprintf(browserSolve, testNonce, "alice@example.com", browserDifficulty),
		chromedp.EvalAwaitPromise)

	if pow.Verify(testNonce, "bob@example.com", counter, browserDifficulty) {
		t.Fatal("a solution the browser found for one address verified for another")
	}
}

func TestBrowserSHA256MatchesGo(t *testing.T) {
	// The two implementations must agree byte for byte, not merely
	// agree about which counters pass. This catches a divergence
	// directly rather than waiting for one to show up as a rejected
	// submission.
	rig := powRig(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/"))

	inputs := []string{
		"",
		"a",
		"abc",
		"the quick brown fox jumps over the lazy dog",
		// 55, 56 and 64 bytes: the padding boundaries, where a
		// transcribed SHA-256 goes wrong if it is going to.
		"5555555555555555555555555555555555555555555555555555555",
		"66666666666666666666666666666666666666666666666666666666",
		"6666666666666666666666666666666666666666666666666666666666666666",
	}

	const digestJS = `(async () => {
		const m = await import("/pow/sha256.js");
		const b = new TextEncoder().encode(%q);
		return m.hex(m.sha256(b, b.length));
	})()`

	for _, in := range inputs {
		got := harness.Evaluate[string](rig, fmt.Sprintf(digestJS, in),
			chromedp.EvalAwaitPromise)

		sum := sha256.Sum256([]byte(in))
		if want := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("sha256(%q):\n browser %s\n go      %s", in, got, want)
		}
	}
}

func TestBrowserNormaliserMatchesGo(t *testing.T) {
	// normalize has no exported Go twin, so this reaches it through
	// Verify: if asciiLower and normalize ever disagree on a string,
	// the solution the browser finds for it stops verifying. Checking
	// the fold directly says which string broke, and how.
	rig := powRig(t)
	rig.Run(chromedp.Navigate(rig.Origin + "/"))

	const lowerJS = `(async () => {
		const m = await import("/pow/powcore.js");
		return m.asciiLower(%q);
	})()`

	// Each of these folds differently under a Unicode-aware lowercase,
	// which is why neither side is allowed to use one.
	for _, in := range []string{"İSTANBUL", "ǅ", "STRASSE", "Alice@Example.COM", "ΣΊΣΥΦΟΣ"} {
		got := harness.Evaluate[string](rig, fmt.Sprintf(lowerJS, in),
			chromedp.EvalAwaitPromise)

		// The Go side, spelled out here rather than imported, so this
		// test fails if either implementation drifts from the rule.
		want := []byte(in)
		for i, c := range want {
			if c >= 'A' && c <= 'Z' {
				want[i] = c + 32
			}
		}
		if got != string(want) {
			t.Errorf("asciiLower(%q) = %q, want %q — the two normalisers disagree",
				in, got, string(want))
		}
	}
}

// honeypotRig serves one form carrying Fields through rastrillo.Handler,
// so the page gets the Content-Security-Policy an app really sends:
// the default when csp is empty, a replacement otherwise.
func honeypotRig(t *testing.T, csp string) *harness.Rig {
	t.Helper()
	return harness.New(t, func(string) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><title>pow</title><form method=post>%s</form>",
				pow.Challenge{}.Fields())
		})
		h, closeDB, err := rastrillo.Handler(rastrillo.Options{Mux: mux, CSP: csp})
		if err != nil {
			t.Fatalf("rastrillo.Handler: %v", err)
		}
		t.Cleanup(func() { closeDB() })
		return h
	})
}

// honeypotPosition is the computed position of the honeypot's wrapper:
// "absolute" when its inline style was applied, "static" when the page's
// policy blocked it and the trap is sitting in plain view.
const honeypotPosition = `getComputedStyle(document.querySelector('[aria-hidden="true"]')).position`

func TestBrowserHoneypotStaysOffScreenUnderTheDefaultCSP(t *testing.T) {
	// The default policy has no 'unsafe-inline' for styles, so the
	// honeypot's style attribute survives only because its hash is
	// listed. If the two ever disagree a person sees a "Leave this field
	// empty" box on every public form — and some will fill it in.
	rig := honeypotRig(t, "")
	rig.Run(chromedp.Navigate(rig.Origin + "/"))
	got := harness.Evaluate[string](rig, honeypotPosition)
	if got != "absolute" {
		t.Fatalf("honeypot wrapper position = %q under the default CSP, want absolute", got)
	}
}

func TestBrowserHoneypotStyleIsBlockedWithoutItsHash(t *testing.T) {
	// The control: without this, the test above would pass just as well
	// against a browser that ignored style-src for attributes entirely.
	rig := honeypotRig(t, "default-src 'self'; style-src 'self'")
	rig.Run(chromedp.Navigate(rig.Origin + "/"))
	got := harness.Evaluate[string](rig, honeypotPosition)
	if got != "static" {
		t.Fatalf("honeypot wrapper position = %q under style-src 'self', want static (blocked)", got)
	}
}

// formRig serves pow's assets, one page built from a real Guard, and a
// POST endpoint that Checks the submission and says what it decided.
type formRig struct {
	*harness.Rig
	g         *pow.Guard
	scriptURL string
	posts     atomic.Int32
	postedAt  atomic.Int64 // unix ms of the last POST
	last      atomic.Value // "ok" or the refusal reason
}

type rigOpts struct {
	cfg         func(*pow.Config)
	page        func(r *formRig) string
	csp         string
	delayModule time.Duration // serve pow.<hash>.js this late
}

func newFormRig(t *testing.T, o rigOpts) *formRig {
	t.Helper()
	fr := &formRig{}
	fr.Rig = harness.New(t, func(string) http.Handler {
		assets := rastrillo.NewAssets(pow.Assets())
		fr.scriptURL = "/pow" + assets.Path("pow.js")
		cfg := pow.Config{InstanceKey: "browser", Nonces: pow.MemoryNonces(), Difficulty: browserDifficulty,
			MinAge: 50 * time.Millisecond, ScriptURL: fr.scriptURL, WorkerURL: "/pow" + assets.Path("pow-worker.js")}
		if o.cfg != nil {
			o.cfg(&cfg)
		}
		g, err := pow.New(cfg)
		if err != nil {
			t.Fatalf("pow.New: %v", err)
		}
		fr.g = g
		mux := http.NewServeMux()
		powFiles := http.StripPrefix("/pow/", assets.Handler())
		mux.Handle("GET /pow/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if o.delayModule > 0 && r.URL.Path == fr.scriptURL {
				time.Sleep(o.delayModule)
			}
			powFiles.ServeHTTP(w, r)
		}))
		pageHandler := func(w http.ResponseWriter, r *http.Request) {
			if o.csp != "" {
				w.Header().Set("Content-Security-Policy", o.csp)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, o.page(fr))
		}
		mux.HandleFunc("GET /{$}", pageHandler)
		mux.HandleFunc("GET /again", pageHandler)
		mux.HandleFunc("POST /submit", func(w http.ResponseWriter, r *http.Request) {
			fr.posts.Add(1)
			fr.postedAt.Store(time.Now().UnixMilli())
			a := g.Check(r, pow.Want{Scope: "s", Binding: r.FormValue("email")})
			res := "ok"
			if !a.OK {
				res = string(a.Reason)
			}
			fr.last.Store(res)
			io.WriteString(w, "<!doctype html><title>done</title><p id=result>"+res+"</p>")
		})
		mux.HandleFunc("GET /elsewhere", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "<!doctype html><title>elsewhere</title><p id=elsewhere>elsewhere</p>")
		})
		mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(3 * time.Second)
			io.WriteString(w, "<!doctype html><title>slow</title><p id=slow>slow</p>")
		})
		mux.HandleFunc("GET /bad-worker.js", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `throw new Error("a worker that cannot start");`)
		})
		mux.HandleFunc("GET /busy.js", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(ui.BusyJS())
		})
		return mux
	})
	return fr
}

// powPage renders the ordinary protected form. bound adds the binding
// marker to the email field; outside moves the submit out of the form;
// extra is markup after the form.
func powPage(bound, outside bool, extra string) func(*formRig) string {
	return func(fr *formRig) string {
		f := fr.g.Form(time.Now(), "s")
		binding := ""
		if bound {
			binding = " data-pow-binding"
		}
		button := `<button id=go type=submit data-pow-submit disabled>Send</button>`
		inside, after := button, ""
		if outside {
			inside, after = "", `<button id=go type=submit form=f data-pow-submit disabled>Send</button>`
		}
		return `<!doctype html><title>pow</title><form id=f method=post action=/submit ` + string(f.Attrs()) + `>` +
			string(f.Fields()) + `<input name=email id=email value="a@example.com"` + binding + `>` + inside +
			string(f.StatusLine(hint)) +
			`<noscript><p id=ns>This form needs JavaScript.</p></noscript></form>` + after + extra + string(f.Script())
	}
}

func (fr *formRig) waitReady(t *testing.T) {
	t.Helper()
	fr.Run(chromedp.Navigate(fr.Origin+"/"), chromedp.WaitReady(chromedp.CSS(`form[data-pow-ready]`)))
}

func (fr *formRig) result(t *testing.T) string {
	t.Helper()
	fr.Run(chromedp.WaitVisible(chromedp.CSS(`#result`)))
	return harness.Read(fr.Rig, chromedp.Text(chromedp.CSS(`#result`)))
}

const whenSolvedJS = `(async () => {
	const m = await import(%q);
	try { return JSON.stringify(await m.whenSolved(document.getElementById("f"), %s)); }
	catch (e) { return "rejected: " + e.message; }
})()`

func TestBrowserUnboundSolvesBeforeSubmit(t *testing.T) {
	fr := newFormRig(t, rigOpts{page: powPage(false, false, "")})
	fr.waitReady(t)
	got := harness.Evaluate[string](fr.Rig,
		fmt.Sprintf(whenSolvedJS, fr.scriptURL, "{}"), chromedp.EvalAwaitPromise)
	if !strings.Contains(got, `"pow_counter":"`) || strings.Contains(got, `"pow_counter":""`) {
		t.Fatalf("whenSolved before any click = %s, want a counter", got)
	}
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("submission = %s", res)
	}
}

func TestBrowserFastClickIsHeldNotRefused(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 1500 * time.Millisecond },
		page: powPage(false, false, ""),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("a click before the minimum age = %s, want held and then ok", res)
	}
}

func TestBrowserBoundFormResolvesAfterTheBindingChanges(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.Bind = true; c.MinAge = 1500 * time.Millisecond },
		page: powPage(true, false, ""),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)),
		chromedp.Evaluate[chromedp.Void](
			`document.getElementById("email").value = "b@example.com"`))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("binding changed during the hold = %s, want re-solved and ok (a stale proof is pow_short)", res)
	}
}

// TestBrowserAnEmptyBindingSaysSo: the binding input here is optional,
// so native validation passes it empty or holding only spaces. pow
// cannot bind to nothing; without its own error the visitor would get
// neither a message nor a submit.
func TestBrowserAnEmptyBindingSaysSo(t *testing.T) {
	for _, c := range []struct{ name, value string }{{"empty", ""}, {"only spaces", "   "}} {
		t.Run(c.name, func(t *testing.T) {
			fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Bind = true }, page: powPage(true, false, "")})
			fr.waitReady(t)
			fillEmail := fmt.Sprintf(
				`document.getElementById("email").value = %q`, c.value)
			fr.Run(chromedp.Evaluate[chromedp.Void](fillEmail),
				chromedp.Click(chromedp.CSS(`#go`)))
			time.Sleep(500 * time.Millisecond)
			const validationJS = `document.getElementById("email").validationMessage`
			msg := harness.Evaluate[string](fr.Rig, validationJS)
			if msg == "" {
				t.Fatal("submitting with an empty binding reported no error on the binding input")
			}
			if n := fr.posts.Load(); n != 0 {
				t.Fatalf("%d POSTs with an empty binding, want 0", n)
			}
			// Typing clears the error pow set, and the corrected form goes.
			fr.Run(chromedp.SendKeys(chromedp.CSS(`#email`), "b@example.com"))
			msg = harness.Evaluate[string](fr.Rig, validationJS)
			if msg != "" {
				t.Fatalf("after typing, the binding still reports %q", msg)
			}
			fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
			if res := fr.result(t); res != "ok" {
				t.Fatalf("the corrected form = %s, want ok", res)
			}
		})
	}
}

func TestBrowserLeavingDuringAHoldNeverSubmits(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 2 * time.Second },
		page: powPage(false, false, `<a id=slow href=/slow>elsewhere</a>`),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)), chromedp.Click(chromedp.CSS(`#slow`)))
	time.Sleep(3500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs after the visitor navigated away during the hold, want 0", n)
	}
}

func TestBrowserBackForwardRestoresTheForm(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 2 * time.Second },
		page: powPage(false, false, ""),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)),
		chromedp.Evaluate[chromedp.Void](
			`dispatchEvent(new PageTransitionEvent("pagehide",
				{persisted: true}))`))
	time.Sleep(2500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("a held submit fired after pagehide: %d POSTs", n)
	}
	// pagehide ended the hold, so the restored page shows a submit that
	// is not disabled, busy only while a restarted solve runs, and it
	// works.
	usable := harness.Evaluate[bool](fr.Rig,
		`dispatchEvent(new PageTransitionEvent("pageshow", {persisted: true}));
		!document.getElementById("go").disabled`)
	if !usable {
		t.Fatal("pageshow from the back-forward cache left the held " +
			"submit disabled")
	}
	fr.Run(chromedp.Poll[chromedp.Void](
		`!document.getElementById("go").hasAttribute("aria-busy")`,
		chromedp.WithPollingTimeout(5*time.Second)))
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("after restore = %s", res)
	}
}

// TestBrowserPageshowLeavesAnAppDisabledSubmitAlone: once setup has
// enabled the submit, its disabled state is the app's. A restore that
// enabled every submit would let the visitor post a form the app was
// still refusing (here, terms not yet ticked).
func TestBrowserPageshowLeavesAnAppDisabledSubmitAlone(t *testing.T) {
	fr := newFormRig(t, rigOpts{page: powPage(false, false, "")})
	fr.waitReady(t)
	disabled := harness.Evaluate[bool](fr.Rig,
		`document.getElementById("go").disabled = true;
		dispatchEvent(new PageTransitionEvent("pagehide", {persisted: true}));
		dispatchEvent(new PageTransitionEvent("pageshow", {persisted: true}));
		document.getElementById("go").disabled`)
	if !disabled {
		t.Fatal("pageshow from the back-forward cache enabled a submit the app had disabled")
	}
}

func TestBrowserPageshowRestartsUnfinishedWork(t *testing.T) {
	// Difficulty 40 never finishes, so the solve is certainly unfinished at
	// pagehide and the only thing that can start another worker is the
	// pageshow handler. (A difficulty that merely "usually" outlasts
	// pagehide would leave the restart branch unreached whenever it won
	// the race, which is how it went unpinned.) Counting Worker
	// constructions observes the restart without waiting for a result.
	fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Difficulty = 40 }, page: powPage(false, false, "")})
	fr.waitReady(t)
	started := harness.Evaluate[int](fr.Rig, `(() => {
		window.workersStarted = 0;
		const W = window.Worker;
		window.Worker = class extends W { constructor(...a) { super(...a); window.workersStarted++; } };
		dispatchEvent(new PageTransitionEvent("pagehide", {persisted: true}));
		dispatchEvent(new PageTransitionEvent("pageshow", {persisted: false}));
		return window.workersStarted;
	})()`)
	if started != 0 {
		t.Fatalf("a pageshow that was not a cache restore started %d workers, want 0", started)
	}
	started = harness.Evaluate[int](fr.Rig, `dispatchEvent(
		new PageTransitionEvent("pageshow", {persisted: true}));
		window.workersStarted`)
	if started != 1 {
		t.Fatalf("pageshow from the back-forward cache started %d workers, want 1: unfinished unbound work must restart", started)
	}
}

func TestBrowserInitAfterDocumentWrite(t *testing.T) {
	fr := newFormRig(t, rigOpts{page: powPage(false, false, "")})
	fr.waitReady(t)
	ready := harness.Evaluate[bool](fr.Rig, fmt.Sprintf(`(async () => {
		const html = await (await fetch("/again")).text();
		document.open(); document.write(html); document.close();
		const m = await import(%q);
		m.init(document);
		return document.querySelector("form").hasAttribute("data-pow-ready");
	})()`, fr.scriptURL), chromedp.EvalAwaitPromise)
	if !ready {
		t.Fatal("init(document) after document.write did not wire the new form")
	}
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("after document.write = %s", res)
	}
}

func TestBrowserNavigationIsStillCancelledAfterDocumentWrite(t *testing.T) {
	// document.open erases the window's listeners. init has to put the
	// lifecycle back, or after a step-up screen nothing stops a held
	// submit from replacing the navigation the visitor chose.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 2 * time.Second },
		page: powPage(false, false, `<a id=slow href=/slow>elsewhere</a>`),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(async () => {
		const html = await (await fetch("/again")).text();
		document.open(); document.write(html); document.close();
		(await import(%q)).init(document);
	})()`, fr.scriptURL), chromedp.EvalAwaitPromise))
	fr.Run(chromedp.WaitReady(chromedp.CSS(`form[data-pow-ready]`)),
		chromedp.Click(chromedp.CSS(`#go`)), chromedp.Click(chromedp.CSS(`#slow`)))
	time.Sleep(3500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs after navigating away from a replaced document, want 0", n)
	}
}

func TestBrowserPagehideStillEndsAHoldAfterDocumentWrite(t *testing.T) {
	// The test above is covered by the hold's own beforeunload listener,
	// which proves nothing about the window listeners init re-attaches.
	// A synthetic pagehide fires no beforeunload, so only the re-attached
	// pagehide handler can end this hold.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 2 * time.Second },
		page: powPage(false, false, ""),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(async () => {
		const html = await (await fetch("/again")).text();
		document.open(); document.write(html); document.close();
		(await import(%q)).init(document);
	})()`, fr.scriptURL), chromedp.EvalAwaitPromise))
	fr.Run(chromedp.WaitReady(chromedp.CSS(`form[data-pow-ready]`)),
		chromedp.Click(chromedp.CSS(`#go`)),
		chromedp.Evaluate[chromedp.Void](
			`dispatchEvent(new PageTransitionEvent("pagehide",
				{persisted: true}))`))
	time.Sleep(2500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs: a hold survived pagehide on a replaced document", n)
	}
}

// goBack presses the browser's Back button and returns once the page
// behind it has committed.
//
// Asking the page to go back, Evaluate("history.back()"), leaves that
// Runtime.evaluate waiting on the document being left. The page behind
// comes from the HTTP cache or the back-forward cache, with no network
// to wait for, so it can commit before the reply reaches the browser,
// and Chrome then fails the command: "Inspected target navigated or
// closed (-32000)". Page.navigateToHistoryEntry is answered by the
// browser process, where a real Back button starts too, so no reply is
// in flight across the swap. chromedp.NavigateBack sends the same
// command, then waits for a load event that a back-forward cache restore
// never fires.
//
// The wait is the main frame's frameNavigated, sent at commit for a
// reload and a restore alike. Page.getNavigationHistory cannot stand in
// for it: its current index moves to the pending entry as soon as the
// traversal starts, so an Evaluate sent then can still meet the swap.
func goBack() chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(
		ctx context.Context, target *chromedp.Target,
	) error {
		history, err := cdp.Call(ctx, target,
			page.GetNavigationHistory, cdp.Empty{})
		if err != nil {
			return err
		}
		cur, entries := history.CurrentIndex, history.Entries
		if cur < 1 || cur >= int64(len(entries)) {
			return fmt.Errorf("goBack: no history entry behind entry %d of %d", cur, len(entries))
		}
		want := entries[cur-1]
		// Listening starts before the command: the commit can be reported
		// before the command's own reply arrives.
		lctx, stop := context.WithCancel(ctx)
		defer stop()
		committed := make(chan struct{})
		navigations := chromedp.Events(lctx, page.FrameNavigated)
		go func() {
			for e, err := range navigations {
				if err != nil {
					return
				}
				if e.Frame.ParentID == "" && e.Frame.URL == want.URL {
					close(committed)
					return
				}
			}
		}()
		_, err = cdp.Call(ctx, target, page.NavigateToHistoryEntry,
			page.NavigateToHistoryEntryParams{EntryID: want.ID})
		if err != nil {
			return err
		}
		select {
		case <-committed:
			return nil
		case <-time.After(10 * time.Second):
			return fmt.Errorf("goBack: %s did not commit within 10s", want.URL)
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

func TestBrowserRealBackNavigationLeavesAUsableForm(t *testing.T) {
	// The synthetic-event test above pins the handlers; this one leaves
	// for real while a submit is held and comes back. The hold is the
	// minimum age, not a slow solve: a solve long enough to be sure of
	// would make the return trip wait for it too. Headless Chrome may or
	// may not restore from the back-forward cache: either way the held
	// submit must never fire and the form must work again.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 3 * time.Second },
		page: powPage(false, false, `<a id=away href=/elsewhere>away</a><script>addEventListener("pageshow", e => { window.restored = e.persisted })</script>`),
	})
	fr.waitReady(t)
	// Past this point chromedp's own waits cannot be trusted. WaitReady,
	// Poll and Click all work from node ids and helpers that a restored
	// document does not honour. goBack waits for the commit, and after it
	// plain Evaluate talks to the live page, so the return trip uses that.
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)), chromedp.Click(chromedp.CSS(`#away`)),
		chromedp.WaitVisible(chromedp.CSS(`#elsewhere`)), goBack())
	deadline := time.Now().Add(10 * time.Second)
	for {
		back := harness.Evaluate[bool](fr.Rig,
			`!!document.querySelector("form[data-pow-ready]")`)
		if back {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the form never came back after going back")
		}
		time.Sleep(50 * time.Millisecond)
	}
	restored := harness.Evaluate[bool](fr.Rig, `window.restored === true`)
	t.Logf("restored from the back-forward cache: %v", restored)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs: the submit held when the visitor left fired anyway", n)
	}
	// The check above runs well before the minimum age. A hold that
	// survived the trip would fire when it elapses, so wait that out.
	time.Sleep(3500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs after the minimum age: the submit held when the visitor left resumed on return", n)
	}
	fr.Run(chromedp.Evaluate[chromedp.Void](
		`document.getElementById("go").click()`))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("after coming back = %s", res)
	}
}

func TestBrowserARemovedSubmitterCancelsTheHold(t *testing.T) {
	// Released without its button, the form would post to its default
	// action with the button's name and value missing.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = 1500 * time.Millisecond },
		page: powPage(false, false, ""),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)),
		chromedp.Evaluate[chromedp.Void](
			`document.getElementById("go").remove()`))
	time.Sleep(2500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs after the submitter was removed during the hold, want 0", n)
	}
}

func TestBrowserSubmitOutsideTheForm(t *testing.T) {
	fr := newFormRig(t, rigOpts{page: powPage(false, true, "")})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("form= submit = %s", res)
	}
}

// statusJS reads the status: whether it is still the visually hidden
// region, and what it says.
const statusJS = `(() => {
	const s = document.querySelector("[data-pow-status]");
	return [s.classList.contains("rst-sr-only") ? "hidden" : "shown",
		s.getAttribute("role") || "no role", s.textContent].join(" | ");
})()`

const hint = "If this form does not respond, reload the page."

// A form whose check cannot run must never post, and must say so: a
// module that never loads and a worker that fails both show the hint,
// the one time it takes a line, and the worker's is announced in the
// live region too. A CSP that blocks every script blocks the hint's
// script as well, so that form can only stay disabled.
func TestBrowserFailureSaysSoWithoutPosting(t *testing.T) {
	cases := map[string]struct {
		opts rigOpts
		want string
	}{
		"missing module": {rigOpts{cfg: func(cfg *pow.Config) {
			cfg.ScriptURL = "/pow/missing.js"
		}}, "shown | status | " + hint},
		"throwing worker": {rigOpts{cfg: func(cfg *pow.Config) {
			cfg.WorkerURL = "/bad-worker.js"
		}}, "shown | status | " + hint},
		"blocked by CSP": {rigOpts{
			csp: "default-src 'self'; script-src 'none'",
		}, "hidden | status | " + hint},
	}
	for name, failure := range cases {
		t.Run(name, func(t *testing.T) {
			failure.opts.page = powPage(false, false, "")
			fr := newFormRig(t, failure.opts)
			fr.Run(chromedp.Navigate(fr.Origin+"/"),
				chromedp.WaitVisible(chromedp.CSS(`#go`)))
			time.Sleep(300 * time.Millisecond)
			fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
			time.Sleep(500 * time.Millisecond)
			got := harness.Evaluate[string](fr.Rig, statusJS)
			if got != failure.want {
				t.Errorf("the status reads %q, want %q", got, failure.want)
			}
			if posts := fr.posts.Load(); posts != 0 {
				t.Fatalf("%d POSTs from a form whose check could not run",
					posts)
			}
		})
	}
}

// busyWatch notes, before any page script runs, whether #go ever wore
// the busy look (aria-busy and a spinner) and when the proof was done.
const busyWatch = `(() => {
	window.__busy = false;
	document.addEventListener("pow:solved",
		() => { window.__solved = true; }, true);
	new MutationObserver(() => {
		const b = document.getElementById("go");
		if (b && b.getAttribute("aria-busy") === "true" &&
			b.querySelector("[rst-spin]")) window.__busy = true;
	}).observe(document, {subtree: true, childList: true, attributes: true});
})()`

// While the proof computes, the submit wears the busy look the status
// line's words used to stand in for, and drops it once the proof is
// done; the live region stays empty, since nothing went wrong.
func TestBrowserTheSubmitIsBusyWhileItSolves(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg:  func(cfg *pow.Config) { cfg.Difficulty = 16 },
		page: powPage(false, false, ""),
	})
	fr.Run(chromedp.Func(func(
		ctx context.Context, target *chromedp.Target,
	) error {
		_, err := cdp.Call(ctx, target, page.AddScriptToEvaluateOnNewDocument,
			page.AddScriptToEvaluateOnNewDocumentParams{Source: busyWatch})
		return err
	}))
	fr.waitReady(t)
	fr.Run(chromedp.Poll[chromedp.Void](`window.__solved === true`,
		chromedp.WithPollingTimeout(20*time.Second)))
	got := harness.Evaluate[string](fr.Rig, `(() => {
		const b = document.getElementById("go");
		return [window.__busy ? "was busy" : "never busy",
			b.getAttribute("aria-busy") || "idle",
			b.querySelector("[rst-spin]") ? "spinner" : "no spinner"]
			.join(", ");
	})()`)
	if want := "was busy, idle, no spinner"; got != want {
		t.Errorf("the submit while and after solving: %q, want %q",
			got, want)
	}
	if got, want := harness.Evaluate[string](fr.Rig, statusJS),
		"hidden | status | "; got != want {
		t.Errorf("once solved the status reads %q, want %q", got, want)
	}
}

// holdWorker keeps each proof from starting until window.__start() runs,
// so a test decides what happens while the submit is busy.
const holdWorker = `(() => {
	const post = Worker.prototype.postMessage;
	Worker.prototype.postMessage = function (message) {
		window.__start = () => post.call(this, message);
	};
	document.addEventListener("pow:solved",
		() => { window.__solved = true; }, true);
})()`

// A person holds the mouse button down for about a tenth of a second,
// and the proof can finish in that time. The spinner lies over the
// button's middle, where the pointer is; if the press lands on the
// spinner, taking it away leaves the browser no element to click, and
// the submit does nothing.
func TestBrowserAPressOutlastsTheSpinner(t *testing.T) {
	const style = `<style>#go { position: relative; }
		#go > [rst-spin] { position: absolute; inset: 0; }</style>`
	fr := newFormRig(t, rigOpts{page: powPage(false, false, style)})
	fr.Run(chromedp.Func(func(
		ctx context.Context, target *chromedp.Target,
	) error {
		_, err := cdp.Call(ctx, target, page.AddScriptToEvaluateOnNewDocument,
			page.AddScriptToEvaluateOnNewDocumentParams{Source: holdWorker})
		return err
	}))
	fr.waitReady(t)
	at := harness.Evaluate[[]float64](fr.Rig, `(() => {
		const box = document.getElementById("go").getBoundingClientRect();
		return [box.x + box.width / 2, box.y + box.height / 2];
	})()`)
	if !harness.Evaluate[bool](fr.Rig,
		`document.querySelector("#go > [rst-spin]") !== null`) {
		t.Fatal("the submit is not busy, so this press proves nothing")
	}
	mouse := func(kind input.DispatchMouseEventType) {
		fr.Run(chromedp.MouseEvent(kind, at[0], at[1],
			chromedp.ButtonLeft, chromedp.ClickCount(1)))
	}
	mouse(input.DispatchMouseEventTypeMousePressed)
	fr.Run(chromedp.Evaluate[chromedp.Void](`window.__start()`),
		chromedp.Poll[chromedp.Void](`window.__solved === true &&
			!document.querySelector("#go > [rst-spin]")`,
			chromedp.WithPollingTimeout(20*time.Second)))
	mouse(input.DispatchMouseEventTypeMouseReleased)
	for end := time.Now().Add(5 * time.Second); fr.posts.Load() == 0; {
		if time.Now().After(end) {
			t.Fatal("the press was lost: nothing was posted")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if res := fr.result(t); res != "ok" {
		t.Fatalf("submission = %s", res)
	}
}

func TestBrowserWhenSolvedContract(t *testing.T) {
	t.Run("NoProof resolves at once", func(t *testing.T) {
		fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Difficulty = pow.NoProof }, page: powPage(false, false, "")})
		fr.Run(chromedp.Navigate(fr.Origin + "/"))
		got := harness.Evaluate[string](fr.Rig,
			fmt.Sprintf(whenSolvedJS, fr.scriptURL, "{}"),
			chromedp.EvalAwaitPromise)
		if !strings.Contains(got, `"pow_seal"`) {
			t.Fatalf("whenSolved on a NoProof form = %s, want its fields", got)
		}
	})
	t.Run("bound rejects", func(t *testing.T) {
		fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Bind = true }, page: powPage(true, false, "")})
		fr.waitReady(t)
		got := harness.Evaluate[string](fr.Rig,
			fmt.Sprintf(whenSolvedJS, fr.scriptURL, "{}"),
			chromedp.EvalAwaitPromise)
		if !strings.HasPrefix(got, "rejected:") {
			t.Fatalf("whenSolved on a bound form = %s, want rejected", got)
		}
	})
	t.Run("worker failure rejects", func(t *testing.T) {
		fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.WorkerURL = "/bad-worker.js" }, page: powPage(false, false, "")})
		fr.waitReady(t)
		got := harness.Evaluate[string](fr.Rig,
			fmt.Sprintf(whenSolvedJS, fr.scriptURL, "{timeout: 60000}"),
			chromedp.EvalAwaitPromise)
		if !strings.Contains(got, "worker failed") {
			t.Fatalf("whenSolved with a failing worker = %s, want rejected because the worker failed (not a timeout)", got)
		}
	})
	t.Run("leaving the page rejects", func(t *testing.T) {
		fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Difficulty = 40 }, page: powPage(false, false, "")})
		fr.waitReady(t)
		got := harness.Evaluate[string](fr.Rig, fmt.Sprintf(`(async () => {
			const m = await import(%q);
			const p = m.whenSolved(document.getElementById("f"));
			dispatchEvent(new PageTransitionEvent("pagehide", {persisted: true}));
			try { await p; return "resolved"; } catch (e) { return "rejected: " + e.message; }
		})()`, fr.scriptURL), chromedp.EvalAwaitPromise)
		if !strings.Contains(got, "page was left") {
			t.Fatalf("whenSolved across pagehide = %s, want rejected because the page was left", got)
		}
	})
	t.Run("timeout rejects", func(t *testing.T) {
		fr := newFormRig(t, rigOpts{cfg: func(c *pow.Config) { c.Difficulty = 40 }, page: powPage(false, false, "")})
		fr.waitReady(t)
		got := harness.Evaluate[string](fr.Rig,
			fmt.Sprintf(whenSolvedJS, fr.scriptURL, "{timeout: 200}"),
			chromedp.EvalAwaitPromise)
		if !strings.Contains(got, "timed out") {
			t.Fatalf("whenSolved past its timeout = %s, want rejected as timed out", got)
		}
	})
}

// disableJavaScript turns off script execution in the page.
func disableJavaScript() chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(
		ctx context.Context, target *chromedp.Target,
	) error {
		_, err := cdp.Call(ctx, target, emulation.SetScriptExecutionDisabled,
			emulation.SetScriptExecutionDisabledParams{Value: true})
		return err
	})
}

func TestBrowserNoProofWorksWithoutJavaScript(t *testing.T) {
	fr := newFormRig(t, rigOpts{
		cfg: func(c *pow.Config) { c.Difficulty = pow.NoProof; c.MinAge = 3 * time.Second },
		page: func(fr *formRig) string {
			f := fr.g.FollowOn(time.Now(), "s")
			return `<!doctype html><title>np</title><form id=f method=post action=/submit>` + string(f.Fields()) +
				`<button id=go type=submit>Send</button></form>`
		},
	})
	fr.Run(disableJavaScript(), chromedp.Navigate(fr.Origin+"/"),
		chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("NoProof follow-on form without JavaScript = %s, want ok", res)
	}
}

func TestBrowserProofFormWithoutJavaScriptCannotSubmit(t *testing.T) {
	fr := newFormRig(t, rigOpts{page: powPage(false, false, "")})
	fr.Run(disableJavaScript(), chromedp.Navigate(fr.Origin+"/"),
		chromedp.WaitVisible(chromedp.CSS(`#ns`)), chromedp.Click(chromedp.CSS(`#go`)))
	time.Sleep(500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs from a disabled proof form with JavaScript off", n)
	}
}

func TestBrowserEnterBeforeReadyPostsNothing(t *testing.T) {
	// Review focus 4: implicit submission with the default button
	// disabled must do nothing.
	fr := newFormRig(t, rigOpts{page: powPage(false, false, ""), delayModule: 2 * time.Second})
	fr.Run(chromedp.Func(func(
		ctx context.Context, target *chromedp.Target,
	) error {
		_, err := cdp.Call(ctx, target,
			page.Navigate, page.NavigateParams{URL: fr.Origin + "/"})
		return err
	}), chromedp.WaitVisible(chromedp.CSS(`#email`)), chromedp.SendKeys(chromedp.CSS(`#email`), kb.Enter))
	time.Sleep(500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs from Enter before the module loaded", n)
	}
	// Nothing appears while the module loads: a line that came and went
	// moved whatever sat below it.
	const want = "hidden | status | " + hint
	if got := harness.Evaluate[string](fr.Rig, statusJS); got != want {
		t.Errorf("before the module loaded the status reads %q, want %q",
			got, want)
	}
}

func TestBrowserBusyDoesNotHoldAPowRelease(t *testing.T) {
	// The visitor already watched pow's hold; busy.js adding its own
	// 650ms after it is a second wait for nothing.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.MinAge = time.Second },
		page: powPage(false, false, `<script defer src="/busy.js"></script>`),
	})
	fr.waitReady(t)
	clicked := time.Now()
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("with busy.js loaded = %s", res)
	}
	if n := fr.posts.Load(); n != 1 {
		t.Fatalf("%d POSTs, want 1", n)
	}
	if d := time.UnixMilli(fr.postedAt.Load()).Sub(clicked); d > 1500*time.Millisecond {
		t.Fatalf("POST %v after the click: busy.js held a submit pow had already held", d)
	}
}

func TestBrowserBusyAndPowShareTheButton(t *testing.T) {
	// During pow's hold the button stays busy (busy.js must not hand it
	// back a tick later), and a binding changed mid-hold still submits:
	// the deadlock this guards against left the form busy and the button
	// disabled for good.
	fr := newFormRig(t, rigOpts{
		cfg:  func(c *pow.Config) { c.Bind = true; c.MinAge = 1500 * time.Millisecond },
		page: powPage(true, false, `<script defer src="/busy.js"></script>`),
	})
	fr.waitReady(t)
	fr.Run(chromedp.Click(chromedp.CSS(`#go`)))
	time.Sleep(500 * time.Millisecond)
	busy := harness.Evaluate[string](fr.Rig,
		`document.getElementById("go").getAttribute("aria-busy") || ""`)
	if busy != "true" {
		t.Fatalf("aria-busy during pow's hold = %q, want true", busy)
	}
	fr.Run(chromedp.Evaluate[chromedp.Void](
		`document.getElementById("email").value = "b@example.com"`))
	if res := fr.result(t); res != "ok" {
		t.Fatalf("binding changed during the hold, with busy.js loaded = %s", res)
	}
}

func TestBrowserBusyHoldIsCancelledByNavigation(t *testing.T) {
	// busy.js on its own had the same race: its 650ms hold cancelled only
	// on pagehide, which fires after a slow destination commits.
	fr := newFormRig(t, rigOpts{page: func(*formRig) string {
		return `<!doctype html><title>busy</title><form method=post action=/submit>` +
			`<button id=go type=submit>Send</button></form><a id=slow href=/slow>elsewhere</a>` +
			`<script defer src="/busy.js"></script>`
	}})
	fr.Run(chromedp.Navigate(fr.Origin+"/"), chromedp.Click(chromedp.CSS(`#go`)), chromedp.Click(chromedp.CSS(`#slow`)))
	time.Sleep(3500 * time.Millisecond)
	if n := fr.posts.Load(); n != 0 {
		t.Fatalf("%d POSTs after navigating away during busy.js's hold, want 0", n)
	}
}
