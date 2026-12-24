package view_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/view"
)

func read(t *testing.T, request *http.Request) (int, string) {
	t.Helper()
	response := httptest.NewRecorder()
	if view.ReadForm(response, request) {
		return http.StatusOK, request.PostForm.Get("title")
	}
	return response.Code, strings.TrimSpace(response.Body.String())
}

func TestReadForm(t *testing.T) {
	for _, row := range []struct {
		name, body string
		status     int
		says       string
	}{
		{"a form", "title=hello", http.StatusOK, "hello"},
		{"a broken body", "title=%zz", http.StatusBadRequest,
			"Bad request."},
		{"over 1 MiB", "title=" + strings.Repeat("a", 1<<20),
			http.StatusBadRequest, "Bad request."},
	} {
		request := httptest.NewRequest(http.MethodPost, latebody.Origin+"/",
			strings.NewReader(row.body))
		request.Header.Set("Content-Type", latebody.Form)
		if status, says := read(t, request); status != row.status ||
			says != row.says {
			t.Errorf("%s: %d %q, want %d %q", row.name, status, says,
				row.status, row.says)
		}
	}
}

func TestReadFormRefusesASessionThatEndedMeanwhile(t *testing.T) {
	store := latebody.Store(t)
	request := latebody.Post(t, store, latebody.SignIn(t, store, "ana"),
		latebody.Form, "title=hello")
	store.Require(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		_ = request.PostFormValue("title") // as a middleware may
		status, says := read(t, request)
		if status != http.StatusForbidden || says != "signed out" {
			t.Errorf(`%d %q, want 403 "signed out"`, status, says)
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}
