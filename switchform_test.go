package rastrillo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// /_theme and /_locale are mounted outside Options.Wrap, so a body cap
// an app installs there never reaches them. A client that forges the
// Origin header posts a multipart file part bigger than
// ParseMultipartForm's 32 MiB memory budget, then stalls before the
// closing boundary: the part must not be spilled to a temporary file
// that stays on disk for as long as the client holds the request open.
func TestSwitchersHoldNoUploadPastTheAppsBodyCap(t *testing.T) {
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	const appCap = 1 << 20
	handler, err := buildHandler(Options{
		Mux:     http.NewServeMux(),
		Locales: []string{"en", "es"},
		Wrap: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(
				response http.ResponseWriter, request *http.Request,
			) {
				request.Body = http.MaxBytesReader(
					response, request.Body, appCap)
				next.ServeHTTP(response, request)
			})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, path := range []string{SchemeSwitchPath, LocaleSwitchPath} {
		spilled := stallUpload(t, server.URL, path, scratch, 48<<20)
		if spilled > appCap {
			t.Errorf("POST %s: a stalled upload holds a %d MiB "+
				"temporary file past the app's 1 MiB cap",
				path, spilled>>20)
		}
	}
}

// stallUpload sends size bytes of a file part to path, stops before
// the closing boundary, and reports the largest multipart temporary
// file seen in scratch until the server answers or the part is spilled.
func stallUpload(
	t *testing.T, origin, path, scratch string, size int,
) int64 {
	t.Helper()
	var head bytes.Buffer
	parts := multipart.NewWriter(&head)
	parts.WriteField("scheme", "dark")
	parts.WriteField("locale", "es")
	if _, err := parts.CreateFormFile("upload", "upload.bin"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	reader, writer := io.Pipe()
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, origin+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", parts.FormDataContentType())
	request.Header.Set("Origin", origin)
	answered := make(chan roundTrip, 1)
	go func() {
		response, err := http.DefaultTransport.RoundTrip(request)
		answered <- roundTrip{response, err}
	}()
	go func() {
		writer.Write(head.Bytes())
		chunk := bytes.Repeat([]byte("x"), 1<<20)
		for sent := 0; sent < size; sent += len(chunk) {
			if _, err := writer.Write(chunk); err != nil {
				return
			}
		}
	}()
	largest, result, done := watchSpill(
		scratch, int64(size-(1<<20)), answered)
	fmt.Fprintf(writer, "\r\n--%s--\r\n", parts.Boundary())
	writer.Close()
	if !done {
		result = <-answered // bounded by the request's context
	}
	if result.err != nil {
		t.Errorf("POST %s: %v", path, result.err)
		return largest
	}
	result.response.Body.Close()
	t.Logf("POST %s: largest temporary file %d MiB, answered %d",
		path, largest>>20, result.response.StatusCode)
	return largest
}

// roundTrip is one request's answer, taken from its channel once.
type roundTrip struct {
	response *http.Response
	err      error
}

// watchSpill polls scratch for multipart temporary files until one
// reaches limit, the request ends, or 15 seconds pass; done reports
// whether it took the request's result.
func watchSpill(
	scratch string, limit int64, answered chan roundTrip,
) (largest int64, result roundTrip, done bool) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && largest < limit {
		select {
		case result = <-answered:
			return largest, result, true
		case <-time.After(100 * time.Millisecond):
		}
		names, _ := filepath.Glob(filepath.Join(scratch, "multipart-*"))
		for _, name := range names {
			if info, err := os.Stat(name); err == nil &&
				info.Size() > largest {
				largest = info.Size()
			}
		}
	}
	return largest, roundTrip{}, false
}

// The switchers read three short fields, so they take a small
// urlencoded form and nothing else, and refuse without a cookie.
func TestSwitchersRefuseABodyTheyDoNotRead(t *testing.T) {
	handlers := map[string]http.Handler{
		SchemeSwitchPath: SchemeSwitchHandler(),
		LocaleSwitchPath: mwLocales(t).SwitchHandler(),
	}
	cases := []struct {
		name, contentType, body string
		status                  int
	}{
		{"multipart", "multipart/form-data; boundary=x",
			"--x\r\nContent-Disposition: form-data; name=\"scheme\"" +
				"\r\n\r\ndark\r\n--x--\r\n",
			http.StatusUnsupportedMediaType},
		{"no content type", "", "scheme=dark&locale=fr",
			http.StatusUnsupportedMediaType},
		{"oversized", "application/x-www-form-urlencoded",
			"scheme=dark&locale=fr&return=/" + strings.Repeat("a", 8<<10),
			http.StatusRequestEntityTooLarge},
	}
	for path, handler := range handlers {
		for _, test := range cases {
			request := httptest.NewRequest(
				http.MethodPost, path, strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			request.Header.Set("Sec-Fetch-Site", "same-origin")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Errorf("%s %s: status %d, want %d",
					path, test.name, recorder.Code, test.status)
			}
			if recorder.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s %s: a refusal set a cookie", path, test.name)
			}
		}
	}
}

// A client that sends part of an allowed-size form and stalls must not
// hold the connection and the handler past the switch's read deadline:
// Serve sets no ReadTimeout, so nothing else would end the read.
func TestSwitchersStopWaitingForAStalledForm(t *testing.T) {
	defer func(saved time.Duration) { switchFormDeadline = saved }(
		switchFormDeadline)
	switchFormDeadline = 200 * time.Millisecond
	server := httptest.NewServer(SchemeSwitchHandler())
	defer server.Close()
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	fmt.Fprintf(connection, "POST %s HTTP/1.1\r\nHost: %s\r\n"+
		"Content-Type: application/x-www-form-urlencoded\r\n"+
		"Content-Length: 100\r\nSec-Fetch-Site: same-origin\r\n\r\n"+
		"scheme=da", SchemeSwitchPath, server.Listener.Addr())
	started := time.Now()
	connection.SetReadDeadline(started.Add(5 * time.Second))
	_, err = io.ReadAll(connection)
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Errorf("a stalled form held the connection %v (read: %v)",
			elapsed.Round(time.Millisecond), err)
	}
}
