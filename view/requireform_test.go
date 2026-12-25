package view_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/internal/lookagain"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/rastrillo/view"
)

// whole is one form of each kind, with the field title.
var whole = map[string]string{
	latebody.Form:      "title=hello",
	latebody.Multipart: latebody.Parts("title", "hello") + latebody.PartsEnd,
}

// saved is an ordinary handler behind RequireForm, which reads its field
// and asks about no error, and the titles it was called with.
func saved(limit int64) (http.Handler, *[]string) {
	titles := &[]string{}
	return view.RequireForm(limit)(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		*titles = append(*titles, request.PostFormValue("title"))
	})), titles
}

// parsedFirst reads the form before next does, as a middleware may.
func parsedFirst(next http.Handler) http.Handler {
	return http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		_ = request.PostFormValue("title")
		next.ServeHTTP(response, request)
	})
}

func TestRequireFormRefusesAFormWhoseSessionIsNotFoundGood(t *testing.T) {
	for contentType, text := range whole {
		for _, first := range []bool{false, true} {
			store, database := latebody.Open(t)
			cookie := latebody.SignIn(t, store, "ana")
			ended := latebody.Post(t, store, cookie, contentType, text)
			refusedLate(t, store, ended, first, http.StatusForbidden)
			cookie = latebody.SignIn(t, store, "ana")
			unknown := latebody.PostUntil(cookie, contentType, text,
				func() { database.Close() })
			refusedLate(t, store, unknown, first,
				http.StatusInternalServerError)
		}
	}
}

func refusedLate(
	t *testing.T, store *sessions.Sessions, request *http.Request,
	first bool, want int,
) {
	t.Helper()
	handler, titles := saved(1 << 20)
	if first {
		handler = parsedFirst(handler)
	}
	response := httptest.NewRecorder()
	store.Require(handler).ServeHTTP(response, request)
	if response.Code != want || len(*titles) != 0 {
		t.Errorf("%s, parsed first %v: %d and handler calls %q, "+
			"want %d and none", request.Header.Get("Content-Type"), first,
			response.Code, *titles, want)
	}
}

func TestRequireFormRefusesAFormThatStalls(t *testing.T) {
	for contentType, start := range map[string]string{
		latebody.Form:      "title=hel",
		latebody.Multipart: latebody.Parts("title", "hello"),
	} {
		for _, first := range []bool{false, true} {
			handler, titles := saved(1 << 20)
			if first {
				handler = parsedFirst(handler)
			}
			status := latebody.Stall(t, handler, contentType, start)
			if status != http.StatusBadRequest || len(*titles) != 0 {
				t.Errorf("%s, parsed first %v: %d and handler calls %q, "+
					"want 400 and none", contentType, first, status, *titles)
			}
		}
	}
}

func TestRequireForm(t *testing.T) {
	const limit = 200
	fits := "title=" + strings.Repeat("a", limit-len("title="))
	parts := whole[latebody.Multipart]
	for _, row := range []struct {
		name, method, contentType, body string
		status                          int
	}{
		{"a form", "POST", latebody.Form, "title=hello", 200},
		{"a multipart form", "POST", latebody.Multipart, parts, 200},
		{"an empty field", "POST", latebody.Form, "title=", 200},
		{"no body", "POST", "", "", 200},
		{"a GET", "GET", "", "", 200},
		{"as much as fits", "POST", latebody.Form, fits, 200},
		{"a byte more", "POST", latebody.Form, fits + "a", 400},
		{"multipart that is too large", "POST", latebody.Multipart,
			parts + strings.Repeat(" ", limit), 400},
		{"a broken escape", "POST", latebody.Form, "title=%zz", 400},
		{"cut off between parts", "POST", latebody.Multipart,
			latebody.Parts("title", "hello"), 400},
		{"cut off in a part", "POST", latebody.Multipart,
			strings.TrimSuffix(latebody.Parts("title", "hello"), "o\r\n"),
			400},
		{"no boundary", "POST", "multipart/form-data", parts, 400},
		{"JSON", "POST", "application/json", `{"title":"hello"}`, 400},
		{"JSON in a DELETE", "DELETE", "application/json", `{}`, 400},
		{"a DELETE", "DELETE", "", "", 200},
		{"no type", "POST", "", "title=hello", 400},
	} {
		handler, titles := saved(limit)
		request := httptest.NewRequest(row.method, "/",
			strings.NewReader(row.body))
		request.Header.Set("Content-Type", row.contentType)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		called := len(*titles) == 1
		if response.Code != row.status || called != (row.status == 200) {
			t.Errorf("%s: %d and handler calls %q, want %d", row.name,
				response.Code, *titles, row.status)
		}
	}
}

// A file that spilled to disk would stay there: nothing removes it.
func TestRequireFormLeavesNoFile(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("TMPDIR", folder)
	upload := strings.Replace(latebody.Parts("file",
		strings.Repeat("a", 900<<10)), `"file"`, `"file"; filename="a"`, 1)
	request := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(upload+latebody.PartsEnd))
	request.Header.Set("Content-Type", latebody.Multipart)
	called := false
	handler := view.RequireForm(1 << 20)(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		called = true
		file, _, err := request.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		if text, _ := io.ReadAll(file); len(text) != 900<<10 {
			t.Errorf("the file has %d bytes", len(text))
		}
		if left, _ := os.ReadDir(folder); len(left) != 0 {
			t.Errorf("%d files on disk", len(left))
		}
	}))
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if !called {
		t.Error("the upload was refused")
	}
}

// Two watchers may be on one body, as with two stores, and either may say
// that the session has ended.
func TestRequireFormAsksEveryWatcher(t *testing.T) {
	good := func() (bool, error) { return true, nil }
	ended := func() (bool, error) { return false, nil }
	for contentType, text := range whole {
		for name, looks := range map[string][2]func() (bool, error){
			"inner": {ended, good}, "outer": {good, ended},
		} {
			request := httptest.NewRequest(http.MethodPost, "/",
				strings.NewReader(text))
			request.Header.Set("Content-Type", contentType)
			request = lookagain.Watch(request, "one", looks[0])
			request = lookagain.Watch(request, "two", looks[1])
			handler, titles := saved(1 << 20)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden || len(*titles) != 0 {
				t.Errorf("%s, %s ended: %d and handler calls %q, want 403 "+
					"and none", contentType, name, response.Code, *titles)
			}
		}
	}
}

// A handler that needs no session, as sign-in does, still gets its form.
func TestRequireFormHonoursQuiet(t *testing.T) {
	store := latebody.Store(t)
	request := latebody.Post(t, store, latebody.SignIn(t, store, "ana"),
		latebody.Form, "title=hello")
	handler, titles := saved(1 << 20)
	store.Require(http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		lookagain.Quiet(request)
		handler.ServeHTTP(response, request)
	})).ServeHTTP(httptest.NewRecorder(), request)
	if len(*titles) != 1 || (*titles)[0] != "hello" {
		t.Errorf("handler calls %q, want one with hello", *titles)
	}
}
