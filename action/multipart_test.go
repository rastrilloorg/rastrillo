package action_test

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/form"
)

const (
	xyzType = "multipart/form-data; boundary=xyz"
	adaPart = "--xyz\r\nContent-Disposition: form-data; " +
		"name=\"Name\"\r\n\r\nAda\r\n"
)

// What came through may be half of what the person sent, and saving it
// would lose the rest without a word.
func TestAMultipartBodyWithNoClosingBoundaryIsABadRequest(t *testing.T) {
	want := action.BadRequest{Status: 400, Message: "Bad request."}
	for name, body := range map[string]string{
		"in a value":            adaPart[:len(adaPart)-3],
		"after a value":         adaPart,
		"in a boundary":         adaPart + "--xy",
		"in the last boundary":  adaPart + "--xyz-",
		"after a boundary":      adaPart + "--xyz\r\n",
		"in the headers":        adaPart + "--xyz\r\nContent-Dispositi",
		"between headers":       adaPart + "--xyz\r\nX-Part: 2\r\n",
		"after the headers":     adaPart + "--xyz\r\nX-Part: 2\r\n\r\n",
		"in line feeds alone":   lineFeeds(adaPart) + "--xyz\n",
		"in line feeds, a head": lineFeeds(adaPart) + "--xyz\nX-Part: 2\n",
		"in the preamble":       "see --xyz--\r\n",
		"with nothing":          "\r\n",
		"after a value with the closing line": strings.Replace(adaPart,
			"Ada", "Ada\n--xyz--\r\nmore", 1) + "--xyz\r\n",
		"after a closing line in the preamble": "see:\n --xyz--\r\n" +
			adaPart + "--xyz\r\n",
	} {
		serveAs(t, xyzType, body, func(visit *action.Visit) {
			if err := visit.ReadBody(); err != want {
				t.Errorf("cut off %s: ReadBody() = %v, want %v",
					name, err, want)
			}
		})
	}
}

func lineFeeds(body string) string {
	return strings.ReplaceAll(body, "\r\n", "\n")
}

// Each of these is a whole body that a client may send, and its form
// holds what it sent and nothing else.
func TestAWholeMultipartBodyIsRead(t *testing.T) {
	for name, body := range map[string]string{
		"as browsers do":            adaPart + "--xyz--\r\n",
		"no line break after it":    adaPart + "--xyz--",
		"spaces after it":           adaPart + "--xyz-- \t\r\n",
		"text after it":             adaPart + "--xyz--\r\nThe end.",
		"a boundary after it":       adaPart + "--xyz--\r\n--xyz\r\n",
		"text before it":            "Hello.\r\n" + adaPart + "--xyz--\r\n",
		"line feeds alone":          lineFeeds(adaPart) + "--xyz--\n",
		"line feeds, none after it": lineFeeds(adaPart) + "--xyz--",
	} {
		serveAs(t, xyzType, body, func(visit *action.Visit) {
			err := visit.ReadBody()
			request := visit.Request()
			if err != nil || request.PostForm.Get("Name") != "Ada" ||
				len(request.Form) != 1 {
				t.Errorf("%s: %v (%v), want Name alone, Ada",
					name, request.Form, err)
			}
		})
	}
}

// The part that shows whether the body was closed is ours, so it may not
// count towards the limit on theirs.
func TestAMultipartBodyAtTheLimitIsRead(t *testing.T) {
	const limit = 1 << 20
	fields := []form.Field{{Name: "Name", Kind: form.Text}}
	for _, over := range []int{0, 1} {
		body := adaPart + "--xyz--\r\n"
		body = strings.Replace(body, "Ada",
			strings.Repeat("a", limit+over-len(body)+len("Ada")), 1)
		for _, length := range []int64{int64(len(body)), -1} {
			request := httptest.NewRequest(http.MethodPost, "/",
				strings.NewReader(body))
			request.Header.Set("Content-Type", xyzType)
			request.ContentLength = length
			visit := action.NewVisit(httptest.NewRecorder(), request, nil)
			_, err := visit.ReadForm(fields...)
			if (err == nil) != (over == 0) {
				t.Errorf("%d bytes over, Content-Length %d, on %s: %v",
					over, length, runtime.Version(), err)
			}
		}
	}
}
