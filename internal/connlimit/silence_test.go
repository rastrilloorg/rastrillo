package connlimit

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestABodyThatSendsNothingEndsTheRequest(t *testing.T) {
	address := serve(t, 100, 200*time.Millisecond, echo)
	for name, request := range map[string]string{
		"a length": post("/", "ab", "5"),
		"no byte":  post("/", "", "5"),
		"in chunks": "POST / HTTP/1.1\r\nHost: app\r\n" +
			"Transfer-Encoding: chunked\r\n\r\n5\r\nab",
	} {
		t.Run(name, func(t *testing.T) {
			client := dial(t, address)
			client.send(request)
			if status, _ := client.answer(patience); status != 400 {
				t.Errorf("status %d, want 400", status)
			}
			client.ends("the connection")
		})
	}
}

func TestARequestIsAnsweredThoughItsUnreadBodyNeverComes(t *testing.T) {
	address := serve(t, 100, 200*time.Millisecond, http.HandlerFunc(
		func(response http.ResponseWriter, _ *http.Request) {
			io.WriteString(response, "ok")
		}))
	client := dial(t, address)
	client.send("GET /probe HTTP/1.1\r\nHost: app\r\n" +
		"Content-Length: 5\r\n\r\n")
	if status, body := client.answer(patience); status != 200 ||
		body != "ok" {
		t.Errorf("got %d %q, want 200 ok", status, body)
	}
}

func TestABodyThatKeepsMovingHasNoLimit(t *testing.T) {
	const silence = 2 * time.Second
	client := dial(t, serve(t, 100, silence, echo))
	client.send(post("/", "", "12"))
	started := time.Now()
	for range 12 {
		time.Sleep(silence / 8)
		client.send("x")
	}
	if took := time.Since(started); took < silence {
		t.Fatalf("the body took only %v", took)
	}
	if status, body := client.answer(patience); status != 200 ||
		body != "xxxxxxxxxxxx" {
		t.Errorf("got %d %q, want 200 and the body", status, body)
	}
}

func TestAnAnswerThatNobodyTakesEnds(t *testing.T) {
	done := make(chan error, 1)
	address := serve(t, 100, 300*time.Millisecond, http.HandlerFunc(
		func(response http.ResponseWriter, _ *http.Request) {
			_, err := io.WriteString(response, largeText)
			done <- err
		}))
	dial(t, address).send(get("/"))
	if arrived(t, done, "the end of the answer") == nil {
		t.Error("16 MiB were written to a client that read none")
	}
}

func TestAHandlerAtWorkIsNeverEnded(t *testing.T) {
	const silence = 100 * time.Millisecond
	work := func(response http.ResponseWriter, request *http.Request) {
		select {
		case <-request.Context().Done():
			t.Errorf("%s was cancelled. After a Go upgrade, check that "+
				"net/http still reads as forBody in conn.go says: its "+
				"read that waits for the client to leave must not get "+
				"our deadline", request.URL.Path)
		case <-time.After(10 * silence):
			io.WriteString(response, "done")
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/read", func(
		response http.ResponseWriter, request *http.Request,
	) {
		io.Copy(io.Discard, request.Body)
		work(response, request)
	})
	mux.HandleFunc("/unread", work)
	// net/http reads the body away before the first byte of the answer.
	mux.HandleFunc("/begun", func(
		response http.ResponseWriter, request *http.Request,
	) {
		http.NewResponseController(response).Flush()
		work(response, request)
	})
	address := serve(t, 100, silence, mux)
	for _, request := range []string{
		get("/read"), post("/read", "hello", "5"),
		post("/unread", "hello", "5"), post("/begun", "hello", "5"),
	} {
		client := dial(t, address)
		client.send(request)
		status, body := client.answer(patience)
		if status != 200 || body != "done" {
			t.Errorf("%.12q: got %d %q, want 200 done",
				request, status, body)
		}
	}
}

func TestAShorterDeadlineOfTheHandlerIsKept(t *testing.T) {
	const soon = 100 * time.Millisecond
	done := make(chan error, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("/read", func(
		response http.ResponseWriter, request *http.Request,
	) {
		control := http.NewResponseController(response)
		control.SetReadDeadline(time.Now().Add(soon))
		_, err := io.ReadAll(request.Body)
		done <- err
	})
	mux.HandleFunc("/write", func(
		response http.ResponseWriter, _ *http.Request,
	) {
		control := http.NewResponseController(response)
		control.SetWriteDeadline(time.Now().Add(soon))
		_, err := io.WriteString(response, largeText)
		done <- err
	})
	address := serve(t, 100, time.Hour, mux)
	dial(t, address).send(post("/read", "ab", "5"))
	if arrived(t, done, "the end of the read") == nil {
		t.Error("a body that never came was read")
	}
	dial(t, address).send(get("/write"))
	if arrived(t, done, "the end of the write") == nil {
		t.Error("an answer that nobody took was written")
	}
}

// net/http reads on after a failed read, and must not wait once more.
func TestABodyIsWaitedForOnce(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	conn := newConn(near, newRoom(2), 10*time.Millisecond)
	conn.serving.Store(true)
	into := make([]byte, 4096)
	if _, err := conn.Read(into); err == nil {
		t.Fatal("a silent body was read")
	}
	conn.silence = time.Hour
	again := make(chan error, 1)
	go func() {
		_, err := conn.Read(into)
		again <- err
	}()
	if arrived(t, again, "the end of the second read") == nil {
		t.Error("the second read did not fail")
	}
}

// net/http answers these itself, and never calls the handler.
func TestABodyThatNoHandlerIsCalledForHasTheLimitToo(t *testing.T) {
	address := serve(t, 100, 200*time.Millisecond, echo)
	for name, request := range map[string]string{
		"OPTIONS *": "OPTIONS * HTTP/1.1\r\nHost: app\r\n" +
			"Content-Length: 5\r\n\r\nab",
		"a failed Expect": "POST / HTTP/1.1\r\nHost: app\r\n" +
			"Expect: nothing\r\nContent-Length: 5\r\n\r\nab",
	} {
		t.Run(name, func(t *testing.T) {
			client := dial(t, address)
			client.send(request)
			client.ends("the connection")
		})
	}
}

// Each change of the handler's deadline comes long before the silence is
// over, and none of them starts it again.
func TestAHandlersDeadlineGivesASilentClientNoMoreTime(t *testing.T) {
	const silence = 300 * time.Millisecond
	near, far := net.Pipe()
	defer far.Close()
	conn := newConn(near, newRoom(2), silence)
	conn.serving.Store(true)
	ended := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 4096))
		ended <- err
	}()
	changes := time.NewTicker(silence / 30)
	defer changes.Stop()
	for deadline := time.Now().Add(patience); ; {
		select {
		case err := <-ended:
			if err == nil {
				t.Error("a silent body was read")
			}
			return
		case now := <-changes.C:
			if now.After(deadline) {
				t.Fatalf("still waiting for the body after %v", patience)
			}
			conn.SetReadDeadline(now.Add(time.Hour))
		}
	}
}
