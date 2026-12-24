// Package jsonerror is the error answer a JSON client gets. Package
// view and the root package's panic recovery both write it, and view
// imports the root package, so neither can hold it for the other.
package jsonerror

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Write answers a client that asked for JSON and reports whether it
// did: {"status":404}, plus "ref" when there is one. The app's ErrorPage
// is not consulted on this path, because it renders HTML and this caller
// asked for something it can parse.
func Write(
	response http.ResponseWriter, request *http.Request,
	status int, ref string,
) bool {
	if !wanted(request) {
		return false
	}
	// The failed handler may have set the length of the body it meant to
	// send, which would cut this one short. http.Error drops it too.
	response.Header().Del("Content-Length")
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	body := struct {
		Status int    `json:"status"`
		Ref    string `json:"ref,omitempty"`
	}{status, ref}
	// An encode error here means the connection is already gone; there
	// is nothing left to say to the client about it.
	_ = json.NewEncoder(response).Encode(body)
	return true
}

// wanted reports whether the caller asked for JSON. The sniff is
// deliberately crude — a substring of Accept, not a parsed q-list —
// because fetch() and every JSON client send exactly this, and a browser
// navigation never does. A nil request wants nothing.
func wanted(request *http.Request) bool {
	return request != nil && strings.Contains(
		request.Header.Get("Accept"), "application/json")
}
