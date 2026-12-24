package connlimit

import (
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestAFullServerEndsTheConnectionIdleLongest(t *testing.T) {
	address, room := serveRoom(t, 3, time.Hour, echo)
	var clients []*client
	for index := range 3 {
		client := dial(t, address)
		client.send(get("/"))
		client.answer(patience)
		room.untilIdle(t, index+1)
		clients = append(clients, client)
	}
	// The first is now the one used last.
	clients[0].send(get("/"))
	clients[0].answer(patience)
	room.untilIdle(t, 3)

	fourth := dial(t, address)
	fourth.send(get("/"))
	fourth.answer(patience)
	clients[1].ends("the connection idle longest")
	for _, index := range []int{0, 2} {
		clients[index].send(get("/"))
		if status, _ := clients[index].answer(patience); status != 200 {
			t.Errorf("connection %d: %d, want 200", index, status)
		}
	}
}

// threeBodies sends 2 bytes of 3 on three connections, and waits for
// their handlers to want the last. With 4 places these are all the
// requests that may be at work.
func threeBodies(t *testing.T, address string, room *room) []*client {
	t.Helper()
	var clients []*client
	for index := range 3 {
		client := dial(t, address)
		client.send(post("/", "ab", "3"))
		room.untilWaiting(t, index+1)
		clients = append(clients, client)
	}
	return clients
}

func assertOnlyTheFirstEnds(t *testing.T, clients []*client) {
	t.Helper()
	clients[0].ends("the body arriving longest")
	for _, client := range clients[1:] {
		client.send("c")
		if status, _ := client.answer(patience); status != 200 {
			t.Errorf("a later body: %d, want 200", status)
		}
	}
}

func TestThenTheBodyArrivingLongest(t *testing.T) {
	address, room := serveRoom(t, 4, time.Hour, echo)
	bodies := threeBodies(t, address, room)
	// It takes the last place, and leaves no connection idle.
	head := dial(t, address)
	head.send(get("/probe"))
	head.answer(patience)
	room.untilIdle(t, 1)
	head.send("GET / HTTP/1.1\r\nHo")
	room.untilIdle(t, 0)
	room.until(t, "three bodies and one head", func() bool {
		return room.open == 4 && room.waiting(true) == 3 &&
			room.waiting(false) == 1
	})

	probe := dial(t, address)
	probe.send(get("/probe"))
	if status, _ := probe.answer(patience); status != 200 {
		t.Errorf("a new connection: %d, want 200", status)
	}
	assertOnlyTheFirstEnds(t, bodies)
}

func TestBodiesThatNeverComeDoNotKeepTheServerBusy(t *testing.T) {
	address, room := serveRoom(t, 4, time.Hour, echo)
	bodies := threeBodies(t, address, room)

	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("a visitor beside three bodies: %d, want 200", status)
	}
	assertOnlyTheFirstEnds(t, bodies)
}

// The first request begins to arrive before the second, and its handler
// asks for the body after the second's does.
func TestARequestKeepsThePlaceItArrivedAt(t *testing.T) {
	address, room := serveRoom(t, 3, time.Hour, echo)
	first, second := dial(t, address), dial(t, address)
	request := post("/", "ab", "3")
	first.send(request[:20])
	room.until(t, "the first head", func() bool {
		return room.waiting(false) == 1
	})
	second.send(request)
	room.untilWaiting(t, 1)
	first.send(request[20:])
	room.untilWaiting(t, 2)

	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("a visitor beside two bodies: %d, want 200", status)
	}
	assertOnlyTheFirstEnds(t, []*client{first, second})
}

func TestARequestOnAClosedConnectionEndsNoOther(t *testing.T) {
	room := newRoom(2)
	near, far := net.Pipe()
	defer near.Close()
	defer far.Close()
	served := 0
	handler := gate(room, Config{
		AlwaysAnswered: func(request *http.Request) bool {
			return request.URL.Path == "/probe"
		},
		Busy: http.NotFoundHandler(),
	}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		served++
	}))
	waiting, closed := newConn(near, room, time.Hour),
		newConn(near, room, time.Hour)
	if !room.enters(waiting) || !room.enters(closed) {
		t.Fatal("two connections did not fit")
	}
	begins := func(conn *Conn, path string) {
		request := httptest.NewRequest("GET", path, nil)
		handler.ServeHTTP(httptest.NewRecorder(), request.WithContext(
			context.WithValue(request.Context(), connKey{}, conn)))
	}
	begins(waiting, "/")
	room.waits(waiting)
	room.leaves(closed)
	begins(closed, "/")
	begins(closed, "/probe")
	if waiting.gone {
		t.Error("it ended a connection that waits for its body")
	}
	if served != 1 {
		t.Errorf("%d requests were served, want only the first", served)
	}
}

func TestAHandlerAtWorkKeepsItsPlace(t *testing.T) {
	started, release := make(chan struct{}, 9), make(chan struct{})
	address := serve(t, 4, time.Hour, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/work" {
				io.Copy(io.Discard, request.Body)
				started <- struct{}{}
				<-release
			}
			io.WriteString(response, "ok")
		}))
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()
	var workers []*client
	for range 3 {
		worker := dial(t, address)
		worker.send(post("/work", "abc", "3"))
		arrived(t, started, "a handler at work")
		workers = append(workers, worker)
	}
	for range 3 {
		visitor, probe := dial(t, address), dial(t, address)
		visitor.ends("the connection idle longest")
		probe.send(get("/") + get("/probe"))
		if status, _ := probe.answer(patience); status != 503 {
			t.Errorf("a fourth request: %d, want 503", status)
		}
		if status, _ := probe.answer(patience); status != 200 {
			t.Errorf("the probe: %d, want 200", status)
		}
	}
	releaseOnce()
	for _, worker := range workers {
		if status, body := worker.answer(patience); body != "ok" {
			t.Errorf("a request at work got %d %q, want ok", status, body)
		}
	}
}

// Such a handler streams both ways. Its next piece of the body may take
// long, and it is at work all the same.
func TestAHandlerThatHasBegunToAnswerIsAtWork(t *testing.T) {
	conns := make(chan *Conn, 1)
	address, room := serveRoom(t, 2, time.Hour, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			conns <- request.Context().Value(connKey{}).(*Conn)
			control := http.NewResponseController(response)
			control.EnableFullDuplex()
			control.Flush()
			io.Copy(response, request.Body)
		}))
	both := dial(t, address)
	both.send(post("/", "ab", "3"))
	conn := arrived(t, conns, "the handler")
	room.until(t, "the wait for the last byte", func() bool {
		return conn.answered && reading(conn)
	})
	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 503 {
		t.Errorf("beside it: %d, want 503", status)
	}
	both.send("c")
	if _, body := both.answer(patience); body != "abc" {
		t.Errorf("it got %q, want abc", body)
	}
}

// reading reports whether a read of a body is under way.
func reading(conn *Conn) bool {
	conn.reads.mu.Lock()
	defer conn.reads.mu.Unlock()
	return !conn.reads.ours.IsZero()
}

// 100 Continue is not the answer yet.
func TestABodyThatWasAskedForStillArrives(t *testing.T) {
	address, room := serveRoom(t, 2, time.Hour, echo)
	first := dial(t, address)
	first.send("POST / HTTP/1.1\r\nHost: app\r\n" +
		"Expect: 100-continue\r\nContent-Length: 3\r\n\r\n")
	if _, err := first.reads.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	room.untilWaiting(t, 1)
	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("beside it: %d, want 200", status)
	}
	first.ends("the body arriving longest")
}

// Answers nobody takes would else hold every place without being
// counted as work.
func TestAProbeThatNobodyReadsMakesRoom(t *testing.T) {
	begun := make(chan struct{}, 9)
	address := serve(t, 2, time.Hour, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			begun <- struct{}{}
			if request.URL.Path == "/probe" {
				io.WriteString(response, largeText)
			}
		}))
	var probes []*client
	for range 2 {
		probe := dial(t, address)
		probe.send(get("/probe"))
		arrived(t, begun, "the probe's handler")
		probes = append(probes, probe)
	}
	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("beside two of them: %d, want 200", status)
	}
	probes[0].ends("the probe arriving longest")
}

func TestABusyAnswerDoesNotWaitForTheBody(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	address := serve(t, 2, time.Hour, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			started <- struct{}{}
			<-release
		}))
	dial(t, address).send(get("/"))
	arrived(t, started, "a handler at work")
	visitor := dial(t, address)
	visitor.send(post("/", "ab", "3"))
	if status, _ := visitor.answer(patience); status != 503 {
		t.Errorf("got %d, want 503", status)
	}
}

func TestAStoppedServerMakesNoRoom(t *testing.T) {
	room := newRoom(2)
	near, far := net.Pipe()
	defer near.Close()
	defer far.Close()
	first, second := newConn(near, room, time.Hour),
		newConn(near, room, time.Hour)
	third := newConn(near, room, time.Hour)
	if !room.enters(first) || !room.enters(second) {
		t.Fatal("two connections did not fit")
	}
	room.closes()
	if room.enters(third) || first.gone || second.gone {
		t.Error("a stopped server ended a connection for another")
	}
}

func TestRequestsAtWorkTakeAtMostSevenEighths(t *testing.T) {
	for most, want := range map[int]int{
		2: 1, 3: 2, 4: 3, 8: 7, 9: 7, 16: 14, 4096: 3584,
		math.MaxInt: math.MaxInt - math.MaxInt/8 - 1,
	} {
		if got := newRoom(most).mostWorking; got != want {
			t.Errorf("of %d connections %d, want %d", most, got, want)
		}
	}
}
