package connlimit

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestAFullServerEndsTheConnectionIdleLongest(t *testing.T) {
	address := serve(t, 3, time.Hour, echo)
	var clients []*client
	for range 3 {
		client := dial(t, address)
		client.send(get("/"))
		client.answer(patience)
		clients = append(clients, client)
	}
	// The first is now the one used last.
	clients[0].send(get("/"))
	clients[0].answer(patience)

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

// reading tells when a handler is about to read its body.
func reading(started chan<- struct{}) http.Handler {
	return http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		if request.Method == http.MethodPost {
			io.ReadFull(request.Body, make([]byte, 1))
			started <- struct{}{}
		}
		echo(response, request)
	})
}

// Three bodies of 3 bytes, of which 2 came: with 4 places these are all
// the requests that may be at work.
func threeBodies(t *testing.T, address string, started <-chan struct{},
) []*client {
	t.Helper()
	var clients []*client
	for range 3 {
		client := dial(t, address)
		client.send(post("/", "ab", "3"))
		<-started
		clients = append(clients, client)
	}
	return clients
}

func assertLaterBodiesFinish(t *testing.T, clients []*client) {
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
	started := make(chan struct{}, 9)
	address := serve(t, 4, time.Hour, reading(started))
	bodies := threeBodies(t, address, started)
	head := dial(t, address)
	head.send(get("/") + "GET / HTTP/1.1\r\nHo")
	head.answer(patience)

	probe := dial(t, address)
	probe.send(get("/probe"))
	if status, _ := probe.answer(patience); status != 200 {
		t.Errorf("a new connection: %d, want 200", status)
	}
	assertLaterBodiesFinish(t, bodies)
}

func TestBodiesThatNeverComeDoNotKeepTheServerBusy(t *testing.T) {
	started := make(chan struct{}, 9)
	address := serve(t, 4, time.Hour, reading(started))
	bodies := threeBodies(t, address, started)

	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("a visitor beside three bodies: %d, want 200", status)
	}
	assertLaterBodiesFinish(t, bodies)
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
	var workers []*client
	for range 3 {
		worker := dial(t, address)
		worker.send(post("/work", "abc", "3"))
		<-started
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
	close(release)
	for _, worker := range workers {
		if status, body := worker.answer(patience); body != "ok" {
			t.Errorf("a request at work got %d %q, want ok", status, body)
		}
	}
}

// Such a handler streams both ways. Its next piece of the body may take
// long, and it is at work all the same.
func TestAHandlerThatHasBegunToAnswerIsAtWork(t *testing.T) {
	address := serve(t, 2, time.Hour, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			control := http.NewResponseController(response)
			control.EnableFullDuplex()
			control.Flush()
			io.Copy(response, request.Body)
		}))
	both := dial(t, address)
	both.send(post("/", "ab", "3"))
	line, err := both.reads.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 503 {
		t.Errorf("beside it: %d, want 503", status)
	}
	both.send("c")
	both.reads = newReader(line, both.reads)
	if _, body := both.answer(patience); body != "abc" {
		t.Errorf("it got %q, want abc", body)
	}
}

// 100 Continue is not the answer yet.
func TestABodyThatWasAskedForStillArrives(t *testing.T) {
	address := serve(t, 2, time.Hour, echo)
	first := dial(t, address)
	first.send("POST / HTTP/1.1\r\nHost: app\r\n" +
		"Expect: 100-continue\r\nContent-Length: 3\r\n\r\n")
	if _, err := first.reads.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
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
	for range 2 {
		dial(t, address).send(get("/probe"))
		<-begun
	}
	visitor := dial(t, address)
	visitor.send(get("/"))
	if status, _ := visitor.answer(patience); status != 200 {
		t.Errorf("beside two of them: %d, want 200", status)
	}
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
	<-started
	visitor := dial(t, address)
	visitor.send(post("/", "ab", "3"))
	if status, _ := visitor.answer(patience); status != 503 {
		t.Errorf("got %d, want 503", status)
	}
}

func TestAStoppedServerMakesNoRoom(t *testing.T) {
	room := newRoom(2)
	near, far := net.Pipe()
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
	} {
		if got := newRoom(most).mostWorking; got != want {
			t.Errorf("of %d connections %d, want %d", most, got, want)
		}
	}
}
