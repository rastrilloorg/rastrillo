package servertest

import (
	"io"
	"net"
	"net/url"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// Wire is the way to a server, for a test to hold up what it answers.
type Wire struct {
	server string

	mutex sync.Mutex
	what  *regexp.Regexp
	last  int
	hold  func()
	held  int
	ways  []net.Conn
}

// Cut closes every connection there is.
func (wire *Wire) Cut() {
	wire.mutex.Lock()
	defer wire.mutex.Unlock()
	for _, each := range wire.ways {
		each.Close()
	}
	wire.ways = nil
}

// Held is how many answers have come and been held up so far.
func (wire *Wire) Held() int {
	wire.mutex.Lock()
	defer wire.mutex.Unlock()
	return wire.held
}

// Through is dsn with a Wire in between.
func Through(t testing.TB, dsn string) (string, *Wire) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	wire := &Wire{}
	if Server() == dialect.MySQL {
		config, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		wire.server, config.Addr = config.Addr, listener.Addr().String()
		dsn = config.FormatDSN()
	} else {
		at, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		wire.server, at.Host = at.Host, listener.Addr().String()
		dsn = at.String()
	}
	go wire.serve(listener)
	return dsn, wire
}

// Executes matches what a client sends to run a statement with arguments,
// which it has prepared before: the text of it is not sent again.
func Executes() string {
	if Server() == dialect.MySQL {
		return `^.\x00\x00\x00\x17`
	}
	return `^B`
}

// Hold keeps back the answer to the next thing sent that what matches, until
// hold returns. The server gets it at once.
func (wire *Wire) Hold(what string, hold func()) {
	wire.HoldLast(what, 0, hold)
}

// HoldLast is Hold for only the last bytes of the answer, or for all of it
// if that is 0.
func (wire *Wire) HoldLast(what string, last int, hold func()) {
	wire.mutex.Lock()
	defer wire.mutex.Unlock()
	wire.what = regexp.MustCompile(`(?is)` + what)
	wire.last, wire.hold = last, hold
}

func (wire *Wire) serve(listener net.Listener) {
	for {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", wire.server)
		if err != nil {
			client.Close()
			return
		}
		wire.mutex.Lock()
		wire.ways = append(wire.ways, client, server)
		wire.mutex.Unlock()
		answers := &gate{wire: wire, to: client}
		go func() {
			io.Copy(answers, server)
			answers.held.Wait()
			client.Close()
		}()
		go func() {
			io.Copy(&watched{wire, server, answers}, client)
			server.Close()
		}()
	}
}

// gate passes on what the server says, unless it is held.
type gate struct {
	wire  *Wire
	mutex sync.Mutex
	to    net.Conn
	last  int
	hold  func()

	held sync.WaitGroup
	shut bool
	kept []byte // what the server has said while it is shut
}

// Write may get an answer in any number of pieces, so while the gate is
// shut what is kept back is always the last there is of it.
func (out *gate) Write(some []byte) (int, error) {
	out.mutex.Lock()
	defer out.mutex.Unlock()
	if hold := out.hold; hold != nil {
		out.hold, out.shut = nil, true
		out.wire.mutex.Lock()
		out.wire.held++
		out.wire.mutex.Unlock()
		out.held.Go(func() {
			hold()
			out.open()
		})
	}
	if !out.shut {
		return out.to.Write(some)
	}
	out.kept = append(out.kept, some...)
	if first := len(out.kept) - out.last; out.last > 0 && first > 0 {
		if _, err := out.to.Write(out.kept[:first]); err != nil {
			return 0, err
		}
		out.kept = out.kept[first:]
	}
	return len(some), nil
}

func (out *gate) open() {
	out.mutex.Lock()
	defer out.mutex.Unlock()
	out.to.Write(out.kept)
	out.shut, out.kept = false, nil
}

// watched passes on what the client says, and holds the answer to it.
type watched struct {
	wire    *Wire
	to      net.Conn
	answers *gate
}

func (in *watched) Write(some []byte) (int, error) {
	in.wire.mutex.Lock()
	if in.wire.hold != nil && in.wire.what.Match(some) {
		in.answers.mutex.Lock()
		in.answers.last, in.answers.hold = in.wire.last, in.wire.hold
		in.answers.mutex.Unlock()
		in.wire.hold = nil
	}
	in.wire.mutex.Unlock()
	return in.to.Write(some)
}

// Patience has the server given less time than usual to finish what
// outlives its caller.
func Patience(t testing.TB, limit time.Duration) {
	t.Cleanup(func() { wholetx.Shorten(0) })
	wholetx.Shorten(limit)
}
