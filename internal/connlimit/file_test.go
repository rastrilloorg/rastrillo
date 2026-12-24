package connlimit

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// sendingListener counts the bytes its connections were given as files.
type sendingListener struct {
	net.Listener
	sent atomic.Int64
}

type sendingConn struct {
	*net.TCPConn
	listener *sendingListener
}

func (listener *sendingListener) Accept() (net.Conn, error) {
	conn, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return sendingConn{conn.(*net.TCPConn), listener}, nil
}

func (conn sendingConn) ReadFrom(source io.Reader) (int64, error) {
	sent, err := conn.TCPConn.ReadFrom(source)
	conn.listener.sent.Add(sent)
	return sent, err
}

// The client is slow enough for the deadline to pass many times, and
// each time the file must go on where it stopped.
func TestALargeFileIsSentByTheSystemAndArrivesWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.txt")
	if err := os.WriteFile(path, []byte(largeText), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sending := &sendingListener{Listener: listener}
	serveOn(t, sending, 100, time.Second, http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			http.ServeFile(response, request, path)
		}))
	client := dial(t, listener.Addr().String())
	client.send(get("/"))
	response, err := http.ReadResponse(client.reads, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 0, large)
	piece := make([]byte, large/16)
	for range 16 {
		time.Sleep(125 * time.Millisecond)
		count, err := io.ReadFull(response.Body, piece)
		got = append(got, piece[:count]...)
		if err != nil {
			t.Fatalf("cut off after %d bytes: %v", len(got), err)
		}
	}
	if string(got) != largeText {
		t.Error("the file arrived changed")
	}
	if sent := sending.sent.Load(); sent < large-4<<10 {
		t.Errorf("%d bytes of %d were sent as a file", sent, large)
	}
}

func TestAFileThatTheSystemCannotSendIsCopied(t *testing.T) {
	address := serve(t, 100, time.Second, http.HandlerFunc(
		func(response http.ResponseWriter, _ *http.Request) {
			reads, writes, err := os.Pipe()
			if err != nil {
				t.Error(err)
				return
			}
			defer reads.Close()
			go func() {
				io.WriteString(writes, largeText)
				writes.Close()
			}()
			response.Header().Set("Content-Length", "16777216")
			io.Copy(response, reads)
		}))
	client := dial(t, address)
	client.send(get("/"))
	if _, body := client.answer(patience); body != largeText {
		t.Errorf("got %d bytes, want the %d of the pipe",
			len(body), large)
	}
}
