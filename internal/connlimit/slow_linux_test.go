package connlimit

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The system reports room for more only once a good part of its buffer
// is empty. This client takes longer than the silence to get there.
func TestAnAnswerTakenSlowlyArrivesWhole(t *testing.T) {
	for _, network := range []string{"unix", "tcp"} {
		t.Run(network, func(t *testing.T) {
			t.Parallel()
			takeSlowly(t, network)
		})
	}
}

// dialSmall makes a client that takes little at a time: a small buffer,
// and on TCP packets as small as on a real network.
func dialSmall(t *testing.T, address net.Addr) net.Conn {
	t.Helper()
	dialer := net.Dialer{Control: func(
		network, _ string, socket syscall.RawConn,
	) error {
		return socket.Control(func(descriptor uintptr) {
			syscall.SetsockoptInt(int(descriptor), syscall.SOL_SOCKET,
				syscall.SO_RCVBUF, 32<<10)
			if network != "unix" {
				syscall.SetsockoptInt(int(descriptor),
					syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, 1400)
			}
		})
	}}
	conn, err := dialer.Dial(address.Network(), address.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(6 * patience))
	return conn
}

func takeSlowly(t *testing.T, network string) {
	const silence = time.Second
	address := "127.0.0.1:0"
	if network == "unix" {
		// Not t.TempDir: its long names can pass the limit on a path.
		directory, err := os.MkdirTemp("", "app")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(directory) })
		address = filepath.Join(directory, "sock")
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	serveOn(t, listener, 100, silence, http.HandlerFunc(
		func(response http.ResponseWriter, _ *http.Request) {
			// In one Write: a string goes out in small pieces.
			response.Write([]byte(largeText))
		}))
	conn := dialSmall(t, listener.Addr())
	io.WriteString(conn, get("/"))
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for range 40 {
		time.Sleep(silence / 8)
		count, err := io.CopyN(io.Discard, response.Body, 12<<10)
		total += count
		if err != nil {
			t.Fatalf("cut off after %d bytes: %v", total, err)
		}
	}
	rest, err := io.Copy(io.Discard, response.Body)
	if err != nil || total+rest != large {
		t.Errorf("got %d bytes of %d: %v", total+rest, large, err)
	}
}
