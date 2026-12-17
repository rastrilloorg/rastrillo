package ui

import (
	"context"
	"net/http"
	"strings"

	"amadan.net/rastrillo/rastrillo/basepath"
)

type originKey struct{}

// WithOrigin is middleware that records the app's public origin, such as
// https://example.com, for pages to build absolute URLs on. A
// base-path app does not need it: its origin comes from basepath. One
// trailing slash is dropped. An origin that is not a scheme and a host,
// by basepath's own rule, is recorded as none: every address built on it
// would be wrong.
func WithOrigin(origin string) func(http.Handler) http.Handler {
	origin = strings.TrimSuffix(origin, "/")
	rule := basepath.Config{Origin: origin, Slug: "app"}
	if rule.Validate() != nil {
		origin = ""
	}
	return func(next http.Handler) http.Handler {
		serve := func(writer http.ResponseWriter, req *http.Request) {
			ctx := context.WithValue(req.Context(), originKey{}, origin)
			next.ServeHTTP(writer, req.WithContext(ctx))
		}
		return http.HandlerFunc(serve)
	}
}

// OriginFrom is r's public origin, or "". A base-path request takes
// basepath's answer even when it is empty: WithOrigin's value belongs to
// the app's own host, and a spoofed Host on the direct host must not
// borrow it.
func OriginFrom(req *http.Request) string {
	if basepath.PathRouted(req) {
		return basepath.PublicOrigin(req)
	}
	origin, _ := req.Context().Value(originKey{}).(string)
	return origin
}
