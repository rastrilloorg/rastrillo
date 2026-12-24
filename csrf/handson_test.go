package csrf_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/csrf"
)

const formType = "application/x-www-form-urlencoded"

// The server deletes an upload's temporary files, and logging reads the
// matched route and the form, through the request they handed in. A copy
// that kept these would leave the files on disk and the log empty.
func TestProtectHandsBackWhatTheHandlersFoundOut(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /notes/{id}",
		func(_ http.ResponseWriter, request *http.Request) {
			_ = request.ParseMultipartForm(1 << 20)
			panic(http.ErrAbortHandler)
		})
	for contentType, body := range map[string]string{
		formType: "title=First",
		"multipart/form-data; boundary=cut": "--cut\r\n" +
			"Content-Disposition: form-data; name=title\r\n\r\n" +
			"First\r\n--cut--\r\n",
	} {
		request := httptest.NewRequest("POST", "https://a.test/notes/1",
			strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Origin", "https://a.test")
		func() {
			defer func() { _ = recover() }()
			csrf.Protect("https://a.test")(mux).
				ServeHTTP(httptest.NewRecorder(), request)
		}()
		if request.Pattern != "POST /notes/{id}" ||
			request.PostForm.Get("title") != "First" ||
			request.Form.Get("title") != "First" {
			t.Errorf("%s: outside Protect: pattern %q, form %v; want both "+
				"as the handlers had them",
				contentType, request.Pattern, request.PostForm)
		}
		if (request.MultipartForm != nil) != (contentType != formType) {
			t.Errorf("%s: outside Protect: multipart form %v",
				contentType, request.MultipartForm)
		}
	}
}

// Middleware outside Protect may read its own request while the handlers
// run, to log a slow one, say. Run with -race, this fails if Protect
// writes to that request meanwhile.
func TestProtectLeavesTheCallersRequestAlone(t *testing.T) {
	request := httptest.NewRequest("GET", "https://a.test/", nil)
	before := request.Context()
	read := make(chan struct{})
	go func() {
		defer close(read)
		for range 1000 {
			_ = request.Context()
			_ = request.Method + request.URL.Path
		}
	}()
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-read
	})
	csrf.Protect("https://a.test")(next).
		ServeHTTP(httptest.NewRecorder(), request)
	if request.Context() != before {
		t.Error("the caller's request has a new context")
	}
}
