package main

import (
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/spec/shared"
)

func TestAFlashIsShownOnceAndOnlyOnTheHomePage(t *testing.T) {
	ann := start(t).signedIn("ann")
	if got := ann.get("/").elements("data-flash"); len(got) != 0 {
		t.Error("a flash is shown before one was set")
	}
	ann.post("/notes", note("Milk", "")).wants(http.StatusSeeOther)
	for _, path := range []string{"/notes/1", "/notes", "/signin"} {
		if len(ann.get(path).elements("data-flash")) != 0 {
			t.Errorf("%s shows the flash", path)
		}
	}
	shown := ann.get("/").elements("data-flash")
	if len(shown) != 1 || textOf(shown[0]) != "Note created." {
		t.Fatalf("the home page shows %d flashes", len(shown))
	}
	if kind, _ := attributeOf(shown[0], "data-kind"); kind != "notice" {
		t.Errorf("the kind is %q, want notice", kind)
	}
	if got := ann.get("/").elements("data-flash"); len(got) != 0 {
		t.Error("the flash is shown again")
	}
}

func TestAMalformedFlashIsClearedAndNotShown(t *testing.T) {
	visitor := start(t).browser()
	for _, value := range []string{"", "!!!", "AAAAA", "bm90aWNl"} {
		page := visitor.get("/", "Cookie", "rastrillo_flash="+value).
			wants(http.StatusOK).wantsHeader("Set-Cookie", "rastrillo_flash="+
			"; Path=/; Max-Age=0; HttpOnly; SameSite=Lax")
		if len(page.elements("data-flash")) != 0 {
			t.Errorf("the value %q is shown", value)
		}
	}
}

func TestEverySharedFileIsServed(t *testing.T) {
	visitor := start(t).browser()
	types := map[string]string{".css": "text/css; charset=utf-8",
		".js":  "text/javascript; charset=utf-8",
		".txt": "text/plain; charset=utf-8"}
	served := 0
	err := fs.WalkDir(shared.Files, "fixtures/static", func(
		path string, entry fs.DirEntry, err error,
	) error {
		if err != nil || entry.IsDir() {
			return err
		}
		served++
		content, err := shared.Files.ReadFile(path)
		if err != nil {
			return err
		}
		address := strings.TrimPrefix(path, "fixtures")
		file := visitor.get(address).wants(http.StatusOK).
			wantsHeader("Cache-Control", "no-cache").
			wantsHeader("Content-Type", types[filepath.Ext(path)])
		if file.body != string(content) {
			t.Errorf("%s is not the shared file", address)
		}
		return nil
	})
	if err != nil || served == 0 {
		t.Errorf("walked %d shared files, then %v", served, err)
	}
}

// ASSET-5: the two lines are one list, and net/http reads only the first.
func TestAMatchOnASecondIfNoneMatchLineIsFound(t *testing.T) {
	probe := start(t)
	request, err := http.NewRequest(
		http.MethodGet, probe.address+"/static/probe.css", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header["If-None-Match"] = []string{
		`"other"`, `"3aa8fadabb278118"`}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotModified {
		t.Errorf("status %d, want 304", response.StatusCode)
	}
}

func TestALinkToAFileHoldsItsHash(t *testing.T) {
	visitor := start(t).browser()
	link, _ := attributeOf(visitor.get("/").elements("data-asset")[0], "href")
	if link != "/static/probe.3aa8fadabb278118.css" {
		t.Errorf("the link is %s", link)
	}
	current := visitor.get(link).wants(http.StatusOK).wantsHeader(
		"Cache-Control", "public, max-age=31536000, immutable")
	visitor.get(link, "If-None-Match", current.Header.Get("ETag")).
		wants(http.StatusNotModified)
	visitor.get("/static/probe.0123456789abcdef.css").
		wants(http.StatusOK).wantsHeader("Cache-Control", "no-cache")
	for _, path := range []string{
		"/static/", "/static/nested", "/static/none.css",
		"/static/..%2fprobe.db", "/static/nested/%2e%2e/probe.css",
	} {
		visitor.get(path).wants(http.StatusNotFound)
	}
}

func TestAFailureHasAReferenceThatIsInTheLog(t *testing.T) {
	probe := start(t)
	reference := regexp.MustCompile(`^[a-z2-7]{6}$`)
	for _, failure := range []struct{ method, path, text string }{
		{http.MethodGet, "/probe/panic", "probe-secret-panic"},
		{http.MethodGet, "/probe/fail", "probe-secret-fail"},
		{http.MethodPost, "/probe/orphan", "violates foreign key"},
	} {
		page := probe.browser().send(failure.method, failure.path, "").
			wants(http.StatusInternalServerError)
		refs := page.texts("data-ref")
		if len(refs) != 1 || !reference.MatchString(refs[0]) {
			t.Fatalf("%s: the references are %q", failure.path, refs)
		}
		if !strings.Contains(probe.log.lineWith(failure.text), refs[0]) {
			t.Errorf("%s: no log line has %s and %s",
				failure.path, failure.text, refs[0])
		}
		if strings.Contains(page.body, failure.text) {
			t.Errorf("%s: the page holds the error", failure.path)
		}
	}
	if probe.count("SELECT count(*) FROM probe_children") != 0 {
		t.Error("the orphan went in")
	}
}

// ERR-1: a crash in the page that answers a crash still gets an answer.
func TestACrashInTheErrorPageGetsAPlainAnswer(t *testing.T) {
	probe := startWith(t, func(
		http.ResponseWriter, *http.Request, int, string,
	) {
		panic("the error page crashed")
	})
	answer := probe.browser().get("/probe/panic").
		wants(http.StatusInternalServerError).
		wantsHeader("Content-Type", "text/plain; charset=utf-8")
	if answer.body != "Something went wrong.\n" {
		t.Errorf("the body is %q", answer.body)
	}
	line := probe.log.lineWith("the error page crashed")
	if !regexp.MustCompile(` ref=[a-z2-7]{6} `).MatchString(line) {
		t.Errorf("the log says %q of the second crash, want a reference", line)
	}
	probe.browser().get("/healthz").wants(http.StatusOK)
}

func TestAClientThatAsksForJSONGetsIt(t *testing.T) {
	ann := start(t).signedIn("ann")
	for path, want := range map[string]string{
		"/probe/panic": `^{"status":500,"ref":"[a-z2-7]{6}"}\n?$`,
		"/probe/fail":  `^{"status":500,"ref":"[a-z2-7]{6}"}\n?$`,
		"/notes/99":    `^{"status":404}\n?$`,
		"/notes/abc":   `^{"status":404}\n?$`,
	} {
		answer := ann.get(path, "Accept", "text/html, application/json").
			wantsHeader("Content-Type", "application/json")
		if !regexp.MustCompile(want).MatchString(answer.body) {
			t.Errorf("%s: the body is %s", path, answer.body)
		}
	}
}

func TestASlowAnswerSaysThatItIsWaiting(t *testing.T) {
	probe := start(t)
	page := probe.browser().get("/probe/slow?ms=20").wants(http.StatusOK)
	if page.body != "done" {
		t.Errorf("the body is %q, want done", page.body)
	}
	if probe.log.lineWith("probe-slow-waiting") == "" {
		t.Error("the log does not say probe-slow-waiting")
	}
}

func TestThePagesOutsideTheNotesAreThere(t *testing.T) {
	visitor := start(t).browser()
	if len(visitor.get("/signin").elements("data-signin")) != 1 {
		t.Error("the sign-in page has no [data-signin]")
	}
	visitor.get("/probe/header").wants(http.StatusOK).
		wantsHeader("X-Frame-Options", "SAMEORIGIN")
	visitor.get("/").wantsHeader("X-Frame-Options", "DENY")
	for _, path := range []string{"/nowhere", "/healthz/", "/notes/"} {
		visitor.get(path).wants(http.StatusNotFound)
	}
}
