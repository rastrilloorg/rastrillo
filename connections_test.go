package rastrillo

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/live"
)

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
	client, served := serveOptionsOnSocket(t, Options{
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
	client, served := serveOptionsOnSocket(t, Options{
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
	hub, stop := newTestHub(t), make(chan struct{})
	mux := http.NewServeMux()
	mux.Handle("/live", hub.Handler())
	client, served := serveOptionsOnSocket(t, Options{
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

func TestTheNumberOfConnections(t *testing.T) {
	hubOf := func(streams int) *live.Hub {
		hub, err := live.New(live.Config{Path: "/live", MaxStreams: streams})
		if err != nil {
			t.Fatal(err)
		}
		return hub
	}
	const plenty = 1 << 20
	for name, test := range map[string]struct {
		opts        Options
		descriptors uint64
		want        int
		warning     string
	}{
		"the default":        {Options{}, plenty, 4096, ""},
		"beside a hub":       {Options{Live: hubOf(0)}, plenty, 4096, ""},
		"beside a large hub": {Options{Live: hubOf(9000)}, plenty, 18000, ""},
		"the app's own": {
			Options{MaxConnections: 20000}, plenty, 20000, ""},
		"few descriptors": {Options{}, 1024, 896, ""},
		"more than there are": {Options{MaxConnections: 5000}, 1024, 896,
			"raise that limit"},
		"fewer than the streams": {
			Options{MaxConnections: 800, Live: hubOf(0)}, plenty, 800,
			"live streams alone"},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			got := connectionLimit(test.opts, test.descriptors,
				slog.New(slog.NewTextHandler(&log, nil)))
			if got != test.want {
				t.Errorf("%d connections, want %d", got, test.want)
			}
			if test.warning == "" && log.Len() > 0 ||
				!strings.Contains(log.String(), test.warning) {
				t.Errorf("logged %q, want %q", log.String(), test.warning)
			}
		})
	}
}

func TestANumberOfConnectionsThatCannotWorkIsRefused(t *testing.T) {
	for _, most := range []int{-1, 1} {
		_, _, err := Handler(Options{
			Mux: http.NewServeMux(), MaxConnections: most})
		if err == nil || !strings.Contains(
			err.Error(), "Options.MaxConnections") {
			t.Errorf("%d: got %v, want an error that names the option",
				most, err)
		}
	}
}

func TestOnlyTheFrameworksOwnProbesAreAlwaysAnswered(t *testing.T) {
	under := isProbe(Options{BasePath: basepath.Config{
		Origin: "https://example.com", Slug: "acme"}})
	plain := isProbe(Options{})
	for _, test := range []struct {
		probe        func(*http.Request) bool
		method, path string
		want         bool
	}{
		{plain, "GET", "/healthz?a=b", true},
		{plain, "HEAD", "/api/version", true},
		{plain, "POST", "/healthz", false},
		{plain, "GET", "/healthz/", false},
		{plain, "GET", "/acme/healthz", false},
		{under, "GET", "/acme/healthz", true},
		{under, "GET", "/api/version", true},
		{under, "GET", "/other/healthz", false},
	} {
		request, err := http.NewRequest(test.method, test.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := test.probe(request); got != test.want {
			t.Errorf("%s %s: %v, want %v",
				test.method, test.path, got, test.want)
		}
	}
}
