package action_test

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/action"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// showPage answers with a status and headers of its own, so that a test
// can tell its answer to HEAD from the server's.
func showPage(visit *action.Visit) {
	visit.Response().Header().Set("X-Page", "shown")
	visit.Response().WriteHeader(http.StatusTeapot)
	_, _ = io.WriteString(visit.Response(), "the page")
}

// own is a handler of the app's.
func own(response http.ResponseWriter, _ *http.Request) {
	response.Header().Set("X-Page", "own")
}

// ask sends a request to a real server, because net/http is what leaves
// the body out of an answer to HEAD.
func ask(
	t *testing.T, router http.Handler, method, path string,
) (*http.Response, string) {
	t.Helper()
	server := httptest.NewServer(router)
	defer server.Close()
	request, err := http.NewRequest(method, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

func TestAGetRouteAnswersHEADAsItAnswersGET(t *testing.T) {
	router := chi.NewRouter()
	routes := action.NewRoutes(router, emptyCtx)
	routes.Get("/notes", showPage)
	routes.Route("/admin", func(admin *action.Routes) {
		admin.Get("/admin", showPage)
		admin.Group(func(group *action.Routes) {
			group.Get("/admin/tags/{id}", showPage)
		})
	})
	for _, path := range []string{"/notes", "/admin", "/admin/tags/7"} {
		get, page := ask(t, router, http.MethodGet, path)
		head, body := ask(t, router, http.MethodHead, path)
		if page != "the page" || body != "" {
			t.Errorf("%s: GET sent %q and HEAD %q, want the page and "+
				"nothing", path, page, body)
		}
		if head.StatusCode != get.StatusCode ||
			head.Header.Get("X-Page") != "shown" ||
			head.ContentLength != get.ContentLength {
			t.Errorf("%s: HEAD = %d %v, want GET's %d %v", path,
				head.StatusCode, head.Header, get.StatusCode, get.Header)
		}
	}
	if listed := len(routes.List()); listed != 3 {
		t.Errorf("List has %d routes, want the 3 that were written", listed)
	}
}

// headCase is what a HEAD gets for path: "shown" from a page, "own" from a
// handler of the app's own, or nothing, which is chi's 405.
type headCase struct {
	register func(router chi.Router, routes *action.Routes)
	path     string
	want     string
}

// headCases are where the routes of Get meet others.
var headCases = map[string]headCase{
	"a HEAD route before the page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("HEAD", "/tags/{name}", http.HandlerFunc(own), "own")
			routes.Get("/tags/{id}", showPage)
		}, "/tags/7", "own"},
	"a HEAD route after the page, in a group": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/tags/{id}", showPage)
			routes.Group(func(group *action.Routes) {
				group.Handle("HEAD", "/tags/{name}",
					http.HandlerFunc(own), "own")
			})
		}, "/tags/7", "own"},
	"a HEAD route with a longer parameter": {
		func(router chi.Router, routes *action.Routes) {
			router.Head("/files/{file_id}_preview", own)
			routes.Get("/files/{id}_preview", showPage)
		}, "/files/7_preview", "own"},
	"a HEAD route for many paths": {
		func(router chi.Router, routes *action.Routes) {
			routes.Get("/tags", showPage)
			router.Head("/*", own)
		}, "/tags", "own"},
	"a route for every method": {
		func(router chi.Router, routes *action.Routes) {
			router.HandleFunc("/tags/{id}", own)
			routes.Get("/tags/{name}/all", showPage)
		}, "/tags/7", "own"},
	"a HEAD route in a Route before the page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", reportHead)
			routes.Get("/admin/report", showPage)
		}, "/admin/report", "own"},
	"a HEAD route in a Route after the page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/admin/report", showPage)
			routes.Route("/admin", reportHead)
		}, "/admin/report", "own"},
	"a HEAD route on a mounted router": {
		func(_ chi.Router, routes *action.Routes) {
			mounted := chi.NewRouter()
			mounted.Head("/report", own)
			routes.Get("/admin/report", showPage)
			routes.Mount("/admin", mounted, "admin")
		}, "/admin/report", "own"},
	"a page beside a Route that lacks it": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/admin/list", showPage)
			routes.Route("/admin", reportHead)
		}, "/admin/list", "shown"},
	"a more exact GET of the app's own": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/{slug}", showPage)
			routes.Handle("GET", "/live", http.HandlerFunc(own), "live")
		}, "/live", ""},
	"the page beside that GET": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/{slug}", showPage)
			routes.Handle("GET", "/live", http.HandlerFunc(own), "live")
		}, "/about", "shown"},
	"a more exact GET on a mounted router": {
		func(_ chi.Router, routes *action.Routes) {
			mounted := chi.NewRouter()
			mounted.Get("/live", own)
			routes.Get("/*", showPage)
			routes.Mount("/admin", mounted, "admin")
		}, "/admin/live", ""},
	"a POST": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Post("/tags", showPage)
		}, "/tags", ""},
}

func reportHead(admin *action.Routes) {
	admin.Handle("HEAD", "/admin/report", http.HandlerFunc(own), "own")
}

// indexCases are about a path that chi has two routes for: a Route's own
// prefix, where its mount takes every method.
var indexCases = map[string]headCase{
	"a page at a Route's own prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminPage)
		}, "/admin", "shown"},
	"the same with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminPage)
		}, "/admin/", "shown"},
	"a page at a nested Route's own prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/team/{team}", func(team *action.Routes) {
				team.Route("/team/{team}/tags/", func(tags *action.Routes) {
					tags.Get("/team/{team}/tags", showPage)
				})
			})
		}, "/team/red/tags", "shown"},
	"a HEAD route at a Route's own prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", func(admin *action.Routes) {
				adminPage(admin)
				admin.Handle("HEAD", "/admin", http.HandlerFunc(own), "own")
			})
		}, "/admin", "own"},
	"a HEAD route on the parent, at a Route's own prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminPage)
			routes.Handle("HEAD", "/admin", http.HandlerFunc(own), "own")
		}, "/admin", "own"},
	"a page on the parent, at a Route's own prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", reportHead)
			routes.Get("/admin", showPage)
		}, "/admin", "shown"},
	"a GET of the app's own on the parent, over the Route's page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminPage)
			routes.Handle("GET", "/admin", http.HandlerFunc(own), "live")
		}, "/admin", ""},
	"a GET of the app's own in a Route, over the parent's page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Get("/admin", showPage)
			routes.Route("/admin", func(admin *action.Routes) {
				admin.Handle("GET", "/admin", http.HandlerFunc(own), "live")
			})
		}, "/admin", ""},
}

func adminPage(admin *action.Routes) {
	admin.Get("/admin", showPage)
}

// overlapCases have a page in a Route, and on its parent a more exact GET
// that is no page. The Route must not find its own page for a HEAD.
var overlapCases = map[string]headCase{
	"a page in a Route before a more exact GET": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminSlug)
			routes.Handle("GET", "/admin/live",
				http.HandlerFunc(own), "live")
		}, "/admin/live", ""},
	"a page in a Route after a more exact GET": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("GET", "/admin/live",
				http.HandlerFunc(own), "live")
			routes.Route("/admin", adminSlug)
		}, "/admin/live", ""},
	"the page beside a more exact GET": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", adminSlug)
			routes.Handle("GET", "/admin/live",
				http.HandlerFunc(own), "live")
		}, "/admin/about", "shown"},
	"a page in two Routes with a more exact GET outside both": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", teamSlug)
			routes.Handle("GET", "/admin/red/live",
				http.HandlerFunc(own), "live")
		}, "/admin/red/live", ""},
	"a page in two Routes after a more exact GET outside both": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("GET", "/admin/red/live",
				http.HandlerFunc(own), "live")
			routes.Route("/admin", teamSlug)
		}, "/admin/red/live", ""},
	"the page in two Routes": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", teamSlug)
			routes.Handle("GET", "/admin/red/live",
				http.HandlerFunc(own), "live")
		}, "/admin/red/about", "shown"},
}

func adminSlug(admin *action.Routes) {
	admin.Get("/admin/{slug}", showPage)
}

func teamSlug(admin *action.Routes) {
	admin.Route("/admin/{team}", func(team *action.Routes) {
		team.Get("/admin/{team}/{slug}", showPage)
	})
}

// nestedCases have a Route in a Route, and on the table's root a handler
// at the inner prefix. chi keeps both, because they are on two routers.
var nestedCases = map[string]headCase{
	"a GET of the app's own before a nested page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("GET", "/admin/live", http.HandlerFunc(own), "live")
			routes.Route("/admin", liveIndex)
		}, "/admin/live", ""},
	"a GET of the app's own before a nested page, with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("GET", "/admin/live", http.HandlerFunc(own), "live")
			routes.Route("/admin", liveIndex)
		}, "/admin/live/", "shown"},
	"a GET of the app's own after a nested page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", liveIndex)
			routes.Handle("GET", "/admin/live", http.HandlerFunc(own), "live")
		}, "/admin/live", ""},
	"a GET of the app's own after a nested page, with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", liveIndex)
			routes.Handle("GET", "/admin/live", http.HandlerFunc(own), "live")
		}, "/admin/live/", "shown"},
	"a HEAD route before a nested page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("HEAD", "/admin/live", http.HandlerFunc(own), "own")
			routes.Route("/admin", liveIndex)
		}, "/admin/live", "own"},
	"a HEAD route before a nested page, with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Handle("HEAD", "/admin/live", http.HandlerFunc(own), "own")
			routes.Route("/admin", liveIndex)
		}, "/admin/live/", "shown"},
	"a HEAD route after a nested page": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", liveIndex)
			routes.Handle("HEAD", "/admin/live", http.HandlerFunc(own), "own")
		}, "/admin/live", "own"},
	"a HEAD route after a nested page, with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/admin", liveIndex)
			routes.Handle("HEAD", "/admin/live", http.HandlerFunc(own), "own")
		}, "/admin/live/", "shown"},
	"a HEAD route for all of a Route, at its prefix": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/docs", docsHead)
		}, "/docs", "own"},
	"a HEAD route for all of a Route, at its prefix with a slash": {
		func(_ chi.Router, routes *action.Routes) {
			routes.Route("/docs", docsHead)
		}, "/docs/", "own"},
}

func liveIndex(admin *action.Routes) {
	admin.Route("/admin/live", func(live *action.Routes) {
		live.Get("/admin/live", showPage)
	})
}

func docsHead(docs *action.Routes) {
	docs.Get("/docs", showPage)
	docs.Handle("HEAD", "/docs/*", http.HandlerFunc(own), "own")
}

// Only the app knows why it wrote a HEAD route, or a GET that is no page:
// HEAD on a stream could hold a connection with nothing to send.
func TestHEADReachesOnlyAPageOfGetWithNoHEADRoute(t *testing.T) {
	cases := maps.Clone(headCases)
	maps.Copy(cases, indexCases)
	maps.Copy(cases, overlapCases)
	maps.Copy(cases, nestedCases)
	for name, test := range cases {
		router := chi.NewRouter()
		test.register(router, action.NewRoutes(router, emptyCtx))
		outer := chi.NewRouter()
		outer.Mount("/app", router)
		for prefix, handler := range map[string]http.Handler{
			"": router, "/app": outer,
		} {
			head, _ := ask(t, handler, "HEAD", prefix+test.path)
			refused := head.StatusCode == http.StatusMethodNotAllowed
			if got := head.Header.Get("X-Page"); got != test.want ||
				refused != (test.want == "") {
				t.Errorf("%s: HEAD %s = %d, X-Page %q, want %q", name,
					prefix+test.path, head.StatusCode, got, test.want)
			}
		}
	}
}

// chi's GetHead sends every HEAD to GET. An app that uses it must keep
// that, a live stream included.
func TestGetHeadStillAnswersForEveryRoute(t *testing.T) {
	router := chi.NewRouter()
	router.Use(middleware.GetHead)
	routes := action.NewRoutes(router, emptyCtx)
	routes.Get("/{slug}", showPage)
	routes.Handle("GET", "/live", http.HandlerFunc(own), "live")
	for path, want := range map[string]string{
		"/about": "shown", "/live": "own",
	} {
		head, _ := ask(t, router, "HEAD", path)
		if got := head.Header.Get("X-Page"); got != want {
			t.Errorf("HEAD %s = %d, X-Page %q, want %q", path,
				head.StatusCode, got, want)
		}
	}
}

// noting is middleware that notes its name and the method it saw.
func noting(ran *[]string, name string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			*ran = append(*ran, name+" "+request.Method)
			next.ServeHTTP(response, request)
		})
	}
}

// A second run would check a sign-in twice, or take a flash from the page.
// The csrf check and a request log go by the method, so it stays a HEAD.
func TestHEADRunsEachMiddlewareOnceAndInOrder(t *testing.T) {
	var ran []string
	router := chi.NewRouter()
	router.Use(noting(&ran, "before"))
	routes := action.NewRoutes(router, emptyCtx)
	router.Use(noting(&ran, "after"))
	routes.Guard("all", noting(&ran, "all"))
	routes.Route("/admin", func(admin *action.Routes) {
		admin.Guard("admin", noting(&ran, "admin"))
		admin.Group(func(group *action.Routes) {
			group.Guard("group", noting(&ran, "group"))
			group.Get("/admin/tags", func(visit *action.Visit) {
				ran = append(ran, "page "+visit.Request().Method)
			})
		})
	})
	for _, method := range []string{"GET", "HEAD"} {
		ran = nil
		ask(t, router, method, "/admin/tags")
		got := strings.ReplaceAll(strings.Join(ran, ", "), " "+method, "")
		if got != "before, after, all, admin, group, page" {
			t.Errorf("%s ran %q", method, ran)
		}
	}
}

// Each table answers for its own pages, and only one that is made before the
// router has a route can.
func TestTwoTablesOnOneRouterAnswerForTheirOwnPages(t *testing.T) {
	for _, late := range []bool{false, true} {
		var ran []string
		note := func(visit *action.Visit) {
			ran = append(ran, visit.Request().URL.Path)
		}
		router := chi.NewRouter()
		first := action.NewRoutes(router, emptyCtx)
		second := first
		if !late {
			second = action.NewRoutes(router, emptyCtx)
		}
		first.Get("/first", note)
		if late {
			second = action.NewRoutes(router, emptyCtx)
		}
		second.Get("/second", note)
		second.Handle("GET", "/live", http.HandlerFunc(own), "live")
		wanted := map[string]int{"/first": 200, "/second": 200, "/live": 405}
		if late {
			wanted["/second"] = 405
		}
		for path, want := range wanted {
			ran = nil
			head, _ := ask(t, router, "HEAD", path)
			once := want != 200 || slices.Equal(ran, []string{path})
			if head.StatusCode != want || !once {
				t.Errorf("late %v: HEAD %s = %d, ran %q, want %d", late,
					path, head.StatusCode, ran, want)
			}
		}
	}
}

// Another method's 405 keeps chi's Allow header, and an app's own 405
// still reaches a Route that was mounted before it was set.
func TestOtherRefusalsStayAsTheyWere(t *testing.T) {
	router := chi.NewRouter()
	routes := action.NewRoutes(router, emptyCtx)
	routes.Route("/admin", func(admin *action.Routes) {
		admin.Get("/admin/tags", showPage)
	})
	refused, _ := ask(t, router, "POST", "/admin/tags")
	if refused.StatusCode != http.StatusMethodNotAllowed ||
		!slices.Equal(refused.Header.Values("Allow"), []string{"GET"}) {
		t.Errorf("POST = %d, Allow %q, want 405 and GET",
			refused.StatusCode, refused.Header.Values("Allow"))
	}
	router.MethodNotAllowed(own)
	refused, _ = ask(t, router, "POST", "/admin/tags")
	if refused.Header.Get("X-Page") != "own" {
		t.Errorf("POST = %d, want the app's own answer", refused.StatusCode)
	}
}

// chi panics on middleware for a router that has built its handler. An app
// that makes its table then has to go on starting, with HEAD as it was.
func TestATableMadeLateStillStarts(t *testing.T) {
	for name, prepare := range map[string]func(chi.Router) chi.Router{
		"after a route": func(router chi.Router) chi.Router {
			router.Get("/first", own)
			return router
		},
		"after With": func(router chi.Router) chi.Router {
			router.With(middleware.NoCache)
			return router
		},
		"on what With returned": func(router chi.Router) chi.Router {
			return router.With(middleware.NoCache)
		},
		"in a Group": func(router chi.Router) chi.Router {
			return router.Group(nil)
		},
	} {
		router := chi.NewRouter()
		routes := action.NewRoutes(prepare(router), emptyCtx)
		var ran []string
		if name == "in a Group" {
			routes.Guard("group", noting(&ran, "group"))
		}
		routes.Get("/notes", showPage)
		for _, want := range []struct {
			method, path string
			status       int
		}{
			{"GET", "/notes", http.StatusTeapot},
			{"HEAD", "/notes", http.StatusMethodNotAllowed},
		} {
			ran = nil
			answer, _ := ask(t, router, want.method, want.path)
			if answer.StatusCode != want.status || len(ran) > 1 {
				t.Errorf("%s: %s %s = %d, want %d; ran %q", name,
					want.method, want.path, answer.StatusCode,
					want.status, ran)
			}
		}
	}
}

// Every request passes the check for HEAD, so for the others it has to
// cost nothing.
func TestAGETAllocatesNoMoreThanWithoutATable(t *testing.T) {
	allocations := func(router chi.Router) float64 {
		router.Get("/notes/{id}", func(http.ResponseWriter,
			*http.Request) {
		})
		request := httptest.NewRequest("GET", "/notes/7", nil)
		recorder := httptest.NewRecorder()
		return testing.AllocsPerRun(1000, func() {
			router.ServeHTTP(recorder, request)
		})
	}
	bare, tabled := chi.NewRouter(), chi.NewRouter()
	action.NewRoutes(tabled, emptyCtx)
	if got, want := allocations(tabled), allocations(bare); got > want {
		t.Errorf("%v allocations for a GET, want chi's own %v", got, want)
	}
}

// paritytest walks chi for routes that the app did not put in its table,
// so HEAD must not show there, and an app's own HEAD route must.
func TestAnsweringHEADAddsNoRoute(t *testing.T) {
	router := chi.NewRouter()
	routes := action.NewRoutes(router, emptyCtx)
	routes.Route("/admin", func(admin *action.Routes) {
		admin.Get("/admin/tags", showPage)
	})
	router.Head("/own", own)
	var walked []string
	err := chi.Walk(router, func(method, path string, _ http.Handler,
		_ ...func(http.Handler) http.Handler,
	) error {
		walked = append(walked, method+" "+path)
		return nil
	})
	slices.Sort(walked)
	want := []string{"GET /admin/tags", "HEAD /own"}
	if err != nil || !slices.Equal(walked, want) {
		t.Errorf("chi has %q (%v), want %q", walked, err, want)
	}
}

// chi builds a group's guards around the handler at registration, and one
// written for functions may assert that it wraps an http.HandlerFunc.
func TestAGuardWrapsAnHTTPHandlerFunc(t *testing.T) {
	routes := action.NewRoutes(chi.NewRouter(), emptyCtx)
	for name, register := range map[string]func(*action.Routes){
		"GET":  func(group *action.Routes) { group.Get("/a", showPage) },
		"POST": func(group *action.Routes) { group.Post("/a", showPage) },
	} {
		routes.Group(func(group *action.Routes) {
			group.Guard("asserts", func(next http.Handler) http.Handler {
				if _, ok := next.(http.HandlerFunc); !ok {
					t.Errorf("a guard on %s wraps a %T", name, next)
				}
				return next
			})
			register(group)
		})
	}
}

// Middleware before NewRoutes that changes the path is seen by the look
// for a page, as it is by chi. A method that it chose is kept.
func TestHEADFollowsMiddlewareBeforeNewRoutes(t *testing.T) {
	router := chi.NewRouter()
	router.Use(middleware.StripSlashes)
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			if chosen := request.Header.Get("X-Route-As"); chosen != "" {
				chi.RouteContext(request.Context()).RouteMethod = chosen
			}
			next.ServeHTTP(response, request)
		})
	})
	routes := action.NewRoutes(router, emptyCtx)
	routes.Get("/*", showPage)
	routes.Get("/notes", showPage)
	routes.Post("/notes", func(visit *action.Visit) {
		own(visit.Response(), visit.Request())
	})
	routes.Handle("GET", "/live", http.HandlerFunc(own), "live")
	routes.Handle("HEAD", "/watched", http.HandlerFunc(own), "own")
	routes.Handle("GET", "/watched", http.HandlerFunc(own), "live")
	for _, test := range []struct{ path, routeAs, want string }{
		{"/notes/", "", "shown"},
		{"/live/", "", ""},
		{"/watched/", "", "own"},
		{"/notes", "POST", "own"},
	} {
		request := httptest.NewRequest("HEAD", test.path, nil)
		request.Header.Set("X-Route-As", test.routeAs)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if got := recorder.Header().Get("X-Page"); got != test.want {
			t.Errorf("HEAD %s routed as %q = %d, X-Page %q, want %q",
				test.path, test.routeAs, recorder.Code, got, test.want)
		}
	}
}
