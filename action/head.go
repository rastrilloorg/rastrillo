package action

import (
	"cmp"
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"
)

// answerHead has the table's router answer HEAD where only a page's GET
// route is. It is middleware, because chi's hook for a 405 runs after the
// middleware, which would then run again, and takes the Allow header off
// other 405s. Only the root has it: a Route sees less of the path, and
// could choose a page of its own where GET goes elsewhere.
//
// chi panics on middleware for a router that has built its handler, which
// the first route does, or With. An app that started that way before has
// to go on starting, so there HEAD stays a 405.
func (routes *Routes) answerHead() {
	if !takesMiddleware(routes.router) {
		return
	}
	routes.router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			if request.Method == http.MethodHead {
				routes.routeToPage(request)
			}
			next.ServeHTTP(response, request)
		})
	})
}

// takesMiddleware reads the field that chi's own panic goes by, because
// chi has no question for it. If chi renames it, HEAD gets a 405 and the
// tests say so.
func takesMiddleware(router chi.Router) bool {
	mux, ok := router.(*chi.Mux)
	if !ok {
		return false
	}
	built := reflect.ValueOf(mux).Elem().FieldByName("handler")
	return built.IsValid() && built.IsNil()
}

// routeToPage has chi look for a GET route next, here and in the routers
// mounted below, if there is none for HEAD and GET would reach a page. The
// request itself stays a HEAD. A method that middleware chose is kept; HEAD
// is there already when this router is mounted in another.
func (routes *Routes) routeToPage(request *http.Request) {
	reached := chi.RouteContext(request.Context())
	if cmp.Or(reached.RouteMethod, http.MethodHead) != http.MethodHead {
		return
	}
	path := cmp.Or(
		reached.RoutePath, request.URL.RawPath, request.URL.Path, "/")
	toPage := func(method string) (found, page bool) {
		pattern := routes.router.Find(chi.NewRouteContext(), method, path)
		return pattern != "", routes.pages[routeKey(method, pattern)]
	}
	if found, mount := toPage(http.MethodHead); found && !mount {
		return
	}
	if _, page := toPage(http.MethodGet); page {
		reached.RouteMethod = http.MethodGet
	}
}

// notePrefix is for a Route at prefix, once chi has it. chi's mount takes
// every method at the bare prefix, with a slash and without, from routes
// made earlier too. So chi reports a HEAD route there when the app has none.
//
// A router further out can have a handler at the bare prefix as well, and
// this table cannot tell which one chi picks. HEAD is then sent to GET only
// if both are pages.
func (routes *Routes) notePrefix(prefix string) {
	if prefix == "" {
		return
	}
	head, get := routeKey("HEAD", prefix), routeKey("GET", prefix)
	_, index := routes.registered[head+"/"]
	_, below := routes.registered[head+"/*"]
	_, outer := routes.registered[head]
	routes.pages[head+"/"] = !index && !below
	routes.pages[head] = !index && !below && !outer
	_, outer = routes.registered[get]
	routes.pages[get] = routes.pages[get+"/"] && (!outer || routes.pages[get])
}
