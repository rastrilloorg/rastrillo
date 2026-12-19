package blogtest

import (
	"database/sql"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"

	genlocales "blog/gen/locales"
	"blog/internal/blog"
)

// A post body is written in the editor and stored as HTML. These tests
// pin the server's half: whatever arrives is normalised before it is
// stored, the post page rebuilds the markup rather than trusting it,
// and bodies written before the editor keep every word.

func storedBody(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()
	post, err := blog.Get(db, id)
	if err != nil {
		t.Fatalf("get %d: %v", id, err)
	}
	return post.Body
}

// A scriptless or hand-made POST never went through the editor, so the
// server does what the editor would have: event attributes and scripts
// go, the words stay.
func TestPostBodyIsNormalisedOnSave(t *testing.T) {
	app, db := newApp(t)
	hostile := `<p onclick=x>Hi</p><script>x</script>`

	// The editor's mark claims the value is the editor's HTML, which a
	// hand-made POST can forge; it is normalised all the same.
	rec := post(t, app, "/admin/posts", url.Values{"Title": {"T"},
		"Body": {hostile}, "Body.rte": {"1"}})
	wantStatus(t, rec, http.StatusSeeOther)
	var id int64
	if _, err := fmt.Sscanf(rec.Header().Get("Location"), "/admin/posts/%d",
		&id); err != nil {
		t.Fatalf("Location %q: %v", rec.Header().Get("Location"), err)
	}
	if got := storedBody(t, db, id); got != "<p>Hi</p>" {
		t.Errorf("create stored %q, want %q", got, "<p>Hi</p>")
	}

	rec = post(t, app, fmt.Sprintf("/admin/posts/%d/edit-basics", id),
		url.Values{"Title": {"T"},
			"Body": {`<h2 style="color:red">Again</h2><iframe src="/">` +
				`</iframe>`}, "Body.rte": {"1"}})
	wantStatus(t, rec, http.StatusSeeOther)
	if got := storedBody(t, db, id); got != "<h2>Again</h2>" {
		t.Errorf("update stored %q, want %q", got, "<h2>Again</h2>")
	}
}

// A 400 re-render hands the editor what would have been stored, not
// what was posted.
func TestARefusedSaveEchoesTheNormalisedBody(t *testing.T) {
	app, _ := newApp(t)
	rec := post(t, app, "/admin/posts", url.Values{"Title": {""},
		"Body": {`<p onclick="x()">Kept</p>`}, "Body.rte": {"1"}})
	wantStatus(t, rec, http.StatusBadRequest)
	body := rec.Body.String()
	wantContains(t, body,
		`data-rst-rte-value="&lt;p&gt;Kept&lt;/p&gt;">Kept</textarea>`)
	wantNotContains(t, body, "onclick")
}

// Without script the body is the bare textarea, and what a person types
// there is text: the form posts no editor mark, so the server escapes it
// before normalising, and "x<y" and "use <b> for bold" keep every
// character, each line a paragraph.
func TestScriptlessCreateKeepsEveryWord(t *testing.T) {
	app, db := newApp(t)
	rec := post(t, app, "/admin/posts", url.Values{"Title": {"T"},
		"Body": {"x<y\r\nuse <b> for bold"}})
	wantStatus(t, rec, http.StatusSeeOther)
	var id int64
	fmt.Sscanf(rec.Header().Get("Location"), "/admin/posts/%d", &id)
	if got, want := storedBody(t, db, id),
		"<p>x&lt;y</p>\n<p>use &lt;b&gt; for bold</p>"; got != want {
		t.Errorf("stored %q, want %q", got, want)
	}
}

// A scriptless edit shows the body's words in the textarea, not its
// markup, so posting them back unchanged keeps every word and never
// escapes the markup into the text. The formatting does not survive a
// scriptless save: plain text has none.
func TestScriptlessEditKeepsEveryWord(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "T",
		"<p>x&lt;y</p>\n<p>use &lt;b&gt; for <strong>bold</strong></p>", false)

	body := get(t, app, fmt.Sprintf("/admin/posts/%d/edit", id)).Body.String()
	match := regexp.MustCompile(`(?s)<textarea[^>]*name="Body"[^>]*>(.*?)` +
		`</textarea>`).FindStringSubmatch(body)
	if match == nil {
		t.Fatalf("no Body textarea:\n%s", body)
	}
	shown := html.UnescapeString(match[1])
	if shown != "x<y\nuse <b> for bold" {
		t.Fatalf("the textarea shows %q", shown)
	}
	for index := 0; index < 2; index++ {
		rec := post(t, app, fmt.Sprintf("/admin/posts/%d/edit-basics", id),
			url.Values{"Title": {"T"}, "Body": {strings.ReplaceAll(shown,
				"\n", "\r\n")}})
		wantStatus(t, rec, http.StatusSeeOther)
		if got, want := storedBody(t, db, id),
			"<p>x&lt;y</p>\n<p>use &lt;b&gt; for bold</p>"; got != want {
			t.Errorf("save %d stored %q, want %q", index+1, got, want)
		}
	}
}

// The mounted editor posts its mark beside the body, so what it wrote is
// HTML and its formatting is kept.
func TestEditorSubmissionKeepsFormatting(t *testing.T) {
	app, db := newApp(t)
	rec := post(t, app, "/admin/posts", url.Values{"Title": {"T"},
		"Body":     {"<h2>Intro</h2><p>x&lt;y and <strong>bold</strong></p>"},
		"Body.rte": {"1"}})
	wantStatus(t, rec, http.StatusSeeOther)
	var id int64
	fmt.Sscanf(rec.Header().Get("Location"), "/admin/posts/%d", &id)
	if got, want := storedBody(t, db, id),
		"<h2>Intro</h2>\n<p>x&lt;y and <strong>bold</strong></p>"; got != want {
		t.Errorf("stored %q, want %q", got, want)
	}
}

// A body stored as plain text, before the editor, reads as HTML now:
// its lines become paragraphs.
func TestOldPlainTextPostsRenderAsParagraphs(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Old", "one\n\ntwo", true)

	body := get(t, app, fmt.Sprintf("/posts/%d", id)).Body.String()
	wantContains(t, body, "<p>one</p>")
	wantContains(t, body, "<p>two</p>")
}

func TestPostPageRendersFormatting(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Bold", "<p><strong>b</strong></p>", true)

	body := get(t, app, fmt.Sprintf("/posts/%d", id)).Body.String()
	wantContains(t, body, "<strong>b</strong>")
}

// The page rebuilds the markup from the document every time, so a body
// that reached the table some other way (a direct write, a restore)
// still cannot put its own markup on the page.
func TestPostPageNeverEmitsStoredMarkup(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Direct", `<p style="color:red" onclick="x()">Hi `+
		`<a href="javascript:alert(1)">there</a></p><img src=x `+
		`onerror=alert(1)>`, true)

	body := get(t, app, fmt.Sprintf("/posts/%d", id)).Body.String()
	wantContains(t, body, "<p>Hi there</p>")
	for _, bad := range []string{"style=", "onclick", "javascript:", "<img",
		"onerror"} {
		wantNotContains(t, body, bad)
	}
}

// The editor is handed what the field would store, never the stored
// bytes: an old row's style attribute would otherwise reach the page
// inside the editor, where the CSP refuses it.
func TestEditFormGetsTheNormalisedBody(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Styled", `<p style="color:red" onclick="x()">Hi</p>`,
		false)

	body := get(t, app, fmt.Sprintf("/admin/posts/%d/edit", id)).Body.String()
	wantContains(t, body,
		`data-rst-rte-value="&lt;p&gt;Hi&lt;/p&gt;">Hi</textarea>`)
	wantNotContains(t, body, "color:red")
	wantNotContains(t, body, "onclick")
}

// The admin show page lists the body as words, not tags.
func TestShowPageListsTheBodyAsText(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Shown",
		"<h2>Intro</h2><p>Some <strong>bold</strong> words</p>", false)

	body := get(t, app, fmt.Sprintf("/admin/posts/%d", id)).Body.String()
	wantContains(t, body, "Some bold words")
	wantNotContains(t, body, "&lt;strong&gt;")
}

// Both form screens draw the body as an rte-field and load the
// editor's stylesheet and module from /rte/, fingerprinted; the
// assets answer from the app's own mount.
func TestFormScreensLoadTheEditor(t *testing.T) {
	app, db := newApp(t)
	id := seed(t, db, "Edit me", "<p>x</p>", false)

	cssRe := regexp.MustCompile(`<link rel="stylesheet" href="(/rte/rte\.` +
		`[0-9a-f]{16}\.css)">`)
	jsRe := regexp.MustCompile(`<script type="module" src="(/rte/rte-` +
		`field\.[0-9a-f]{16}\.js)"></script>`)
	for _, target := range []string{"/admin/posts/new",
		fmt.Sprintf("/admin/posts/%d/edit", id)} {
		body := get(t, app, target).Body.String()
		wantContains(t, body, `data-rst-rte data-rst-rte-format="html"`)
		wantContains(t, body, `name="Body"`)
		css, js := cssRe.FindStringSubmatch(body), jsRe.FindStringSubmatch(body)
		if css == nil || js == nil {
			t.Fatalf("%s does not link the editor's assets:\n%s", target, body)
		}
		for _, asset := range []struct{ path, typ string }{{css[1], "text/css"},
			{js[1], "text/javascript"}} {
			rec := get(t, app, asset.path)
			wantStatus(t, rec, http.StatusOK)
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct,
				asset.typ) {
				t.Errorf("%s: Content-Type %q, want %s", asset.path, ct,
					asset.typ)
			}
		}
	}
	// The module's own imports are relative, so they resolve against
	// /rte/ unhashed; the mount serves them too.
	wantStatus(t, get(t, app, "/rte/prosemirror/prosemirror.js"), http.StatusOK)
}

// The editor's script runs under the blog's own CSP: same-origin
// scripts, no inline script or style. A module from /rte/ is 'self'.
func TestTheEditorLoadsUnderTheDefaultCSP(t *testing.T) {
	app, _ := newApp(t)
	rec := get(t, app, "/admin/posts/new")
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp,
		"unsafe-inline") {
		t.Fatalf("CSP %q is not the default the editor is written for", csp)
	}
	body := rec.Body.String()
	for _, bad := range []string{"<script>", " style=", "javascript:"} {
		wantNotContains(t, body, bad)
	}
}

// bootAt builds the app on the database file at path, as main.go does,
// and returns its handler and a func that closes it. The upgrade test
// needs two starts against one file.
func bootAt(t *testing.T, path string) (http.Handler, *sql.DB, func()) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var db *sql.DB
	handler, closeApp, err := rastrillo.Handler(rastrillo.Options{
		DBPath:        path,
		Migrations:    blog.Migrations,
		BaseCatalog:   genlocales.BaseCatalog,
		Logger:        logger,
		Locales:       genlocales.Locales,
		DefaultLocale: genlocales.DefaultLocale,
		Router: func(database *sql.DB) (*http.ServeMux, error) {
			db = database
			return appRouter(database, logger, genlocales.DefaultLocale,
				genlocales.Locales)
		},
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	return handler, db, func() { closeApp() }
}

// Bodies stored before the editor are plain text. Read as HTML, "x<y"
// would lose "y" and "use <b> for bold" would turn bold and lose its
// "<b>". The first start after the upgrade rewrites each such body as
// the HTML of the same text, once: a second start must not escape the
// result again.
func TestPlainTextBodiesFromBeforeTheEditorKeepEveryWord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blog.db")
	old, err := rastrillo.OpenDB(path, blog.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{
		"x<y":                      "<p>x&lt;y</p>",
		"use <b> for bold":         "<p>use &lt;b&gt; for bold</p>",
		"one\n\ntwo":               "<p>one</p>\n<p>two</p>",
		"a &amp; b\r\nsecond line": "<p>a &amp;amp; b</p>\n<p>second line</p>",
		"<script>alert(1)</script>": "<p>&lt;script&gt;alert(1)&lt;/" +
			"script&gt;</p>",
	}
	ids := map[string]int64{}
	for text := range bodies {
		res, err := old.Exec(`INSERT INTO posts (title, body, published, `+
			`created_at, updated_at) VALUES ('Old', ?, 1, `+
			`'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, text)
		if err != nil {
			t.Fatal(err)
		}
		ids[text], _ = res.LastInsertId()
	}
	old.Close()

	for start := 1; start <= 2; start++ {
		handler, db, closeApp := bootAt(t, path)
		for text, want := range bodies {
			if got := storedBody(t, db, ids[text]); got != want {
				t.Errorf("start %d: %q stored as %q, want %q", start, text,
					got, want)
			}
		}
		page := get(t, handler, fmt.Sprintf("/posts/%d",
			ids["x<y"])).Body.String()
		wantContains(t, page, "<p>x&lt;y</p>")
		page = get(t, handler, fmt.Sprintf("/posts/%d",
			ids["use <b> for bold"])).Body.String()
		wantContains(t, page, "<p>use &lt;b&gt; for bold</p>")
		closeApp()
	}

	// A body saved through the editor after the upgrade is HTML
	// already, and a later start leaves it alone.
	handler, _, closeApp := bootAt(t, path)
	rec := post(t, handler, fmt.Sprintf("/admin/posts/%d/edit-basics",
		ids["x<y"]), url.Values{"Title": {"Old"}, "Body": {"<p>a &lt; b</p>"},
		"Body.rte": {"1"}})
	wantStatus(t, rec, http.StatusSeeOther)
	closeApp()
	_, db, closeApp := bootAt(t, path)
	defer closeApp()
	if got := storedBody(t, db, ids["x<y"]); got != "<p>a &lt; b</p>" {
		t.Errorf("a body saved after the upgrade became %q on the next start",
			got)
	}
}
