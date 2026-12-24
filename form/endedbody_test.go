package form_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

// A handler that calls Parse alone goes by OK. Without a refusal it would
// store blanks for someone who has signed out.
func TestParseIsNotOKOnceTheSessionHasEnded(t *testing.T) {
	store := latebody.Store(t)
	request := latebody.Post(t, store, latebody.SignIn(t, store, "ana"),
		latebody.Form, "Note=hello")
	store.Require(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		parsed := form.Parse(request, form.Field{Name: "Note",
			Kind: form.Text})
		if parsed.OK() {
			t.Error("the form is OK though its session has ended")
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}
