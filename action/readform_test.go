package action_test

import (
	"bytes"
	"go/version"
	"mime/multipart"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

// multipartBody encodes fields as a browser's multipart/form-data post
// would, and returns it with the Content-Type that names its boundary.
func multipartBody(t *testing.T, fields map[string]string) (string, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.String(), writer.FormDataContentType()
}

func TestAMultipartFormsFieldsReachReadForm(t *testing.T) {
	body, contentType := multipartBody(t, map[string]string{"Name": "Ada"})
	fields := []form.Field{{Name: "Name", Kind: form.Text, Required: true}}
	serveAs(t, contentType, body, func(visit *action.Visit) {
		parsed, err := visit.ReadForm(fields...)
		if err != nil || parsed.String("Name") != "Ada" {
			t.Errorf("ReadForm() = %v, %v, want Ada, nil", parsed, err)
		}
	})
}

func TestAMalformedMultipartBodyIsABadRequest(t *testing.T) {
	want := action.BadRequest{Status: 400, Message: "Bad request."}
	cases := map[string]struct{ contentType, body string }{
		"garbage under a boundary": {
			"multipart/form-data; boundary=xyz", "not a multipart body",
		},
		"no boundary": {"multipart/form-data", "--xyz--\r\n"},
		"cut off mid-part": {
			"multipart/form-data; boundary=xyz",
			"--xyz\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nb",
		},
		"one stray byte": {"multipart/form-data; boundary=xyz", "x"},
		"a dotted capital I in the type": {
			"mult\u0130part/form-data; boundary=xyz", "x",
		},
		"two boundaries": {
			"multipart/form-data; boundary=xyz; boundary=abc",
			"--xyz\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nb" +
				"\r\n--xyz--\r\n",
		},
	}
	for name, scenario := range cases {
		serveAs(t, scenario.contentType, scenario.body,
			func(visit *action.Visit) {
				if err := visit.ReadBody(); err != want {
					t.Errorf("%s: ReadBody() = %v, want %v",
						name, err, want)
				}
			})
	}
}

// A parameter the form does not use may repeat: from Go 1.27.5 the body
// parses with all its fields, multipart too, so ReadBody must not refuse
// it itself. Older releases refuse it, so there it skips (the mirror runs
// the go directive's 1.27.0).
func TestTwoCharsetsKeepAFormsFields(t *testing.T) {
	multipart, multipartType := multipartBody(t, map[string]string{
		"Name": "Ada",
	})
	cases := map[string][2]string{
		"urlencoded": {"application/x-www-form-urlencoded", "Name=Ada"},
		"multipart":  {multipartType, multipart},
	}
	fields := []form.Field{{Name: "Name", Kind: form.Text, Required: true}}
	if version.Compare(runtime.Version(), "go1.27.5") < 0 {
		t.Skipf("%s refuses a repeated parameter", runtime.Version())
	}
	for name, scenario := range cases {
		contentType := scenario[0] + "; charset=a; charset=b"
		t.Run(name, func(t *testing.T) {
			serveAs(t, contentType, scenario[1], func(visit *action.Visit) {
				parsed, err := visit.ReadForm(fields...)
				if err != nil || parsed.String("Name") != "Ada" {
					t.Errorf("ReadForm() = %v, %v, want Ada, nil",
						parsed, err)
				}
			})
		})
	}
}

func TestAnOversizedMultipartBodyIsABadRequest(t *testing.T) {
	want := action.BadRequest{Status: 400, Message: "Bad request."}
	body, contentType := multipartBody(t, map[string]string{
		"Name": strings.Repeat("a", 1<<20+1),
	})
	serveAs(t, contentType, body, func(visit *action.Visit) {
		parsed, err := visit.ReadForm(form.Field{Name: "Name"})
		if err != want || parsed != nil {
			t.Errorf("ReadForm() = %v, %v, want nil, %v", parsed, err, want)
		}
	})
}

// A body that is not multipart keeps the answer it had before multipart
// was read: no fields, no refusal.
func TestRequestsWithNoMultipartBodyAreNotRefused(t *testing.T) {
	cases := map[string]struct{ method, contentType, body string }{
		"GET with no body": {http.MethodGet, "", ""},
		"GET naming multipart, no body": {
			http.MethodGet, "multipart/form-data; boundary=xyz", "",
		},
		"POST with no fields": {http.MethodPost, "", ""},
		"POST of plain text":  {http.MethodPost, "text/plain", "hello"},
		"POST naming multipart, no body": {
			http.MethodPost, "multipart/form-data; boundary=xyz", "",
		},
	}
	for name, scenario := range cases {
		serveAt(t, scenario.method, "/things/1", scenario.contentType,
			scenario.body, func(visit *action.Visit) {
				if err := visit.ReadBody(); err != nil {
					t.Errorf("%s: ReadBody() = %v, want nil", name, err)
				}
			})
	}
}

// A middleware that reads the form first drops the error that says it broke
// off, and the parse it leaves behind looks like a whole form with blanks.
func TestAFormThatBrokeOffUnderMiddlewareIsRefused(t *testing.T) {
	want := action.BadRequest{Status: 400, Message: "Bad request."}
	for contentType, start := range map[string]string{
		latebody.Form: "Name=Ad",
		latebody.Multipart: latebody.Parts("Name", "Ada") +
			latebody.PartsEnd,
	} {
		latebody.Stall(t, http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			_ = request.PostFormValue("Name")
			visit := action.NewVisit(response, request, nil)
			if err := visit.ReadBody(); err != want {
				t.Errorf("%s: ReadBody = %v, want %v", contentType, err, want)
			}
		}), contentType, start)
	}
}
