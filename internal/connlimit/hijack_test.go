package connlimit

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// hijacker hands each connection it takes over to taken.
func hijacker(t *testing.T, taken chan<- net.Conn) http.Handler {
	return http.HandlerFunc(func(
		response http.ResponseWriter, _ *http.Request,
	) {
		conn, _, err := http.NewResponseController(response).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		taken <- conn
	})
}

func takenFrom(t *testing.T, taken <-chan net.Conn) net.Conn {
	t.Helper()
	select {
	case conn := <-taken:
		return conn
	case <-time.After(patience):
		t.Fatal("no handler took the connection")
		return nil
	}
}

func TestAHijackedConnectionHasNoneOfOurDeadlines(t *testing.T) {
	const silence = 100 * time.Millisecond
	taken := make(chan net.Conn, 1)
	client := dial(t, serve(t, 100, silence, hijacker(t, taken)))
	client.send(get("/"))
	conn := takenFrom(t, taken)

	time.AfterFunc(5*silence, func() { io.WriteString(client, "late") })
	late := make([]byte, 4)
	if _, err := io.ReadFull(conn, late); err != nil {
		t.Errorf("reading after a silence: %v", err)
	}
	time.AfterFunc(5*silence, func() { io.Copy(io.Discard, client) })
	if _, err := io.WriteString(conn, largeText); err != nil {
		t.Errorf("writing to a client that took nothing at first: %v", err)
	}
	conn.SetReadDeadline(time.Now().Add(silence))
	if _, err := conn.Read(late); err == nil {
		t.Error("the handler's own deadline did not end the read")
	}
	if err := conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Errorf("CloseWrite: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// Its handler may have returned, but someone still uses the connection.
func TestAHijackedConnectionIsAtWorkUntilItCloses(t *testing.T) {
	taken := make(chan net.Conn, 2)
	address := serve(t, 2, time.Hour, hijacker(t, taken))
	first := dial(t, address)
	first.send(get("/"))
	conn := takenFrom(t, taken)

	second := dial(t, address)
	second.send(get("/"))
	if status, _ := second.answer(patience); status != 503 {
		t.Errorf("beside a hijacked connection: %d, want 503", status)
	}
	conn.Close()
	second.send(get("/"))
	takenFrom(t, taken).Close()
}
