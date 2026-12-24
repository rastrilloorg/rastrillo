package action_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

// An action goes by what ReadForm returns, so that is where it must learn
// that the person signed out while their form was arriving.
func TestReadFormRefusesASessionThatEndedMeanwhile(t *testing.T) {
	store := latebody.Store(t)
	multipart, boundary := multipartBody(t, map[string]string{"Name": "Ada"})
	for contentType, body := range map[string]string{
		latebody.Form: "Name=Ada",
		boundary:      multipart,
	} {
		request := latebody.Post(t, store, latebody.SignIn(t, store, "ana"),
			contentType, body)
		response := httptest.NewRecorder()
		store.Require(http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			visit := action.NewVisit(response, request, &rastrillo.Ctx{})
			_, err := visit.ReadForm(
				form.Field{Name: "Name", Kind: form.Text})
			if err == nil {
				t.Errorf("%s: read as if signed in", contentType)
				return
			}
			visit.Refused(err)
		})).ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("%s: answered %d, want 403", contentType, response.Code)
		}
	}
}
