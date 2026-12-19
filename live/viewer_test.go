package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestOneViewerCannotTakeEveryStream(t *testing.T) {
	hub, err := New(Config{Path: "/live", Topics: map[string]Allow{
		"messages": func(*http.Request, string) bool { return true },
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	defer func() { cancel(); running.Wait() }()
	attacker := "203.0.113.9:4000"
	for range hub.cfg.MaxStreams {
		running.Add(1)
		go func() {
			defer running.Done()
			openViewerStream(ctx, hub, attacker, "messages")
		}()
	}
	waitForStreams(t, hub, hub.cfg.MaxStreamsPerViewer)

	quick, stop := context.WithTimeout(context.Background(),
		200*time.Millisecond)
	defer stop()
	status := openViewerStream(quick, hub, attacker, "messages")
	if status != http.StatusTooManyRequests {
		t.Errorf("one viewer's stream past the cap: %d, want 429", status)
	}
	status = openViewerStream(quick, hub, "198.51.100.7:5000", "messages")
	if status != http.StatusOK {
		t.Errorf("another viewer, while one holds %d streams: %d, "+
			"want 200", hub.cfg.MaxStreamsPerViewer, status)
	}
}

func TestAViewersClosedStreamsFreeTheirPlaces(t *testing.T) {
	hub := fastHub(t, "a")
	hub.cfg.MaxStreamsPerViewer = 1
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int)
	go func() { done <- openViewerStream(ctx, hub, "192.0.2.1:1", "a") }()
	waitForStreams(t, hub, 1)
	cancel()
	<-done
	hub.mu.Lock()
	left := len(hub.viewers)
	hub.mu.Unlock()
	if left != 0 {
		t.Fatalf("viewers kept %d entries after every stream ended", left)
	}
}

// openViewerStream opens a stream from address and returns its status
// once ctx ends it.
func openViewerStream(
	ctx context.Context, hub *Hub, address, topic string,
) int {
	request := httptest.NewRequest("GET",
		"/live?boot="+hub.boot+"&t="+topic+"@0", nil)
	request = request.WithContext(ctx)
	request.RemoteAddr = address
	recorder := httptest.NewRecorder()
	hub.Handler().ServeHTTP(recorder, request)
	return recorder.Code
}

func waitForStreams(t *testing.T, hub *Hub, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for subscribers(hub) < want {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d streams opened", subscribers(hub), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTheDefaultViewerIsTheClientsAddress(t *testing.T) {
	for _, test := range []struct {
		name, peer, forwarded, want string
		onCarlos                    bool
	}{
		{"an IPv4 peer", "192.0.2.1:4000", "", "192.0.2.1", false},
		{"a forged header off CARLOS", "192.0.2.1:4000", "198.51.100.7",
			"192.0.2.1", false},
		{"the edge's element on CARLOS", "10.0.0.1:4000",
			"203.0.113.5, 198.51.100.7", "198.51.100.7", true},
		{"an IPv6 peer by its /64", "[2001:db8:1:2:aaaa::1]:4000", "",
			"2001:db8:1:2::/64", false},
		{"a mapped IPv4 peer", "[::ffff:192.0.2.1]:4000", "",
			"192.0.2.1", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.onCarlos {
				t.Setenv("CARLOS_CONTROL_SOCKET", "/run/carlos.sock")
			}
			request := viewerRequest(test.peer, test.forwarded)
			if got := defaultViewer()(request); got != test.want {
				t.Errorf("viewer %q, want %q", got, test.want)
			}
		})
	}
}

// Behind a proxy of the app's own, ViewerByAddress still groups an
// IPv6 client by its /64, so the addresses in one block share a cap.
func TestViewerByAddressGroupsAForwardedIPv6Client(t *testing.T) {
	viewer := ViewerByAddress(1)
	first := viewer(viewerRequest("10.0.0.1:4000", "2001:db8:1:2::5"))
	second := viewer(viewerRequest("10.0.0.1:4000", "2001:db8:1:2:ffff::9"))
	if first != "2001:db8:1:2::/64" || second != first {
		t.Fatalf("two addresses in one /64 are viewers %q and %q, want "+
			"both 2001:db8:1:2::/64", first, second)
	}
}

func viewerRequest(peer, forwarded string) *http.Request {
	request := httptest.NewRequest("GET", "/live", nil)
	request.RemoteAddr = peer
	if forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	return request
}

func TestOneViewerCannotTakeEveryStreamOfASmallHub(t *testing.T) {
	for _, test := range []struct{ total, perViewer, want int }{
		{4, 0, 2}, {2, 0, 1}, {1, 0, 1}, {1000, 0, 32},
		// A value the app sets is kept, even past half the hub.
		{10, 6, 6}, {10, 100, 100},
	} {
		hub, err := New(Config{Path: "/live", MaxStreams: test.total,
			MaxStreamsPerViewer: test.perViewer,
			Topics:              map[string]Allow{"a": allowAll}})
		if err != nil {
			t.Fatal(err)
		}
		if got := hub.cfg.MaxStreamsPerViewer; got != test.want {
			t.Errorf("MaxStreams %d, MaxStreamsPerViewer %d: a viewer "+
				"may hold %d, want %d",
				test.total, test.perViewer, got, test.want)
		}
		hub.Close()
	}
	hub, err := New(Config{Path: "/live", MaxStreams: 4,
		Topics: map[string]Allow{"a": allowAll}})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	defer func() { cancel(); running.Wait() }()
	for range 4 {
		running.Add(1)
		go func() {
			defer running.Done()
			openViewerStream(ctx, hub, "203.0.113.9:4000", "a")
		}()
	}
	waitForStreams(t, hub, 2)
	quick, stop := context.WithTimeout(context.Background(),
		100*time.Millisecond)
	defer stop()
	if status := openViewerStream(quick, hub, "198.51.100.7:5000",
		"a"); status != http.StatusOK {
		t.Fatalf("another viewer of a 4-stream hub: %d, want 200", status)
	}
}
