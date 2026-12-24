package connlimit_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/live"
	_ "amadan.net/rastrillo/rastrillo/locales/en"
)

const patience = 10 * time.Second

// running is an app under rastrillo.Serve on a unix socket.
type running struct {
	*http.Client
	socket string
	stop   func()
	served <-chan error
	// ends stops the app and waits for it. Only the first call does.
	ends func()
}

// serveApp returns once the app answers. It is stopped when the test
// ends.
func serveApp(t *testing.T, opts rastrillo.Options) running {
	t.Helper()
	// Not t.TempDir: its long names can pass the limit on a socket path.
	directory, err := os.MkdirTemp("", "app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	ctx, stop := context.WithCancel(context.Background())
	opts.Socket = filepath.Join(directory, "sock")
	opts.Stop = ctx.Done()
	opts.Logger = slog.New(slog.DiscardHandler)
	served := make(chan error, 1)
	go func() { served <- rastrillo.Serve(opts) }()
	app := running{&http.Client{
		Timeout: 3 * patience,
		Transport: &http.Transport{DialContext: func(
			ctx context.Context, _, _ string,
		) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", opts.Socket)
		}},
	}, opts.Socket, stop, served, nil}
	app.ends = sync.OnceFunc(func() {
		stop()
		if err := arrives(t, served, "the end of Serve"); err != nil {
			t.Errorf("Serve returned %v", err)
		}
	})
	t.Cleanup(app.ends)
	until(t, "the app's first answer", func() bool {
		select {
		case err := <-served:
			served <- err
			t.Fatalf("Serve returned before it answered: %v", err)
		default:
		}
		response, err := app.Get("http://app/healthz")
		if err == nil {
			response.Body.Close()
		}
		return err == nil
	})
	return app
}

func until(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !reached(); {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %v", what, patience)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func arrives[T any](t *testing.T, signals <-chan T, what string) T {
	t.Helper()
	select {
	case signal := <-signals:
		return signal
	case <-time.After(patience):
		t.Fatalf("%s: not within %v", what, patience)
		panic("unreachable")
	}
}

// worker is an app whose /work answers only when it is released.
type worker struct {
	mux      *http.ServeMux
	started  chan struct{}
	releases func()
}

func newWorker() worker {
	release := make(chan struct{})
	app := worker{http.NewServeMux(), make(chan struct{}, 8),
		sync.OnceFunc(func() { close(release) })}
	app.mux.HandleFunc("/work", func(
		response http.ResponseWriter, _ *http.Request,
	) {
		app.started <- struct{}{}
		<-release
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
func (app worker) begins(t *testing.T, client running) <-chan string {
	t.Helper()
	return app.beginsAt(t, client, "http://app/work")
}

func (app worker) beginsAt(
	t *testing.T, client running, address string,
) <-chan string {
	t.Helper()
	t.Cleanup(app.releases)
	answered := make(chan string, 1)
	go func() {
		response, err := client.Get(address)
		if err != nil {
			answered <- err.Error()
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		answered <- string(body)
	}()
	select {
	case <-app.started:
	case body := <-answered:
		t.Fatalf("/work was answered %q before its handler ran", body)
	case <-time.After(patience):
		t.Fatalf("the handler of /work did not run within %v", patience)
	}
	return answered
}

func ask(
	t *testing.T, client running, method, path, accept string,
) (*http.Response, string) {
	t.Helper()
	// A path alone is on the host "app".
	address := path
	if !strings.HasPrefix(path, "http") {
		address = "http://app" + path
	}
	request, err := http.NewRequest(method, address, nil)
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
	app := newWorker()
	client := serveApp(t, rastrillo.Options{
		Mux: app.mux, MaxConnections: 2})
	work := app.begins(t, client)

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
	app.releases()
	if body := arrives(t, work, "the answer"); body != "done" {
		t.Errorf("the request at work got %q, want done", body)
	}
	until(t, "a page once there is room", func() bool {
		_, body := ask(t, client, "GET", "/", "*/*")
		return body == "page"
	})
	client.ends()
}

func TestABusyAnswerHasTheHeadersOfEveryOther(t *testing.T) {
	app := newWorker()
	client := serveApp(t, rastrillo.Options{
		Mux: app.mux, MaxConnections: 2,
		CSPAllow: map[string][]string{
			"img-src": {"https://logos.example.com"},
		},
		BasePath: basepath.Config{Origin: "http://example.com",
			Slug: "acme", DirectHost: basepath.ServeDirect},
	})
	const path = "http://example.com/acme/"
	page, body := ask(t, client, "GET", path, "*/*")
	if body != "page" || !strings.Contains(
		page.Header.Get("Content-Security-Policy"), "logos") {
		t.Fatalf("the page is %q with %v", body, page.Header)
	}
	// The same host, so the same connection. On another, the work could
	// come before the app has counted the page as done, and get a 503.
	app.beginsAt(t, client, path+"work")
	for _, accept := range []string{"text/html", "application/json"} {
		busy, _ := ask(t, client, "GET", path, accept)
		if busy.StatusCode != 503 {
			t.Errorf("Accept %s: %d, want 503", accept, busy.StatusCode)
		}
		for name, want := range page.Header {
			switch name {
			case "Date", "Content-Type", "Content-Length":
				continue
			}
			if got := busy.Header[name]; !slices.Equal(got, want) {
				t.Errorf("Accept %s: %s is %q, want %q",
					accept, name, got, want)
			}
		}
	}
}

// On the instance's own host there is no base, so a path under it is
// the app's own.
func TestAProbeIsWhereTheFrameworkAnswersIt(t *testing.T) {
	app := newWorker()
	client := serveApp(t, rastrillo.Options{
		Mux: app.mux, MaxConnections: 2,
		BasePath: basepath.Config{Origin: "http://example.com",
			Slug: "acme", DirectHost: basepath.ServeDirect},
	})
	app.begins(t, client)
	for address, want := range map[string]int{
		"http://example.com/acme/healthz":     200,
		"http://example.com/acme/api/version": 200,
		"http://direct.example/healthz":       200,
		"http://direct.example/acme/healthz":  503,
	} {
		response, _ := ask(t, client, "GET", address, "*/*")
		if response.StatusCode != want {
			t.Errorf("%s: %d, want %d", address, response.StatusCode, want)
		}
	}
}

func TestAFullAppStillStopsGracefully(t *testing.T) {
	app := newWorker()
	client := serveApp(t, rastrillo.Options{
		Mux: app.mux, MaxConnections: 2})
	work := app.begins(t, client)
	if response, _ := ask(
		t, client, "GET", "/", "*/*"); response.StatusCode != 503 {
		t.Errorf("the app is not full: %d", response.StatusCode)
	}
	client.stop()
	until(t, "no new connections", func() bool {
		conn, err := net.Dial("unix", client.socket)
		if err == nil {
			conn.Close()
		}
		return err != nil
	})
	select {
	case err := <-client.served:
		t.Fatalf("Serve returned %v before its request was done", err)
	default:
	}
	app.releases()
	if body := arrives(t, work, "the answer"); body != "done" {
		t.Errorf("the request at work got %q, want done", body)
	}
	client.ends()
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
	mux := http.NewServeMux()
	mux.Handle("/live", hub.Handler())
	client := serveApp(t, rastrillo.Options{
		Mux: mux, Live: hub, MaxConnections: 2})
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
	client.ends()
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
