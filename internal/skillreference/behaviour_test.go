package skillreference_test

import (
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/csrf"
	"amadan.net/rastrillo/rastrillo/dates"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/form"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/op"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/rastrillo/ui"
)

// asForm answers a refused form with the first message it was given.
type asForm struct{}

func (asForm) ShowAgain(
	visit *action.Visit, status int, errors form.Errors,
) {
	visit.Response().WriteHeader(status)
	for _, message := range errors {
		_, _ = visit.Response().Write([]byte(message))
	}
}

// refusals are the errors in the page's table of statuses.
var refusals = map[string]error{
	"op.NotFound":  op.NotFound{},
	"op.Forbidden": op.Forbidden{Reason: "a secret"},
	"op.Invalid":   op.Invalid{Fields: map[string]string{"Name": "None."}},
	"op.Conflict":  op.Conflict{Message: "Changed since."},
	"any other":    errors.New("a secret"),
}

// serving is the app behind the framework's own handler, at this origin.
func serving(t *testing.T, origin string) http.Handler {
	t.Helper()
	return newApp(t, origin).serving(t, origin)
}

func newApp(t *testing.T, origin string) *App {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "app.db"),
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := migrate.Apply(t.Context(), database,
		sessions.Schema); err != nil {
		t.Fatal(err)
	}
	if err := database.G.AutoMigrate(&Task{}); err != nil {
		t.Fatal(err)
	}
	store, err := sessions.New(sessions.Config{
		DB: database.Writer(), Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	return &App{database: database, sessions: store}
}

func (app *App) serving(t *testing.T, origin string) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/", app.router(origin))
	handler, closeAll, err := rastrillo.Handler(rastrillo.Options{
		Mux: mux, Logger: slog.New(slog.DiscardHandler),
		Locales: []string{"en"}, DefaultLocale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeAll() })
	return handler
}

func (app *App) router(origin string) http.Handler {
	router := chi.NewRouter()
	router.Use(csrf.Protect(origin))
	routes := action.NewRoutes(router,
		func(*http.Request) (*rastrillo.Ctx, error) {
			return &rastrillo.Ctx{
				Logger: slog.New(slog.DiscardHandler)}, nil
		})
	routes.Get("/", func(visit *action.Visit) {
		visit.Response().WriteHeader(http.StatusOK)
	})
	routes.Post("/", func(visit *action.Visit) {
		_, err := app.visitor(visit)
		visit.Refused(err)
	})
	routes.Post("/tasks", app.addTask)
	routes.Post("/tasks/{id}", app.renameTask)
	routes.Get("/tasks", app.tasks)
	routes.Post("/read", func(visit *action.Visit) {
		_, err := visit.ReadForm(form.Field{Name: "Name"})
		visit.Refused(err)
	})
	routes.Get("/refused", func(visit *action.Visit) {
		visit.Refused(refusals[visit.Request().FormValue("error")])
	})
	routes.Get("/showing", func(visit *action.Visit) {
		visit.RefusedShowing(
			refusals[visit.Request().FormValue("error")], asForm{})
	})
	return router
}

const appOrigin = "http://app.test"

// send makes one request with these headers, a name and a value each.
func send(
	handler http.Handler, method, path string, headers ...string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	for pair := range slices.Chunk(headers, 2) {
		request.Header.Set(pair[0], pair[1])
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// onOneLine is the page with its line breaks gone, to look for a sentence.
func onOneLine(t *testing.T) string {
	t.Helper()
	return strings.Join(strings.Fields(referencePage(t)), " ")
}

func TestTheSessionCookieIsAsTheReferencePageSays(t *testing.T) {
	t.Parallel()
	page := onOneLine(t)
	value := regexp.MustCompile(`^(__Host-)?rastrillo_session=[^;]+;`)
	for origin, name := range map[string]string{
		appOrigin:          "rastrillo_session",
		"https://app.test": "__Host-rastrillo_session",
	} {
		answer := send(serving(t, origin), http.MethodPost, "/",
			"Origin", origin)
		cookie := answer.Header().Get("Set-Cookie")
		sent := strings.Replace(cookie, "; Secure", "", 1)
		sent = value.ReplaceAllString(sent, "rastrillo_session=...;")
		if !strings.Contains(page, "`"+sent+"`") {
			t.Errorf("%s does not have the cookie %s", referencePath, sent)
		}
		secure := strings.HasPrefix(origin, "https:")
		if !strings.HasPrefix(cookie, name+"=") ||
			strings.Contains(cookie, "; Secure") != secure {
			t.Errorf("at %s the cookie is %s", origin, cookie)
		}
		if stored := answer.Header().Get("Cache-Control"); stored !=
			"no-store" {
			t.Errorf("Cache-Control beside a cookie = %q", stored)
		}
	}
}

func TestTheHeadersAreTheReferencePages(t *testing.T) {
	t.Parallel()
	sent := send(serving(t, appOrigin), http.MethodGet, "/").Header()
	shown := map[string]bool{}
	for line := range strings.Lines(fenced(t, "http")) {
		name, value, found := strings.Cut(strings.TrimSpace(line), ": ")
		if !found {
			continue
		}
		shown[http.CanonicalHeaderKey(name)] = true
		if got := sent.Get(name); got != value {
			t.Errorf("%s = %s\nthe page says %s", name, got, value)
		}
	}
	if len(shown) != len(sent) {
		t.Errorf("the page has %d headers, the answer %d: %v",
			len(shown), len(sent), sent)
	}
}

func TestTheStatusesAreTheReferencePages(t *testing.T) {
	t.Parallel()
	app := serving(t, appOrigin)
	rows := regexp.MustCompile(
		"(?m)^  \\| `?([^`|]+?)`? \\| (\\d+) \\| (\\d+)(,[^|]*)? \\|$").
		FindAllStringSubmatch(referencePage(t), -1)
	names := map[string]bool{}
	for _, row := range rows {
		names[row[1]] = true
	}
	if len(rows) != len(refusals) || len(names) != len(rows) {
		t.Fatalf("read %d rows of statuses: %q", len(rows), rows)
	}
	for _, row := range rows {
		if refusals[row[1]] == nil {
			t.Fatalf("the page's %q is not among the refusals", row[1])
		}
		query := "?" + url.Values{"error": {row[1]}}.Encode()
		for path, want := range map[string]string{
			"/refused": row[2], "/showing": row[3]} {
			answer := send(app, http.MethodGet, path+query)
			if strconv.Itoa(answer.Code) != want {
				t.Errorf("%s%s = %d, the page says %s",
					path, query, answer.Code, want)
			}
			if strings.Contains(answer.Body.String(), "secret") {
				t.Errorf("%s%s shows the error itself", path, query)
			}
		}
	}
}

func TestABodyThatCannotBeReadIsA400(t *testing.T) {
	t.Parallel()
	app := serving(t, appOrigin)
	request := httptest.NewRequest(http.MethodPost, "/read",
		strings.NewReader("Name=%zz"))
	request.Header.Set("Origin", appOrigin)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	unreadable := httptest.NewRecorder()
	app.ServeHTTP(unreadable, request)
	if unreadable.Code != http.StatusBadRequest {
		t.Errorf("a body it cannot read = %d, want 400", unreadable.Code)
	}
}

// The two switchers answer an empty form with a 400 of their own.
func TestTheReferencePagesOwnRoutesAnswer(t *testing.T) {
	t.Parallel()
	_, after, _ := strings.Cut(onOneLine(t), "**Default routes:**")
	sentence, _, _ := strings.Cut(after, "- **Flags:**")
	app := serving(t, appOrigin)
	for _, probe := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/healthz", 200},
		{http.MethodGet, "/api/version", 200},
		{http.MethodGet, rastrillo.SpeculationRulesPath, 200},
		{http.MethodPost, rastrillo.SchemeSwitchPath, 400},
		{http.MethodPost, rastrillo.LocaleSwitchPath, 400},
	} {
		answer := send(app, probe.method, probe.path,
			"Sec-Fetch-Site", "same-origin",
			"Content-Type", "application/x-www-form-urlencoded")
		if answer.Code != probe.want {
			t.Errorf("%s %s = %d, want %d", probe.method, probe.path,
				answer.Code, probe.want)
		}
		if !strings.Contains(sentence, "`"+probe.path+"`") {
			t.Errorf("%s does not name %s", referencePath, probe.path)
		}
	}
}

// The check is prose on the page, so it is written out here: change both
// when this fails.
func TestAPostIsCheckedAsTheReferencePageSays(t *testing.T) {
	t.Parallel()
	app := serving(t, appOrigin)
	const site, other = "Sec-Fetch-Site", "http://other.test"
	for _, probe := range []struct {
		headers []string
		want    int
	}{
		{nil, 403},
		{[]string{site, "same-origin"}, 200},
		{[]string{site, "none"}, 200},
		{[]string{site, "same-site"}, 403},
		{[]string{site, "same-origin", "Origin", other}, 200},
		{[]string{site, "cross-site", "Origin", appOrigin}, 403},
		{[]string{"Origin", appOrigin}, 200},
		{[]string{"Origin", other, "Referer", appOrigin + "/"}, 403},
		{[]string{"Referer", appOrigin + "/notes"}, 200},
		{[]string{"Referer", other + "/"}, 403},
	} {
		answer := send(app, http.MethodPost, "/", probe.headers...)
		if answer.Code != probe.want {
			t.Errorf("a post with %v = %d, want %d",
				probe.headers, answer.Code, probe.want)
		}
	}
}

// drawn is one template call on the data an app would give it. The space
// before PM is a narrow one, which keeps the two together.
func drawn(t *testing.T, call string) string {
	t.Helper()
	partials, err := template.New("").Funcs(ui.Funcs()).Funcs(
		template.FuncMap{"asset": func(name string) string {
			return "/" + name
		}}).ParseFS(ui.Templates(), "*.html")
	if err != nil {
		t.Fatal(err)
	}
	page, err := partials.New("page").Parse("{{$L := localizer $}}" + call)
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	var text strings.Builder
	err = page.Execute(&text, map[string]any{
		"L": ui.NewLocalizer("en", "en",
			func(key string, args ...any) string {
				return strings.TrimSpace(fmt.Sprintln(
					append([]any{key}, args...)...))
			}),
		"Amount": int64(123450), "Currency": "EUR", "Count": 1234,
		"Name": "Ada",
		"At":   time.Date(2026, 3, 9, 14, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	return strings.ReplaceAll(text.String(), "\u202f", " ")
}

func TestTheReferencePagesTemplateCallsWork(t *testing.T) {
	t.Parallel()
	for call, want := range map[string]string{
		`{{template "field-text" dict "L" $L "Name" "Title" ` +
			`"Label" "Title"}}`: `name="Title"`,
		`{{path $ "/notes"}}`:                "/notes",
		`{{path $ (asset "static/app.js")}}`: "/static/app.js",
		`{{T $L "key"}}`:                     "key",
		`{{Tf $L "key" "name" .Name}}`:       "key name Ada",
		`{{money $L .Amount .Currency}}`:     "€1,234.50",
		`{{date $L .At "date"}}`:             "March 9",
		`{{number $L .Count}}`:               "1,234",
		`{{icon "plus"}}`:                    "<svg",
		`{{opt $ "Key"}}`:                    "",
	} {
		if !strings.Contains(referencePage(t), "`"+call+"`") {
			t.Errorf("%s does not have the call %s", referencePath, call)
		}
		got := drawn(t, call)
		if !strings.Contains(got, want) || want == "" && got != "" {
			t.Errorf("%s drew %q, want %q", call, got, want)
		}
	}
}

func TestTheKindsOfDateAreTheReferencePages(t *testing.T) {
	t.Parallel()
	_, after, _ := strings.Cut(onOneLine(t), "The kinds of date: ")
	list, _, _ := strings.Cut(after, ". `static/app.css`")
	var kinds []string
	for item := range strings.SplitSeq(list, "; ") {
		kind, want, _ := strings.Cut(strings.TrimPrefix(item, "`"), "` ")
		kinds = append(kinds, kind)
		got := drawn(t, `{{date $L .At "`+kind+`"}}`)
		if !strings.Contains(got, ">"+want+"<") && got != want {
			t.Errorf("%s drew %q, the page says %q", kind, got, want)
		}
	}
	if !slices.Equal(kinds, dates.Kinds) {
		t.Errorf("the page has the kinds %q, want %q", kinds, dates.Kinds)
	}
}
