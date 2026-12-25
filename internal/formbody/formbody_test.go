package formbody_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/formbody"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

const limit = 1 << 20

func post(method, target, contentType, text string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(text))
	request.Header.Set("Content-Type", contentType)
	return request
}

func multipart(value string) string {
	return latebody.Parts("title", value) + latebody.PartsEnd
}

// Each of these is a whole form, however odd the way it came.
func TestAWholeFormIsRead(t *testing.T) {
	long := strings.Repeat("a", 4028)
	restored := post("POST", "/", latebody.Form, "title=hello")
	_ = restored.ParseForm()
	restored.Body = io.NopCloser(strings.NewReader("title=hello"))
	for name, row := range map[string]struct {
		request *http.Request
		title   string
	}{
		"a DELETE": {post("DELETE", "/", latebody.Multipart,
			multipart("hello")), "hello"},
		"text after the last boundary": {post("POST", "/",
			latebody.Multipart, multipart(long)+strings.Repeat(" ", 65536)),
			long},
		"a body that middleware put back": {restored, "hello"},
		"no body at all":                  {&http.Request{Method: "POST"}, ""},
	} {
		err := formbody.Read(httptest.NewRecorder(), row.request, limit)
		if got := row.request.PostFormValue("title"); err != nil ||
			got != row.title {
			t.Errorf("%s: %v with %d bytes of title, want %d", name, err,
				len(got), len(row.title))
		}
	}
}

// A broken query loses no field of the form. Read has always refused one.
func TestABrokenQueryIsNotABrokenForm(t *testing.T) {
	for contentType, text := range map[string]string{
		latebody.Form: "title=hello", latebody.Multipart: multipart("hello"),
	} {
		request := post("POST", "/?ref=%zz&page=2", contentType, text)
		err := formbody.Parse(request, limit)
		if err != nil || request.PostFormValue("title") != "hello" ||
			request.FormValue("page") != "2" {
			t.Errorf("%s: Parse = %v with the fields %v", contentType, err,
				request.Form)
		}
		request = post("POST", "/?ref=%zz", contentType, text)
		err = formbody.Read(httptest.NewRecorder(), request, limit)
		if err != formbody.ErrIncomplete {
			t.Errorf("%s: Read = %v, want it refused", contentType, err)
		}
	}
}

// net/http reads 10 MB of a form that nobody limited, and then gives up.
func TestAFormThatWasTooLargeForMiddlewareIsRefused(t *testing.T) {
	for _, length := range []int{10<<20 + 1, 11 << 20} {
		request := post("POST", "/", latebody.Form,
			"title="+strings.Repeat("a", length-len("title=")))
		_ = request.PostFormValue("title")
		err := formbody.Parse(request, limit)
		if err != formbody.ErrIncomplete {
			t.Errorf("%d bytes: Parse = %v, want ErrIncomplete", length, err)
		}
	}
}

// A client that hangs up is reported once. The body then just ends.
func TestAFormThatWasCutOffUnderMiddlewareIsRefused(t *testing.T) {
	for contentType, start := range map[string]string{
		latebody.Form: "title=hel", latebody.Multipart: "--edge\r\n",
	} {
		request := post("POST", "/", contentType, "")
		request.ContentLength = 100
		request.Body = &once{strings.NewReader(start), io.ErrUnexpectedEOF}
		_ = request.PostFormValue("title")
		err := formbody.Parse(request, limit)
		if err != formbody.ErrIncomplete {
			t.Errorf("%s: Parse = %v, want ErrIncomplete", contentType, err)
		}
	}
}

// once is a body that reports err once, and from then on that it has ended.
type once struct {
	*strings.Reader
	err error
}

func (body *once) Read(into []byte) (int, error) {
	count, err := body.Reader.Read(into)
	if err != nil {
		err, body.err = body.err, io.EOF
	}
	return count, err
}

func (*once) Close() error { return nil }

func TestARefusedFormIsRefusedAgain(t *testing.T) {
	for contentType, text := range map[string]string{
		latebody.Form:      "title=hello&note=%zz",
		latebody.Multipart: latebody.Parts("title", "hello"),
	} {
		request := post("POST", "/", contentType, text)
		for range 3 {
			err := formbody.Parse(request, limit)
			if err != formbody.ErrIncomplete {
				t.Errorf("%s: Parse = %v, want ErrIncomplete", contentType,
					err)
			}
		}
	}
}

// A route may take more than the 10 MB that net/http allows by itself.
func TestALimitAboveGosOwnIsKept(t *testing.T) {
	const large = 16 << 20
	request := post("POST", "/", latebody.Form,
		"title="+strings.Repeat("a", 11<<20))
	err := formbody.Read(httptest.NewRecorder(), request, large)
	if got := len(request.PostFormValue("title")); err != nil ||
		got != 11<<20 {
		t.Errorf("Read = %v with %d bytes of title", err, got)
	}
	request = post("POST", "/", latebody.Form,
		"title="+strings.Repeat("a", 11<<20))
	request.Body = http.MaxBytesReader(nil, request.Body, large)
	if err := formbody.Parse(request, limit); err != nil {
		t.Errorf("Parse = %v under the caller's own limit", err)
	}
}

// An action reads the body and then its fields, which is two parses.
func TestAWholeFormIsWholeAgain(t *testing.T) {
	empty := post("POST", "/", latebody.Form, "")
	empty.ContentLength, empty.Body = -1, io.NopCloser(strings.NewReader(""))
	for name, request := range map[string]*http.Request{
		"no fields, in chunks": empty,
		"a form":               post("POST", "/", latebody.Form, "title=a"),
		"a multipart form": post("POST", "/", latebody.Multipart,
			multipart("a")),
	} {
		for range 2 {
			err := formbody.Read(httptest.NewRecorder(), request, limit)
			if err != nil {
				t.Errorf("%s: Read = %v", name, err)
			}
			if err := formbody.Parse(request, limit); err != nil {
				t.Errorf("%s: Parse = %v", name, err)
			}
		}
	}
}

func TestABrokenQueryIsRefusedAgain(t *testing.T) {
	request := post("POST", "/?ref=%zz", latebody.Form, "title=hello")
	for range 2 {
		err := formbody.Read(httptest.NewRecorder(), request, limit)
		if err != formbody.ErrIncomplete {
			t.Errorf("Read = %v, want ErrIncomplete", err)
		}
	}
}

// Go puts the query before the fields of a multipart form and after those of
// a URL-encoded one, and FormValue takes the first.
func TestFormValuePrefersWhatGoPrefers(t *testing.T) {
	for contentType, text := range map[string]string{
		latebody.Form: "title=hello", latebody.Multipart: multipart("hello"),
	} {
		ours := post("POST", "/?title=query", contentType, text)
		if err := formbody.Parse(ours, limit); err != nil {
			t.Fatal(err)
		}
		gos := post("POST", "/?title=query", contentType, text)
		got, want := ours.FormValue("title"), gos.FormValue("title")
		if got != want || len(ours.Form["title"]) != 2 {
			t.Errorf("%s: %q of %q, want %q", contentType, got,
				ours.Form["title"], want)
		}
	}
}

func TestAFormGivenToMultipartReaderIsRefused(t *testing.T) {
	request := post("POST", "/", latebody.Multipart, multipart("hello"))
	if _, err := request.MultipartReader(); err != nil {
		t.Fatal(err)
	}
	if err := formbody.Parse(request, limit); err != formbody.ErrIncomplete {
		t.Errorf("Parse = %v, want ErrIncomplete", err)
	}
}

// A middleware that parses a form may close the body too.
func TestAFormWhoseBodyIsClosedIsRead(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			if err := request.ParseMultipartForm(limit); err != nil {
				t.Error(err)
			}
			request.Body.Close()
			err := formbody.Read(response, request, limit)
			if err != nil || request.PostFormValue("title") != "hello" {
				t.Errorf("%s: Read = %v with the fields %v", request.Proto,
					err, request.PostForm)
			}
		}))
		server.EnableHTTP2 = http2
		server.StartTLS()
		answer, err := server.Client().Post(server.URL, latebody.Multipart,
			strings.NewReader(multipart("hello")+strings.Repeat(" ", 8192)))
		if err != nil {
			t.Fatal(err)
		}
		if answer.Body.Close(); (answer.ProtoMajor == 2) != http2 {
			t.Errorf("came over %s", answer.Proto)
		}
		server.Close()
	}
}
