package rastrillo

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// crashed is what a client got from an app whose handler and error page
// both panicked, and what the app logged.
type crashed struct {
	*http.Response
	body, logged string
}

// crashTwice serves one request to an app whose handler panics and whose
// error page panics with the value given.
func crashTwice(t *testing.T, value any) (crashed, error) {
	t.Helper()
	return crashInPage(t, func(response http.ResponseWriter) {
		response.Header().Set("Content-Length", "5")
		panic(value)
	})
}

// crashInPage is crashTwice for an error page that writes first. It is
// served for real, because a panic that gets out shows only as a
// connection closed with no answer. The app is served inside the wraps.
func crashInPage(
	t *testing.T, write func(http.ResponseWriter),
	wraps ...func(http.Handler) http.Handler,
) (crashed, error) {
	t.Helper()
	var logged bytes.Buffer
	page := func(
		response http.ResponseWriter, _ *http.Request, _ int, _ string,
	) {
		write(response)
	}
	handler := recoverPanics(page,
		slog.New(slog.NewTextHandler(&logged, nil)),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("the handler")
		}))
	for _, wrap := range wraps {
		handler = wrap(handler)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Config.ErrorLog = slog.NewLogLogger(
		slog.DiscardHandler, slog.LevelError)
	server.Start()
	response, err := http.Get(server.URL)
	var body []byte
	if err == nil {
		body, err = io.ReadAll(response.Body)
		_ = response.Body.Close()
	}
	// Close waits for the handler, which logs after it has answered.
	server.Close()
	return crashed{response, string(body), logged.String()}, err
}

func TestACrashInTheErrorPageStillGetsAnAnswer(t *testing.T) {
	answer, err := crashTwice(t, "the page")
	logged := answer.logged
	if err != nil {
		t.Fatalf("no answer: %v\nthe log:\n%s", err, logged)
	}
	if answer.StatusCode != http.StatusInternalServerError ||
		answer.body != "Something went wrong.\n" {
		t.Errorf("got %d %q, want a plain 500",
			answer.StatusCode, answer.body)
	}
	lines := strings.Split(strings.TrimSpace(logged), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "the handler") ||
		!strings.Contains(lines[1], "the page") {
		t.Fatalf("want a line for each crash, got:\n%s", logged)
	}
	_, first, _ := strings.Cut(lines[0], " ref=")
	ref, _, _ := strings.Cut(first, " ")
	if len(ref) != 6 || !strings.Contains(lines[1], " ref="+ref+" ") {
		t.Errorf("the second line lacks the first's ref %q:\n%s",
			ref, logged)
	}
}

// http.ErrAbortHandler asks for the connection to be dropped, from an
// error page as from anywhere.
func TestAnErrorPageCanStillAbandonTheResponse(t *testing.T) {
	answer, err := crashTwice(t, http.ErrAbortHandler)
	if !errors.Is(err, io.EOF) {
		t.Errorf("err = %v, want the connection closed with no answer", err)
	}
	if strings.Contains(answer.logged, "error page") {
		t.Errorf("the abandoned response was logged as a crash:\n%s",
			answer.logged)
	}
}

// The error page's headers describe the body it did not send. Under its
// Content-Encoding the client cannot read the plain answer at all.
func TestThePlainAnswerDropsWhatTheErrorPageSaidOfItsBody(t *testing.T) {
	dropped := []string{"Content-Encoding", "ETag", "Cache-Control",
		"Last-Modified"}
	answer, err := crashInPage(t, func(response http.ResponseWriter) {
		for _, name := range dropped {
			response.Header().Set(name, "gzip")
		}
		response.Header().Set("X-Kept", "yes")
		panic("the page")
	})
	if err != nil || answer.body != "Something went wrong.\n" {
		t.Fatalf("the body reads %q (%v)", answer.body, err)
	}
	for _, name := range dropped {
		if value := answer.Header.Get(name); value != "" {
			t.Errorf("%s: %s is still there", name, value)
		}
	}
	if answer.Header.Get("X-Kept") != "yes" {
		t.Error("a header that does not describe the body is gone")
	}
}

// zipped compresses what an app answers, as a wrapper around
// rastrillo.Handler may.
type zipped struct {
	http.ResponseWriter
	zip *gzip.Writer
}

func (writer zipped) Write(part []byte) (int, error) {
	return writer.zip.Write(part)
}

// A wrapper that compresses goes on doing so for the plain answer, and the
// client can read that only under the wrapper's own Content-Encoding.
func TestThePlainAnswerKeepsTheEncodingOfAWrapper(t *testing.T) {
	compress := func(app http.Handler) http.Handler {
		return http.HandlerFunc(func(
			response http.ResponseWriter, request *http.Request,
		) {
			response.Header().Set("Content-Encoding", "gzip")
			zip := gzip.NewWriter(response)
			defer zip.Close()
			app.ServeHTTP(zipped{response, zip}, request)
		})
	}
	for name, change := range map[string]func(http.Header){
		"left alone": func(http.Header) {},
		"replaced": func(header http.Header) {
			header.Set("Content-Encoding", "br")
		},
		"removed": func(header http.Header) {
			header.Del("Content-Encoding")
		},
	} {
		answer, err := crashInPage(t, func(response http.ResponseWriter) {
			change(response.Header())
			panic("the page")
		}, compress)
		if err != nil || answer.body != "Something went wrong.\n" {
			t.Errorf("%s by the page: the body reads %q (%v)", name,
				answer.body, err)
		}
	}
}

// Nothing can take back what was sent: the client gets the page's status
// and the start of it, with the plain text behind it.
func TestAnErrorPageThatCrashesHalfwayKeepsItsStatus(t *testing.T) {
	answer, err := crashInPage(t,
		func(response http.ResponseWriter) {
			response.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(response, "<h1>")
			_ = http.NewResponseController(response).Flush()
			panic("the page")
		})
	if err != nil {
		t.Fatal(err)
	}
	if answer.StatusCode != http.StatusBadGateway ||
		answer.body != "<h1>Something went wrong.\n" {
		t.Errorf("got %d %q", answer.StatusCode, answer.body)
	}
	if !strings.Contains(answer.logged, "panic in the error page") {
		t.Errorf("the second crash is not in the log:\n%s", answer.logged)
	}
}
