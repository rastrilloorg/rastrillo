package action_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/basepath"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
	_ "amadan.net/rastrillo/rastrillo/locales/fr"
	"amadan.net/rastrillo/rastrillo/view"
	"github.com/go-chi/chi/v5"
)

// seen puts what an action can read of its route in a header.
func seen(visit *action.Visit) {
	request := visit.Request()
	visit.Response().Header().Set("X-Seen", strings.Join([]string{
		request.URL.Path, request.Pattern, visit.PathValue("name"),
		chi.URLParam(request, "file"), request.PathValue("name"),
		chi.RouteContext(request.Context()).RoutePattern(),
	}, " | "))
}

// zip answers in gzip when the client takes it, under a validator.
func zip(visit *action.Visit) {
	response := visit.Response()
	response.Header().Set("ETag", `"one"`)
	response.Header().Set("Vary", "Accept-Encoding")
	if !strings.Contains(
		visit.Request().Header.Get("Accept-Encoding"), "gzip") {
		http.ServeContent(response, visit.Request(), "page.html",
			time.Time{}, strings.NewReader("the page"))
		return
	}
	response.Header().Set("Content-Type", "text/html")
	response.Header().Set("Content-Encoding", "gzip")
	writer := gzip.NewWriter(response)
	defer writer.Close()
	_, _ = io.WriteString(writer, "the page")
}

// headApp is a served app: a base path, two locales, a router mounted in a
// router, and an error page that shows the reference.
func headApp(t *testing.T, logged io.Writer) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(logged, nil))
	errorPage := func(response http.ResponseWriter, _ *http.Request,
		status int, ref string,
	) {
		response.Header().Set("X-Ref", ref)
		response.WriteHeader(status)
	}
	inner := chi.NewRouter()
	routes := action.NewRoutes(inner,
		func(*http.Request) (*rastrillo.Ctx, error) {
			return &rastrillo.Ctx{Logger: logger, ErrorPage: errorPage}, nil
		})
	routes.Route("/in", func(tags *action.Routes) {
		tags.Get("/in/{name}/files/{file}", seen)
	})
	routes.Get("/zip", zip)
	routes.Get("/old", func(visit *action.Visit) {
		visit.Redirect("/new")
	})
	routes.Get("/crash", func(*action.Visit) { panic("crash") })
	routes.Get("/fail", func(visit *action.Visit) {
		view.Fail(visit.Ctx(), visit.Response(), visit.Request(),
			"the page failed", errors.New("broken"))
	})
	router := chi.NewRouter()
	router.Mount("/team/{team}", inner)
	mux := http.NewServeMux()
	mux.Handle("/", router)
	handler, closeApp, err := rastrillo.Handler(rastrillo.Options{
		Mux: mux, Locales: []string{"en", "fr"}, Logger: logger,
		ErrorPage: errorPage,
		BasePath: basepath.Config{
			Origin: "https://example.com", Slug: "acme"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeApp() })
	return handler
}

// refs finds the references in the log.
var refs = regexp.MustCompile(` ref=(\S+)`)

// What is left of the path is what counts: the base path, the locale and
// the outer router's pattern are gone when the inner router matches.
func TestHEADInAServedAppGetsWhatGETGets(t *testing.T) {
	var logged bytes.Buffer
	app := headApp(t, &logged)
	zipped := http.Header{"Accept-Encoding": {"gzip"}}
	known := http.Header{"If-None-Match": {`"one"`}}
	for path, test := range map[string]struct {
		header http.Header
		status int
	}{
		"/in/ana/files/a.txt":        {nil, 200},
		"/in/a%2Fb/files/c%20d.txt":  {nil, 200},
		"/in/caf%C3%A9/files/%C3%A9": {nil, 200},
		"/zip":                       {nil, 200},
		"/zip?small":                 {zipped, 200},
		"/zip?known":                 {known, 304},
		"/old":                       {nil, 303},
		"/crash":                     {nil, 500},
		"/fail":                      {nil, 500},
		"/nowhere":                   {nil, 404},
	} {
		for _, prefix := range []string{"/acme", "/acme/fr"} {
			answers := map[string]http.Header{}
			for _, method := range []string{"GET", "HEAD"} {
				request := httptest.NewRequest(
					method, prefix+"/team/red"+path, nil)
				request.Host = "example.com"
				maps.Copy(request.Header, test.header)
				recorder := httptest.NewRecorder()
				logged.Reset()
				app.ServeHTTP(recorder, request)
				if recorder.Code != test.status {
					t.Errorf("%s %s%s = %d, want %d", method, prefix, path,
						recorder.Code, test.status)
				}
				header := recorder.Header().Clone()
				if test.status == 500 {
					ref := refs.FindStringSubmatch(logged.String())
					if ref == nil || ref[1] != header.Get("X-Ref") {
						t.Errorf("%s %s%s shows ref %q and logs %q", method,
							prefix, path, header.Get("X-Ref"), ref)
					}
					header.Del("X-Ref")
				}
				answers[method] = header
			}
			pattern := "/team/{team}/in/{name}/files/{file}"
			if strings.HasPrefix(path, "/in/") && !strings.Contains(
				answers["GET"].Get("X-Seen"), " | "+pattern+" | ") {
				t.Errorf("GET %s saw %q, want %s", path,
					answers["GET"].Get("X-Seen"), pattern)
			}
			if !maps.EqualFunc(answers["GET"], answers["HEAD"],
				func(get, head []string) bool {
					return strings.Join(get, ",") == strings.Join(head, ",")
				}) {
				t.Errorf("%s%s:\nGET  %v\nHEAD %v", prefix, path,
					answers["GET"], answers["HEAD"])
			}
		}
	}
}
