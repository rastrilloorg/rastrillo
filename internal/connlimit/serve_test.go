package connlimit

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// patience is far more than any limit these tests set, so that a busy
// machine does not fail one.
const patience = 10 * time.Second

// serve runs handler with the limits and returns its address. /probe is
// always answered.
func serve(
	t *testing.T, most int, silence time.Duration, handler http.Handler,
) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, listener, most, silence, handler)
	return listener.Addr().String()
}

func serveOn(
	t *testing.T, listener net.Listener, most int,
	silence time.Duration, handler http.Handler,
) {
	t.Helper()
	server := &http.Server{Handler: handler}
	limited := Install(server, listener, Config{
		Most: most, Silence: silence,
		AlwaysAnswered: func(request *http.Request) bool {
			return request.URL.Path == "/probe"
		},
		Busy: http.HandlerFunc(func(
			response http.ResponseWriter, _ *http.Request,
		) {
			response.WriteHeader(http.StatusServiceUnavailable)
		}),
	})
	go server.Serve(limited)
	t.Cleanup(func() { server.Close() })
}

// client is one connection, written and read by hand.
type client struct {
	*net.TCPConn
	t     *testing.T
	reads *bufio.Reader
}

func dial(t *testing.T, address string) *client {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return &client{conn.(*net.TCPConn), t, bufio.NewReader(conn)}
}

func (client *client) send(text string) {
	client.t.Helper()
	if _, err := io.WriteString(client, text); err != nil {
		client.t.Fatal(err)
	}
}

// answer reads one answer and returns its status and its body.
func (client *client) answer(limit time.Duration) (int, string) {
	client.t.Helper()
	client.SetReadDeadline(time.Now().Add(limit))
	response, err := http.ReadResponse(client.reads, nil)
	if err != nil {
		client.t.Fatalf("no answer within %v: %v", limit, err)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		client.t.Fatalf("the answer broke off: %v", err)
	}
	return response.StatusCode, string(body)
}

// ends waits until the server closes the connection.
func (client *client) ends(what string) {
	client.t.Helper()
	client.SetReadDeadline(time.Now().Add(patience))
	_, err := io.Copy(io.Discard, client.reads)
	if slow, ok := err.(net.Error); ok && slow.Timeout() {
		client.t.Fatalf("%s is still open after %v", what, patience)
	}
}

func get(path string) string {
	return "GET " + path + " HTTP/1.1\r\nHost: app\r\n\r\n"
}

func post(path, body string, length string) string {
	return "POST " + path + " HTTP/1.1\r\nHost: app\r\nContent-Length: " +
		length + "\r\n\r\n" + body
}

// echo answers with the body it read, or 400 when that failed.
var echo = http.HandlerFunc(func(
	response http.ResponseWriter, request *http.Request,
) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		http.Error(response, "bad body", http.StatusBadRequest)
		return
	}
	response.Write(body)
})

func within(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(patience):
		t.Fatalf("%s did not end within %v", what, patience)
		return nil
	}
}

const large = 16 << 20

var largeText = strings.Repeat("0123456789abcde\n", large/16)

// newReader puts text back before what is still to be read.
func newReader(text string, rest io.Reader) *bufio.Reader {
	return bufio.NewReader(io.MultiReader(strings.NewReader(text), rest))
}
