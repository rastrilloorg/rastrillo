package connlimit_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/live"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
)

// serveApp runs rastrillo.Serve on a unix socket until it answers, and
// returns a client for it and the channel its result arrives on.
func serveApp(
	t *testing.T, opts rastrillo.Options,
) (*http.Client, <-chan error) {
	t.Helper()
	// Not t.TempDir: its long names can pass the limit on a socket path.
	directory, err := os.MkdirTemp("", "app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	opts.Socket = filepath.Join(directory, "sock")
	opts.Logger = slog.New(slog.DiscardHandler)
	served := make(chan error, 1)
	go func() { served <- rastrillo.Serve(opts) }()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(
			ctx context.Context, _, _ string,
		) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", opts.Socket)
		},
	}}
	for deadline := time.Now().Add(10 * time.Second); ; {
		response, err := client.Get("http://app/healthz")
		if err == nil {
			response.Body.Close()
			return client, served
		}
		if time.Now().After(deadline) {
			t.Fatalf("Serve never answered: %v", err)
		}
		select {
		case err := <-served:
			t.Fatalf("Serve returned before it answered: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// worker is an app whose /work answers only when it is released.
type worker struct {
	mux     *http.ServeMux
	started chan struct{}
	release chan struct{}
}

func newWorker() worker {
	app := worker{
		http.NewServeMux(), make(chan struct{}, 8), make(chan struct{})}
	app.mux.HandleFunc("/work", func(
		response http.ResponseWriter, _ *http.Request,
	) {
		app.started <- struct{}{}
		<-app.release
		io.WriteString(response, "done")
	})
	app.mux.HandleFunc("/", func(
		response http.ResponseWriter, _ *http.Request,
	) {
		io.WriteString(response, "page")
	})
	return app
}

// begins sends a request to /work and waits until its handler runs. The
// channel gives what it was answered.
func (app worker) begins(client *http.Client) <-chan string {
	answered := make(chan string, 1)
	go func() {
		response, err := client.Get("http://app/work")
		if err != nil {
			answered <- err.Error()
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		answered <- string(body)
	}()
	<-app.started
	return answered
}

func ask(
	t *testing.T, client *http.Client, method, path, accept string,
) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(method, "http://app"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", accept)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

func TestABusyAppSaysSoAndStillAnswersItsPlatform(t *testing.T) {
	app, stop := newWorker(), make(chan struct{})
	client, served := serveApp(t, rastrillo.Options{
		Mux: app.mux, Stop: stop, MaxConnections: 2})
	work := app.begins(client)

	for accept, want := range map[string]string{
		"text/html":        "This app is busy. Try again in a moment.\n",
		"application/json": "{\"status\":503}\n",
	} {
		response, body := ask(t, client, "GET", "/", accept)
		if response.StatusCode != 503 || body != want ||
			response.Header.Get("Retry-After") == "" {
			t.Errorf("Accept %s: %d %q, Retry-After %q; want 503 %q and "+
				"a Retry-After", accept, response.StatusCode, body,
				response.Header.Get("Retry-After"), want)
		}
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, path := range []string{
			"/healthz", "/healthz?from=proxy", "/api/version",
		} {
			response, _ := ask(t, client, method, path, "*/*")
			if response.StatusCode != 200 {
				t.Errorf("%s %s: %d, want 200",
					method, path, response.StatusCode)
			}
		}
	}
	close(app.release)
	if body := <-work; body != "done" {
		t.Errorf("the request at work got %q, want done", body)
	}
	if response, body := ask(t, client, "GET", "/", "*/*"); body != "page" {
		t.Errorf("afterwards: %d %q, want page", response.StatusCode, body)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestAFullAppStillStopsGracefully(t *testing.T) {
	app, stop := newWorker(), make(chan struct{})
	client, served := serveApp(t, rastrillo.Options{
		Mux: app.mux, Stop: stop, MaxConnections: 2})
	work := app.begins(client)
	if response, _ := ask(
		t, client, "GET", "/", "*/*"); response.StatusCode != 503 {
		t.Errorf("the app is not full: %d", response.StatusCode)
	}
	close(stop)
	select {
	case err := <-served:
		t.Fatalf("Serve returned %v before its request was done", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(app.release)
	if body := <-work; body != "done" {
		t.Errorf("the request at work got %q, want done", body)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestAnOpenLiveStreamIsAtWork(t *testing.T) {
	hub, err := live.New(live.Config{
		Path: "/live",
		Topics: map[string]live.Allow{
			"notes": func(*http.Request, string) bool { return true },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	mux := http.NewServeMux()
	mux.Handle("/live", hub.Handler())
	client, served := serveApp(t, rastrillo.Options{
		Mux: mux, Live: hub, Stop: stop, MaxConnections: 2})
	stream, err := client.Get(
		"http://app/live?boot=" + hub.Boot() + "&t=notes@0")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	for range 3 {
		response, _ := ask(t, client, "GET", "/", "*/*")
		client.CloseIdleConnections()
		if response.StatusCode != 503 {
			t.Errorf("beside a stream: %d, want 503", response.StatusCode)
		}
	}
	hub.Notify("notes")
	event := make([]byte, len("event: change"))
	if _, err := io.ReadFull(stream.Body, event); err != nil ||
		string(event) != "event: change" {
		t.Errorf("the stream got %q, %v, want a change", event, err)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}

func TestANumberOfConnectionsThatCannotWorkIsRefused(t *testing.T) {
	for _, most := range []int{-1, 1} {
		_, _, err := rastrillo.Handler(rastrillo.Options{
			Mux: http.NewServeMux(), MaxConnections: most})
		if err == nil || !strings.Contains(
			err.Error(), "Options.MaxConnections") {
			t.Errorf("%d: got %v, want an error that names the option",
				most, err)
		}
	}
}
